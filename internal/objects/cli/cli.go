// Package cli implements file commands for the ordos standard API and the
// ordosw job context. Available commands and options depend on the caller.
package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

// Request is one call to the API, below the caller's root.
type Request struct {
	Method string
	Path   []string
	Query  url.Values
	Header http.Header
	// Body is absent from most requests. Its size is negative when unknown.
	Body io.Reader
	Size int64
}

// Caller sends the requests of one executable.
type Caller struct {
	Send func(context.Context, Request) (*http.Response, error)
	// Status returns the HTTP status of a refused request, or zero.
	Status func(error) int
	// Job selects the context's routes and options.
	Job bool
	// Recorded groups requests from the same recursive command in run activity.
	Recorded bool
	// Versions remembers which version of a file a job's local copies hold, so
	// that a write replaces that version and nothing newer. A person names the
	// version with an option.
	Versions Versions
	// State is a local directory that no transfer includes.
	State string
	// Notices receives what a command skipped.
	Notices io.Writer
}

// Versions holds ETags by name. A name it does not know has an empty one.
type Versions interface {
	Load(name string) (string, error)
	Save(name, etag string) error
}

// ErrUsage reports arguments the command does not take.
var ErrUsage = errors.New("wrong arguments")

func misused(format string, values ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUsage}, values...)...)
}

// Target names the files a command works on.
type Target string

const (
	Files     Target = "files"
	Scratch   Target = "scratch"
	Resources Target = "resources"
	// Knowledge selects attachments of the entry named by the first argument.
	Knowledge Target = "knowledge"
)

// Commands lists the verbs of a target.
func Commands(target Target, job bool) []string {
	switch {
	case target == Resources:
		return []string{"list", "get"}
	case target == Knowledge:
		return []string{"list", "get", "put", "sync", "delete"}
	case job:
		return []string{"list", "get", "put", "sync", "labels", "delete"}
	}
	return []string{"list", "get", "put", "sync", "labels", "rename", "delete"}
}

type verb struct {
	arguments string
	// least and most bound the number of arguments; most is -1 without a limit.
	least, most int
	declare     func(*command, *flag.FlagSet)
	run         func(*command, context.Context, []string) error
}

var verbs map[string]verb

func init() {
	verbs = map[string]verb{
		"list":   {"[PREFIX]", 0, 1, (*command).declareList, (*command).list},
		"get":    {"KEY DESTINATION | KEY... DIRECTORY", 2, -1, (*command).declareGet, (*command).get},
		"put":    {"SOURCE KEY", 2, 2, (*command).declarePut, (*command).put},
		"sync":   {"DIRECTORY [PREFIX]", 1, 2, (*command).declareSync, (*command).sync},
		"labels": {"KEY [NAME=VALUE...]", 1, -1, (*command).declareLabels, (*command).label},
		"rename": {"KEY NEW-KEY", 2, 2, (*command).declareVersion, (*command).rename},
		"delete": {"KEY", 1, 1, (*command).declareVersion, (*command).delete},
	}
}

// Usage returns the arguments of a verb, for a usage line.
func Usage(target Target, name string) string {
	arguments := verbs[name].arguments
	if target != Knowledge {
		return arguments
	}
	return "ENTRY " + strings.ReplaceAll(arguments, "| ", "| ENTRY ")
}

// command is one execution of a verb.
type command struct {
	caller Caller
	// path is the collection's route.
	path  []string
	group transferGroup
	in    io.Reader
	out   io.Writer

	element                     string
	etag                        string
	recursive, ignoreMissing    bool
	force, dry, deleteMissing   bool
	pack, extract               bool
	limits                      archive.Limits
	part                        byteRange
	text, orderBy               string
	labels, labelPrefixes       list
	updatedAfter, updatedBefore string
	pageSize                    int
	pageToken                   string
	removals                    list
	replace                     bool
}

type list []string

func (l *list) String() string { return strings.Join(*l, ",") }
func (l *list) Set(value string) error {
	*l = append(*l, value)
	return nil
}

