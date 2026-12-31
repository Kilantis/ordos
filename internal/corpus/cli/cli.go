// Package cli implements the memory, knowledge and search commands. ordosw runs
// them on a job's context and ordos on the standard API, with the same names
// and options.
package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/corpus"
	"gopkg.in/yaml.v3"
)

// Request is one call to the API, below the caller's root.
type Request struct {
	Method string
	Path   []string
	Query  url.Values
	Header http.Header
	Body   []byte
}

// Caller sends the requests of one executable.
type Caller struct {
	Send func(context.Context, Request) (*http.Response, error)
	// Job selects the context's routes and options.
	Job bool
	// Versions remembers which version of an entry a job last read, so its
	// write replaces that version and nothing newer. Without it, the options
	// name the version.
	Versions Versions
	// ErrorCode returns the API's code of a refused request, if it has one.
	ErrorCode func(error) string
	// Notices receives what a command skipped.
	Notices io.Writer
}

// Versions holds the ETag of the entries a job read or wrote. An entry it does
// not know has an empty one.
type Versions interface {
	Load(collection corpus.Collection, key string) (string, error)
	Save(collection corpus.Collection, key, etag string) error
}

// Codes of the API the commands explain.
const (
	notFound         = "NOT_FOUND"
	alreadyExists    = "ALREADY_EXISTS"
	revisionConflict = "REVISION_CONFLICT"
)

// maxInputBytes bounds a file read for a write. The server may set a lower limit.
const maxInputBytes = 64 << 20

// Commands lists the verbs of a collection.
func Commands(job bool) []string {
	verbs := []string{"list", "read", "search", "write", "delete"}
	if !job {
		verbs = append(verbs, "exclude", "include", "revisions", "reindex")
	}
	return verbs
}

// arguments describes the positional arguments of a verb.
var arguments = map[string]string{
	"list": "[PREFIX]", "read": "KEY", "search": "QUERY", "write": "KEY", "delete": "KEY",
	"exclude": "KEY", "include": "KEY", "revisions": "KEY", "reindex": "KEY",
}

// Usage returns the arguments of a verb, for a usage line.
func Usage(verb string) string { return arguments[verb] }

type command struct {
	collection corpus.Collection
	verb       string
	caller     Caller

	element                       string
	orderBy, pageToken            string
	pageSize                      int
	updatedAfter, updatedBefore   string
	languages, sources, states    list
	mode, prefix                  string
	limit                         int
	summary, file, text, document string
	mediaType, language           string
	source                        corpus.Source
	refs                          list
	etag                          string
	force                         bool
	base, revision                int64
	contentOnly, ignoreMissing    bool
	indexState                    string
}

type list []string

func (l *list) String() string { return strings.Join(*l, ",") }
func (l *list) Set(value string) error {
	*l = append(*l, value)
	return nil
}

func (c *command) declare(flags *flag.FlagSet) {
	person := !c.caller.Job
	if person && c.collection == corpus.Memory {
		cliargs.NonEmptyString(flags, &c.element, "element", "use what this element changed in memory, as type/id, instead of global memory")
	}
	if c.verb == "list" || c.verb == "search" {
		c.declareFilters(flags)
	}
	switch c.verb {
	case "list":
		flags.StringVar(&c.orderBy, "order-by", "", "key, or updated for the latest change first")
		declarePage(flags, &c.pageSize, &c.pageToken)
		if person {
			flags.Var(&c.states, "state", "active, excluded, hidden or deleted; repeatable")
			flags.StringVar(&c.indexState, "index-state", "", "pending, ready or failed")
		}
	case "search":
		flags.StringVar(&c.prefix, "prefix", "", "beginning of the keys to search")
		declareSearch(flags, &c.mode, &c.limit)
	case "read":
		flags.BoolVar(&c.contentOnly, "content", false, "print the content alone instead of JSON")
		flags.BoolVar(&c.ignoreMissing, "ignore-missing", false, "print nothing instead of failing when there is no such entry")
		if person {
			flags.Int64Var(&c.revision, "revision", 0, "read the entry as this revision left it")
		}
	case "write":
		flags.StringVar(&c.summary, "summary", "", "what the entry says, in one line")
		flags.StringVar(&c.file, "file", "", "file with the content, or - for standard input")
		flags.StringVar(&c.text, "text", "", "the content itself")
		flags.StringVar(&c.document, "document", "", "JSON or YAML file with the summary, the content and any other field, or - for standard input")
		flags.StringVar(&c.mediaType, "media-type", "", "text/markdown (default) or text/plain")
		flags.StringVar(&c.language, "language", "", "language of the content; the project's documentation language by default")
		flags.Var(&c.refs, "ref", "URL of related material; repeatable")
		if c.collection == corpus.Knowledge {
			flags.StringVar(&c.source.Name, "source-name", "", "name of the source the entry copies")
			flags.StringVar(&c.source.ID, "source-id", "", "identifier of the material in that source")
			flags.StringVar(&c.source.URL, "source-url", "", "address of the material")
			flags.StringVar(&c.source.Version, "source-version", "", "version of the material")
		}
		if person && c.collection == corpus.Memory {
			flags.Int64Var(&c.base, "base", -1, "with --element, the global revision the entry now accounts for")
		}
	case "revisions":
		declarePage(flags, &c.pageSize, &c.pageToken)
	}
	if slices.Contains([]string{"write", "delete", "exclude", "include"}, c.verb) {
		flags.BoolVar(&c.force, "force", false, "change whatever version is there")
		if person {
			cliargs.NonEmptyString(flags, &c.etag, "etag", "change only the version with this ETag")
		}
	}
}

func (c *command) declareFilters(flags *flag.FlagSet) {
	flags.StringVar(&c.updatedAfter, "updated-after", "", "only entries changed after this time, such as 2026-01-31T00:00:00Z")
	flags.StringVar(&c.updatedBefore, "updated-before", "", "only entries changed before this time")
	flags.Var(&c.languages, "language", "only entries in this language; repeatable")
	if c.collection != corpus.Memory {
		flags.Var(&c.sources, "source", "only knowledge copied from the source with this name; repeatable")
	}
}

func declarePage(flags *flag.FlagSet, size *int, token *string) {
	flags.IntVar(size, "page-size", 0, "entries per page")
	flags.StringVar(token, "page-token", "", "nextPageToken of the previous page")
}

func declareSearch(flags *flag.FlagSet, mode *string, limit *int) {
	flags.StringVar(mode, "mode", "", "hybrid (default) for meaning and words, vector for meaning alone, text for words alone")
	flags.IntVar(limit, "limit", 0, "maximum number of results")
}

// ErrUsage reports arguments the command does not take.
var ErrUsage = errors.New("wrong arguments")

func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	positional, err := cliargs.Parse(flags, args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		err = fmt.Errorf("%w: %w", ErrUsage, err)
	}
	return positional, err
}

// Run executes one verb of a collection.
func (c Caller) Run(ctx context.Context, collection corpus.Collection, verb string, flags *flag.FlagSet, args []string, stdin io.Reader, out io.Writer) error {
	if !slices.Contains(Commands(c.Job), verb) {
		return fmt.Errorf("%w: unknown command %q; use %s", ErrUsage, verb, strings.Join(Commands(c.Job), ", "))
	}
	command := &command{collection: collection, verb: verb, caller: c}
	command.declare(flags)
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	argument := ""
	switch {
	case len(positional) == 1:
		argument = positional[0]
	case len(positional) > 1 || verb != "list":
		return fmt.Errorf("%w: %s expects %s", ErrUsage, verb, arguments[verb])
	}
	return command.execute(ctx, argument, stdin, out)
}

// root is the path of the command's collection.
func (c *command) root() ([]string, error) {
	switch {
	case c.collection == corpus.Knowledge:
		return []string{"knowledge"}, nil
	case c.caller.Job:
		return []string{"memory"}, nil
	case c.element == "":
		return []string{"memories"}, nil
	}
	if err := corpus.CheckElement(c.element); err != nil {
		return nil, err
	}
	kind, id := corpus.SplitElement(c.element)
	return []string{"contexts", kind, id, "memories"}, nil
}