// Run executes one verb on a target.
func (c Caller) Run(ctx context.Context, target Target, name string, flags *flag.FlagSet, args []string, stdin io.Reader, out io.Writer) error {
	names := Commands(target, c.Job)
	if !slices.Contains(names, name) {
		return misused("unknown command %q; use %s", name, strings.Join(names, ", "))
	}
	command := &command{caller: c, in: stdin, out: out}
	if target == Files && !c.Job && name != "rename" {
		cliargs.NonEmptyString(flags, &command.element, "element", "use the files this element changed, as type/id, instead of the global files")
	}
	verb := verbs[name]
	verb.declare(command, flags)
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if target == Knowledge {
		if len(positional) == 0 || positional[0] == "" {
			return misused("%s expects %s", name, Usage(target, name))
		}
		command.path = []string{"knowledge", encodeKey(positional[0]), "files"}
		positional = positional[1:]
	} else if command.path, err = command.collection(target); err != nil {
		return err
	}
	if len(positional) < verb.least || verb.most >= 0 && len(positional) > verb.most {
		return misused("%s expects %s", name, Usage(target, name))
	}
	return verb.run(command, ctx, positional)
}

func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	positional, err := cliargs.Parse(flags, args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		err = misused("%w", err)
	}
	return positional, err
}

func (c *command) collection(target Target) ([]string, error) {
	if c.element == "" {
		return []string{string(target)}, nil
	}
	if err := corpus.CheckElement(c.element); err != nil {
		return nil, err
	}
	kind, id := corpus.SplitElement(c.element)
	return []string{"contexts", kind, id, "files"}, nil
}

// transferGroup ties the requests of one recursive command together in the
// run's activity.
type transferGroup struct{ id, operation, root string }

func (c *command) startGroup(operation, root string) {
	if c.caller.Recorded {
		c.group = transferGroup{NewID(), operation, root}
	}
}