func (c *command) execute(ctx context.Context, argument string, stdin io.Reader, out io.Writer) error {
	root, err := c.root()
	if err != nil {
		return err
	}
	switch c.verb {
	case "list":
		query := c.filters()
		set(query, "prefix", argument)
		set(query, "orderBy", c.orderBy)
		set(query, "indexState", c.indexState)
		setPage(query, c.pageSize, c.pageToken)
		add(query, "state", c.states)
		return c.caller.print(ctx, Request{Method: http.MethodGet, Path: root, Query: query}, out)
	case "search":
		return c.search(ctx, root, argument, out)
	}
	if argument == "" {
		return fmt.Errorf("%w: the key is empty", ErrUsage)
	}
	path := append(root, base64.RawURLEncoding.EncodeToString([]byte(argument)))
	switch c.verb {
	case "read":
		return c.read(ctx, path, argument, out)
	case "write":
		return c.write(ctx, path, argument, stdin, out)
	case "delete":
		return c.change(ctx, Request{Method: http.MethodDelete, Path: path}, argument, out)
	case "revisions":
		query := url.Values{}
		setPage(query, c.pageSize, c.pageToken)
		return c.caller.print(ctx, Request{Method: http.MethodGet, Path: append(path, "revisions"), Query: query}, out)
	}
	path[len(path)-1] += ":" + c.verb
	request := Request{Method: http.MethodPost, Path: path}
	if c.verb == "reindex" {
		return c.caller.print(ctx, request, out)
	}
	return c.change(ctx, request, argument, out)
}

func set(query url.Values, name, value string) {
	if value != "" {
		query.Set(name, value)
	}
}

func add(query url.Values, name string, values []string) {
	for _, value := range values {
		query.Add(name, value)
	}
}

func setPage(query url.Values, size int, token string) {
	if size != 0 {
		query.Set("pageSize", strconv.Itoa(size))
	}
	set(query, "pageToken", token)
}

func (c *command) filters() url.Values {
	query := url.Values{}
	set(query, "updatedAfter", c.updatedAfter)
	set(query, "updatedBefore", c.updatedBefore)
	add(query, "language", c.languages)
	add(query, "source", c.sources)
	return query
}

// searchBody is a search request with the fields the options set.
func (c *command) searchBody(text string) map[string]any {
	body := map[string]any{"query": text}
	for name, value := range map[string]string{"mode": c.mode, "prefix": c.prefix, "updatedAfter": c.updatedAfter, "updatedBefore": c.updatedBefore} {
		if value != "" {
			body[name] = value
		}
	}
	if c.limit != 0 {
		body["limit"] = c.limit
	}
	if len(c.languages) > 0 {
		body["languages"] = c.languages
	}
	if len(c.sources) > 0 {
		body["sources"] = c.sources
	}
	return body
}

func (c *command) search(ctx context.Context, root []string, text string, out io.Writer) error {
	body := c.searchBody(text)
	path := []string{"search"}
	switch {
	case c.caller.Job:
		body["in"] = []corpus.Collection{c.collection}
	case c.element != "":
		return fmt.Errorf("%w: search the elements' memories with ordos contexts search", ErrUsage)
	default:
		path = []string{root[0] + ":search"}
	}
	return c.caller.post(ctx, path, body, out)
}

// Search runs ordosw search, on everything the job may read.
func (c Caller) Search(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	command := &command{caller: c}
	flags.StringVar(&command.prefix, "prefix", "", "beginning of the keys to search")
	command.declareFilters(flags)
	declareSearch(flags, &command.mode, &command.limit)
	text, err := query(flags, args)
	if err != nil {
		return err
	}
	return c.post(ctx, []string{"search"}, command.searchBody(text), out)
}

// SearchContexts runs ordos contexts search, on what the elements changed.
func (c Caller) SearchContexts(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	command := &command{caller: c, collection: corpus.Memory}
	flags.StringVar(&command.prefix, "prefix", "", "beginning of the keys to search")
	command.declareFilters(flags)
	declareSearch(flags, &command.mode, &command.limit)
	elementType, elementState := declareElements(flags)
	text, err := query(flags, args)
	if err != nil {
		return err
	}
	body := command.searchBody(text)
	if *elementType != "" {
		body["elementType"] = *elementType
	}
	if *elementState != "" {
		body["elementState"] = *elementState
	}
	return c.post(ctx, []string{"contexts:search"}, body, out)
}

func declareElements(flags *flag.FlagSet) (elementType, elementState *string) {
	return flags.String("element-type", "", "only elements of this type"), flags.String("element-state", "", "only open or closed elements")
}

func query(flags *flag.FlagSet, args []string) (string, error) {
	positional, err := parse(flags, args)
	if err != nil {
		return "", err
	}
	if len(positional) != 1 {
		return "", fmt.Errorf("%w: search expects QUERY", ErrUsage)
	}
	return positional[0], nil
}

// ListContexts runs ordos contexts list.
func (c Caller) ListContexts(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	command := &command{}
	elementType, elementState := declareElements(flags)
	prefix := flags.String("prefix", "", "beginning of the keys to count")
	flags.StringVar(&command.updatedAfter, "updated-after", "", "only elements whose memory or files last changed after this time")
	flags.StringVar(&command.updatedBefore, "updated-before", "", "only elements whose memory or files last changed before this time")
	flags.StringVar(&command.orderBy, "order-by", "", "key, or updated for the latest change first")
	declarePage(flags, &command.pageSize, &command.pageToken)
	if err := none(flags, args); err != nil {
		return err
	}
	values := command.filters()
	set(values, "prefix", *prefix)
	set(values, "elementType", *elementType)
	set(values, "elementState", *elementState)
	set(values, "orderBy", command.orderBy)
	setPage(values, command.pageSize, command.pageToken)
	return c.print(ctx, Request{Method: http.MethodGet, Path: []string{"contexts"}, Query: values}, out)
}

// IndexStatus runs ordos index status.
func (c Caller) IndexStatus(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	request := flags.String("request", "", "follow this reindex request")
	if err := none(flags, args); err != nil {
		return err
	}
	values := url.Values{}
	set(values, "request", *request)
	return c.print(ctx, Request{Method: http.MethodGet, Path: []string{"searchIndex"}, Query: values}, out)
}

// RebuildIndex runs ordos index rebuild.
func (c Caller) RebuildIndex(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	if err := none(flags, args); err != nil {
		return err
	}
	return c.print(ctx, Request{Method: http.MethodPost, Path: []string{"searchIndex:rebuild"}}, out)
}

func none(flags *flag.FlagSet, args []string) error {
	positional, err := parse(flags, args)
	if err == nil && len(positional) > 0 {
		err = fmt.Errorf("%w: unexpected %q", ErrUsage, positional[0])
	}
	return err
}