// NewID returns 32 random hexadecimal digits.
func NewID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// encodeKey makes one path segment of a key.
func encodeKey(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

func (c *command) at(key string, below ...string) []string {
	return append(append(slices.Clone(c.path), encodeKey(key)), below...)
}

func (c *command) send(ctx context.Context, request Request) (*http.Response, error) {
	if c.group.id != "" {
		if request.Query == nil {
			request.Query = url.Values{}
		}
		request.Query.Set("groupId", c.group.id)
		request.Query.Set("groupOperation", c.group.operation)
		request.Query.Set("groupRoot", c.group.root)
	}
	if request.Path == nil {
		request.Path = c.path
	}
	return c.caller.Send(ctx, request)
}

// maxAnswerBytes bounds a JSON answer about files, which carries their labels.
const maxAnswerBytes = 16 << 20

func decode[T any](response *http.Response, err error) (T, error) {
	var answer T
	if err != nil {
		return answer, err
	}
	defer response.Body.Close()
	err = json.NewDecoder(io.LimitReader(response.Body, maxAnswerBytes)).Decode(&answer)
	return answer, err
}

func encoded(value any) (io.Reader, int64, error) {
	data, err := json.Marshal(value)
	return bytes.NewReader(data), int64(len(data)), err
}

func (c *command) jsonHeaders() http.Header {
	header := http.Header{"Content-Type": {"application/json"}}
	if c.etag != "" {
		header.Set("If-Match", strconv.Quote(c.etag))
	}
	return header
}

// A write names the state it replaces.
func creating() http.Header { return http.Header{"If-None-Match": {"*"}} }

func replacing(etag string) http.Header {
	if etag == "" {
		return http.Header{"If-Match": {"*"}}
	}
	return http.Header{"If-Match": {strconv.Quote(etag)}}
}

// change describes the result of a file operation.
type change struct {
	Operation string `json:"operation"`
	Key       string `json:"key"`
	// Outcome is set for jobs. An unretained change has no file.
	Outcome string          `json:"outcome,omitempty"`
	File    *objects.Object `json:"file,omitempty"`
}

// changed reads the answer to a change: a job also learns the outcome.
func (c *command) changed(operation, key string, response *http.Response, err error) (change, error) {
	done := change{Operation: operation, Key: key}
	if err != nil {
		return done, err
	}
	if response.StatusCode == http.StatusNoContent {
		return done, response.Body.Close()
	}
	if c.caller.Job {
		done, err = decode[change](response, nil)
		done.Operation, done.Key = operation, key
		return done, err
	}
	file, err := decode[objects.Object](response, nil)
	done.File = &file
	return done, err
}

type page struct {
	Items    []objects.Object `json:"items"`
	Prefixes []string         `json:"prefixes"`
	Next     string           `json:"nextPageToken,omitempty"`
}

func (c *command) fetch(ctx context.Context, query url.Values) (page, error) {
	return decode[page](c.send(ctx, Request{Method: http.MethodGet, Query: query}))
}

// all returns every file under a prefix.
func (c *command) all(ctx context.Context, prefix string) ([]objects.Object, error) {
	var items []objects.Object
	seen := map[string]bool{}
	for token := ""; ; {
		query := url.Values{"prefix": {prefix}, "pageSize": {"1000"}}
		set(query, "pageToken", token)
		page, err := c.fetch(ctx, query)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if token = page.Next; token == "" {
			return items, nil
		}
		if seen[token] {
			return nil, errors.New("the server repeated a page of the list")
		}
		seen[token] = true
	}
}

func set(query url.Values, name, value string) {
	if value != "" {
		query.Set(name, value)
	}
}

func (c *command) print(value any) error { return json.NewEncoder(c.out).Encode(value) }

func (c *command) declareRecursive(flags *flag.FlagSet, usage string) {
	flags.BoolVar(&c.recursive, "recursive", false, usage)
	flags.BoolVar(&c.recursive, "r", false, usage)
}

// declareVersion lets a person name the version a change applies to.
func (c *command) declareVersion(flags *flag.FlagSet) {
	if !c.caller.Job {
		cliargs.NonEmptyString(flags, &c.etag, "etag", "only change the version with this ETag")
	}
}

func (c *command) declareForce(flags *flag.FlagSet) {
	c.declareVersion(flags)
	flags.BoolVar(&c.force, "force", false, "overwrite any existing version")
}

func (c *command) declareList(flags *flag.FlagSet) {
	c.declareRecursive(flags, "list files in all subfolders")
	flags.StringVar(&c.text, "text", "", "only files whose key or label contains this text")
	flags.Var(&c.labels, "label", "NAME=VALUE a label must have; repeatable")
	flags.Var(&c.labelPrefixes, "label-prefix", "NAME=VALUE a label must start with; repeatable")
	flags.StringVar(&c.updatedAfter, "updated-after", "", "only files changed after this time")
	flags.StringVar(&c.updatedBefore, "updated-before", "", "only files changed before this time")
	flags.StringVar(&c.orderBy, "order-by", "", "key; or with --recursive, updated for the latest change first, or size for the largest file first")
	flags.IntVar(&c.pageSize, "page-size", 0, "files per page")
	flags.StringVar(&c.pageToken, "page-token", "", "nextPageToken of the previous page")
}

func (c *command) list(ctx context.Context, args []string) error {
	query := url.Values{}
	if len(args) == 1 {
		set(query, "prefix", args[0])
	}
	if !c.recursive {
		query.Set("delimiter", "/")
	}
	set(query, "q", c.text)
	set(query, "updatedAfter", c.updatedAfter)
	set(query, "updatedBefore", c.updatedBefore)
	set(query, "orderBy", c.orderBy)
	set(query, "pageToken", c.pageToken)
	if c.pageSize != 0 {
		query.Set("pageSize", strconv.Itoa(c.pageSize))
	}
	if len(c.labels) > 0 {
		query["label"] = c.labels
	}
	if len(c.labelPrefixes) > 0 {
		query["labelPrefix"] = c.labelPrefixes
	}
	page, err := c.fetch(ctx, query)
	if err != nil {
		return err
	}
	return c.print(page)
}

func (c *command) declareGet(flags *flag.FlagSet) {
	c.declareRecursive(flags, "download every file under KEY into the directory DESTINATION")
	c.declareDownload(flags)
}

// declareDownload registers options shared by file and input downloads.
func (c *command) declareDownload(flags *flag.FlagSet) {
	flags.BoolVar(&c.ignoreMissing, "ignore-missing", false, "skip a file that does not exist instead of failing")
	flags.BoolVar(&c.extract, "extract", false, "extract a tar or tar.gz file into the directory DESTINATION")
	flags.Int64Var(&c.limits.Bytes, "max-extracted-bytes", 1<<30, "maximum total size of extracted files in bytes")
	flags.IntVar(&c.limits.Entries, "max-archive-entries", 10000, "maximum number of files in the archive")
	flags.Int64Var(&c.part.offset, "offset", 0, "first byte to download")
	flags.Int64Var(&c.part.length, "length", -1, "bytes to download; -1 reads to the end")
}

func (c *command) get(ctx context.Context, args []string) error {
	keys, destination := args[:len(args)-1], args[len(args)-1]
	switch {
	case len(keys) > 1:
		if c.recursive || c.extract || !c.part.whole() {
			return misused("several files cannot be combined with --recursive, --extract or a byte range")
		}
		return c.getSeveral(ctx, keys, destination)
	case c.recursive:
		if c.extract || !c.part.whole() {
			return misused("--recursive cannot be combined with --extract or a byte range")
		}
		c.startGroup("get", keys[0])
		return c.getDirectory(ctx, keys[0], destination)
	}
	return c.download(ctx, keys[0], keys[0], destination)
}

// download uses the full address in errors, including the input ID if present.
func (c *command) download(ctx context.Context, key, address, destination string) error {
	if c.part.offset < 0 || c.part.length < -1 {
		return misused("--offset and --length must not be negative; a length of -1 reads to the end")
	}
	if c.extract {
		if !c.part.whole() {
			return misused("--extract cannot be combined with a byte range")
		}
		if destination == "-" {
			return misused("--extract requires a destination directory")
		}
		return c.found(c.getArchive(ctx, key, destination), address)
	}
	if destination != "-" {
		return c.found(c.getFile(ctx, key, destination), address)
	}
	file, err := c.open(ctx, key)
	if err != nil {
		return c.found(err, address)
	}
	defer file.content.Close()
	_, err = io.Copy(c.out, file.content)
	return err
}

// found turns a missing file into a warning when --ignore-missing is set.
func (c *command) found(err error, address string) error {
	if err == nil || c.caller.Status(err) != http.StatusNotFound {
		return err
	}
	if c.ignoreMissing {
		fmt.Fprintf(c.caller.Notices, "%s: no such file, skipped\n", address)
		return nil
	}
	return fmt.Errorf("%s: no such file", address)
}

// GetInput runs ordosw input get, which downloads a file of an input.
func (c Caller) GetInput(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	command := &command{caller: c, out: out}
	command.declareDownload(flags)
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 2 {
		return misused("get expects ID/KEY DESTINATION")
	}
	item, key, _ := strings.Cut(positional[0], "/")
	if item == "" || key == "" {
		return misused("want ID/KEY, got %q", positional[0])
	}
	command.path = []string{"input", item, "files"}
	return command.download(ctx, key, positional[0], positional[1])
}

// getSeveral downloads files into one directory, each under the last segment of
// its key, in the order given. It checks the names before any download.
func (c *command) getSeveral(ctx context.Context, keys []string, directory string) error {
	if directory == "-" {
		return misused("several files need a destination directory, not -")
	}
	names := map[string]string{}
	locals := make([]string, 0, len(keys))
	for _, key := range keys {
		name := key[strings.LastIndex(key, "/")+1:]
		if name == "" {
			return misused("%s is a folder; download it with --recursive", key)
		}
		if name == "." || name == ".." || strings.Contains(name, "\\") || !filepath.IsLocal(name) {
			return fmt.Errorf("%s: %q is not a local file name", key, name)
		}
		normalized := portablePath(name)
		if other, taken := names[normalized]; taken {
			return fmt.Errorf("%s and %s share the file name %q", other, key, name)
		}
		names[normalized] = key
		local := filepath.Join(directory, name)
		if err := checkDestination(local); err != nil {
			return err
		}
		locals = append(locals, local)
	}
	for i, key := range keys {
		if err := c.found(c.getFile(ctx, key, locals[i]), key); err != nil {
			return err
		}
	}
	return nil
}

func (c *command) declarePut(flags *flag.FlagSet) {
	c.declareRecursive(flags, "send every file of the directory SOURCE under KEY")
	flags.BoolVar(&c.pack, "archive", false, "pack the directory SOURCE into KEY, a .tar or .tar.gz file")
	c.declareForce(flags)
}

func (c *command) put(ctx context.Context, args []string) error {
	source, key := args[0], args[1]
	if c.pack && c.recursive {
		return misused("use --archive or --recursive, not both")
	}
	if key == "" && !c.recursive {
		return misused("the key is empty")
	}
	if c.pack {
		return c.putArchive(ctx, source, key)
	}
	if source == "-" {
		return c.putFile(ctx, localFile{path: source, key: key, body: c.in}, nil)
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return c.putFile(ctx, localFile{path: source, key: key}, nil)
	}
	if !c.recursive {
		return misused("sending a directory requires -r or --recursive")
	}
	if c.etag != "" {
		return misused("--etag names the version of one file")
	}
	c.startGroup("put", key)
	return c.transfer(ctx, source, key, nil)
}

func (c *command) declareSync(flags *flag.FlagSet) {
	flags.BoolVar(&c.dry, "dry-run", false, "print the changes without making them")
	flags.BoolVar(&c.deleteMissing, "delete", false, "delete remote files under PREFIX that are absent from DIRECTORY")
	flags.BoolVar(&c.force, "force", false, "replace and delete files regardless of version")
}

func (c *command) sync(ctx context.Context, args []string) error {
	prefix := ""
	if len(args) == 2 {
		prefix = directoryPrefix(args[1])
	}
	info, err := os.Lstat(args[0])
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", args[0])
	}
	c.startGroup("sync", prefix)
	remote, err := c.all(ctx, prefix)
	if err != nil {
		return err
	}
	return c.transfer(ctx, args[0], prefix, remote)
}