func (c *command) read(ctx context.Context, path []string, key string, out io.Writer) error {
	if c.revision != 0 {
		path = append(path, "revisions", strconv.FormatInt(c.revision, 10))
	}
	response, err := c.caller.Send(ctx, Request{Method: http.MethodGet, Path: path})
	if err != nil {
		if c.caller.ErrorCode(err) != notFound {
			return err
		}
		if c.caller.Versions != nil {
			if err := c.caller.Versions.Save(c.collection, key, ""); err != nil {
				return err
			}
		}
		if c.ignoreMissing {
			_, err = fmt.Fprintf(c.caller.Notices, "%s: no such entry, skipped\n", key)
			return err
		}
		return fmt.Errorf("%s: no such entry", key)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if err := c.remember(key, response); err != nil {
		return err
	}
	if c.contentOnly {
		var entry struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(data, &entry); err != nil {
			return fmt.Errorf("reading the entry: %w", err)
		}
		data = []byte(entry.Content)
	}
	_, err = out.Write(data)
	return err
}

func (c *command) remember(key string, response *http.Response) error {
	etag, sent := response.Header["Etag"]
	if c.caller.Versions == nil || !sent {
		return nil
	}
	return c.caller.Versions.Save(c.collection, key, etag[0])
}

func (c *command) write(ctx context.Context, path []string, key string, stdin io.Reader, out io.Writer) error {
	document, err := c.input(stdin)
	if err != nil {
		return err
	}
	if !utf8.ValidString(document.Text) {
		return errors.New("entry content must be UTF-8")
	}
	body, err := json.Marshal(document)
	if err != nil {
		return err
	}
	query := url.Values{}
	if c.base > -1 && c.collection == corpus.Memory && !c.caller.Job {
		query.Set("base", strconv.FormatInt(c.base, 10))
	}
	return c.change(ctx, Request{Method: http.MethodPut, Path: path, Query: query, Body: body}, key, out)
}

// change sends a request that must name the version it replaces. A write that
// names none creates the entry.
func (c *command) change(ctx context.Context, request Request, key string, out io.Writer) error {
	etag := c.etag
	if c.force && etag != "" {
		return fmt.Errorf("%w: choose --force or --etag", ErrUsage)
	}
	if c.caller.Versions != nil && !c.force {
		var err error
		if etag, err = c.caller.Versions.Load(c.collection, key); err != nil {
			return err
		}
	}
	request.Header = http.Header{}
	switch {
	case c.force:
		request.Header.Set("If-Match", "*")
	case etag != "":
		if !strings.HasPrefix(etag, `"`) {
			etag = strconv.Quote(etag)
		}
		request.Header.Set("If-Match", etag)
	case c.verb == "write":
		request.Header.Set("If-None-Match", "*")
	case c.caller.Job:
		return fmt.Errorf("read %s before you %s it, or use --force", key, c.verb)
	default:
		return fmt.Errorf("%w: name the version to %s with --etag, or use --force", ErrUsage, c.verb)
	}
	response, err := c.caller.Send(ctx, request)
	if err != nil {
		return c.explain(err, key)
	}
	defer response.Body.Close()
	if c.verb == "delete" {
		// The key is free again: the next write creates an entry.
		response.Header.Set("ETag", "")
	}
	if err := c.remember(key, response); err != nil {
		return err
	}
	_, err = io.Copy(out, response.Body)
	return err
}

// explain tells a job how to go past a precondition that failed.
func (c *command) explain(err error, key string) error {
	if code := c.caller.ErrorCode(err); c.caller.Job && (code == alreadyExists || code == revisionConflict) {
		return fmt.Errorf("%w; read %s, then change that version, or use --force", err, key)
	}
	return err
}

// input assembles the document to write.
func (c *command) input(stdin io.Reader) (corpus.Document, error) {
	var document corpus.Document
	given := 0
	for _, value := range []string{c.file, c.text, c.document} {
		if value != "" {
			given++
		}
	}
	if given != 1 {
		return document, fmt.Errorf("%w: choose one of --file, --text and --document", ErrUsage)
	}
	switch {
	case c.document != "":
		if c.summary != "" || c.mediaType != "" || c.language != "" || len(c.refs) > 0 || c.source != (corpus.Source{}) {
			return document, fmt.Errorf("%w: --document holds every field; it takes no other option for them", ErrUsage)
		}
		data, err := readInput(c.document, stdin)
		if err != nil {
			return document, err
		}
		return document, decodeDocument(data, &document)
	case c.file != "":
		data, err := readInput(c.file, stdin)
		if err != nil {
			return document, err
		}
		document.Text = string(data)
	default:
		document.Text = c.text
	}
	document.Summary, document.MediaType, document.Language = c.summary, c.mediaType, c.language
	if c.source != (corpus.Source{}) {
		document.Source = &c.source
	}
	for _, ref := range c.refs {
		document.Refs = append(document.Refs, corpus.Reference{URL: ref})
	}
	return document, nil
}

func readInput(name string, stdin io.Reader) ([]byte, error) {
	input := stdin
	if name != "-" {
		file, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, maxInputBytes+1))
	if err == nil && len(data) > maxInputBytes {
		err = fmt.Errorf("%s is larger than %d MiB", name, maxInputBytes>>20)
	}
	return data, err
}

// decodeDocument reads one JSON or YAML document through JSON, whose field
// names the API uses, and refuses unknown fields.
func decodeDocument(data []byte, document *corpus.Document) error {
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		return fmt.Errorf("reading the document: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("reading the document: want exactly one")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("reading the document: %w", err)
	}
	strict := json.NewDecoder(strings.NewReader(string(encoded)))
	strict.DisallowUnknownFields()
	if err := strict.Decode(document); err != nil {
		return fmt.Errorf("reading the document: %w", err)
	}
	return nil
}

func (c Caller) post(ctx context.Context, path []string, body any, out io.Writer) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.print(ctx, Request{Method: http.MethodPost, Path: path, Body: encoded}, out)
}

func (c Caller) print(ctx context.Context, request Request, out io.Writer) error {
	response, err := c.Send(ctx, request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}