func (c *command) delete(ctx context.Context, args []string) error {
	return c.remove(ctx, args[0], c.etag)
}

func (c *command) remove(ctx context.Context, key, etag string) error {
	response, err := c.send(ctx, Request{Method: http.MethodDelete, Path: c.at(key), Header: replacing(etag)})
	done, err := c.changed("delete", key, response, err)
	if err != nil {
		return c.found(err, key)
	}
	return c.print(done)
}

func (c *command) rename(ctx context.Context, args []string) error {
	body, size, err := encoded(map[string]string{"key": args[1]})
	if err != nil {
		return err
	}
	response, err := c.send(ctx, Request{Method: http.MethodPost, Path: append(slices.Clone(c.path), encodeKey(args[0])+":rename"), Header: c.jsonHeaders(), Body: body, Size: size})
	done, err := c.changed("rename", args[0], response, err)
	if err != nil {
		return c.found(err, args[0])
	}
	return c.print(done)
}

func (c *command) declareLabels(flags *flag.FlagSet) {
	c.declareVersion(flags)
	flags.Var(&c.removals, "remove", "name of a label to remove; repeatable")
	flags.BoolVar(&c.replace, "replace", false, "remove every label the command does not set")
}

// label prints a file with its labels, or changes them.
func (c *command) label(ctx context.Context, args []string) error {
	key := args[0]
	if len(args) == 1 && len(c.removals) == 0 && !c.replace {
		file, err := decode[objects.Object](c.send(ctx, Request{Method: http.MethodGet, Path: c.at(key, "labels")}))
		if err != nil {
			return c.found(err, key)
		}
		return c.print(file)
	}
	if c.replace && len(c.removals) > 0 {
		return misused("use --replace or --remove, not both")
	}
	labels := make(map[string]string, len(args)-1)
	for _, assignment := range args[1:] {
		name, value, found := strings.Cut(assignment, "=")
		if !found {
			return misused("want NAME=VALUE, got %q", assignment)
		}
		labels[name] = value
	}
	method, fields := http.MethodPatch, map[string]any{"labels": labels, "remove": c.removals}
	if c.replace {
		method, fields = http.MethodPut, map[string]any{"labels": labels}
	}
	body, size, err := encoded(fields)
	if err != nil {
		return err
	}
	response, err := c.send(ctx, Request{Method: method, Path: c.at(key, "labels"), Header: c.jsonHeaders(), Body: body, Size: size})
	done, err := c.changed("label", key, response, err)
	if err != nil {
		return c.found(err, key)
	}
	return c.print(done)
}
