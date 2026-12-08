package main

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
	"sort"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/objects"
)

type resourceClient struct {
	host     *host
	endpoint string
	query    url.Values
	group    objects.TransferGroup
}

func (c resourceClient) request(ctx context.Context, method, suffix string, query url.Values, body io.Reader, size int64, etag string, create bool) (*http.Response, error) {
	q := url.Values{}
	for k, v := range c.query {
		q[k] = append([]string(nil), v...)
	}
	for k, v := range query {
		q[k] = v
	}
	if c.group.ID != "" {
		q.Set("groupId", c.group.ID)
		q.Set("groupOperation", c.group.Operation)
		q.Set("groupRoot", c.group.Root)
	}
	r, err := c.host.newRequest(ctx, method, c.endpoint+suffix, q, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.ContentLength = size
		r.Header.Set("Content-Type", "application/octet-stream")
		if strings.HasSuffix(suffix, "/metadata") {
			r.Header.Set("Content-Type", "application/json")
		}
	}
	if etag != "" {
		r.Header.Set("If-Match", strconv.Quote(etag))
	} else if create {
		r.Header.Set("If-None-Match", "*")
	}
	return c.host.send(r)
}
func decodeResource[T any](response *http.Response, err error) (T, error) {
	var result T
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	err = json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&result)
	return result, err
}

// Keys occupy one unpadded base64url path segment.
var keyEncoding = base64.RawURLEncoding

func encodeKey(key string) string { return keyEncoding.EncodeToString([]byte(key)) }

// keyPath encodes a raw key as one objects route segment.
func keyPath(key string) string { return "/" + encodeKey(key) }

// objectMeta contains the version, size, kind and mode returned by HEAD.
// Symlink targets are read from the GET body.
type objectMeta struct {
	ETag string
	Size int64
	Kind string
	Mode uint32
}

func (c resourceClient) head(ctx context.Context, path string) (objectMeta, error) {
	response, err := c.request(ctx, http.MethodHead, path, nil, nil, 0, "", false)
	if err != nil {
		return objectMeta{}, err
	}
	defer response.Body.Close()
	return readObjectMeta(response.Header)
}
func readObjectMeta(header http.Header) (objectMeta, error) {
	etag, err := unquoteETag(header.Get("ETag"))
	if err != nil {
		return objectMeta{}, err
	}
	size, _ := strconv.ParseInt(header.Get("X-Object-Size"), 10, 64)
	// Plain decimal, matching the PUT mode query parameter and
	// objects.Object.Mode elsewhere in this codebase — not octal.
	mode, _ := strconv.ParseUint(header.Get("X-Object-Mode"), 10, 32)
	return objectMeta{ETag: etag, Size: size, Kind: header.Get("X-Object-Kind"), Mode: uint32(mode)}, nil
}
func unquoteETag(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	unquoted, err := strconv.Unquote(value)
	if err != nil {
		return "", fmt.Errorf("invalid ETag header %q: %w", value, err)
	}
	return unquoted, nil
}
func (c resourceClient) list(ctx context.Context, prefix, delimiter, cursor string) (objects.Page, error) {
	return decodeResource[objects.Page](c.request(ctx, http.MethodGet, "", url.Values{"prefix": {prefix}, "delimiter": {delimiter}, "cursor": {cursor}, "limit": {"100"}}, nil, 0, "", false))
}
func (c resourceClient) all(ctx context.Context, prefix string) ([]objects.Object, error) {
	var items []objects.Object
	cursor := ""
	seen := map[string]bool{}
	for {
		p, err := c.list(ctx, prefix, "", cursor)
		if err != nil {
			return nil, err
		}
		items = append(items, p.Items...)
		if p.Next == "" {
			return items, nil
		}
		if seen[p.Next] {
			return nil, errors.New("server repeated listing cursor")
		}
		seen[p.Next] = true
		cursor = p.Next
	}
}

// metadata reads an object's labels, and writeMetadata sets them: a merge by
// default, which leaves labels it does not name alone and drops the ones
// listed for removal, or a replacement of the whole set.
func (c resourceClient) metadata(ctx context.Context, key string) (objects.Object, error) {
	return decodeResource[objects.Object](c.request(ctx, http.MethodGet, keyPath(key)+"/metadata", nil, nil, 0, "", false))
}

func (c resourceClient) writeMetadata(ctx context.Context, key string, metadata map[string]string, remove []string, replace bool) (objects.Object, error) {
	method, body := http.MethodPatch, map[string]any{"metadata": metadata, "remove": remove}
	if replace {
		method, body = http.MethodPut, map[string]any{"metadata": metadata}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return objects.Object{}, err
	}
	response, err := c.request(ctx, method, keyPath(key)+"/metadata", nil, bytes.NewReader(encoded), int64(len(encoded)), "", false)
	if err != nil {
		return objects.Object{}, err
	}
	return decodeResource[objects.Object](response, nil)
}

// metaAssignments reads the `name=value` arguments of a label write.
func metaAssignments(arguments []string) (map[string]string, error) {
	metadata := map[string]string{}
	for _, argument := range arguments {
		name, value, found := strings.Cut(argument, "=")
		if !found {
			return nil, fmt.Errorf("want name=value, got %q", argument)
		}
		metadata[name] = value
	}
	return metadata, nil
}

// repeatedFlag collects a flag given more than once.
type repeatedFlag []string

func (f *repeatedFlag) String() string { return strings.Join(*f, ",") }
func (f *repeatedFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

func (c resourceClient) remove(ctx context.Context, key, etag string, force bool) error {
	if force {
		etag = ""
	}
	return c.host.finish(c.request(ctx, http.MethodDelete, keyPath(key), url.Values{"force": {strconv.FormatBool(force)}}, nil, 0, etag, false))
}

// resourceAddress resolves objects scope/key addresses and output keys.
// Input attachments use eventPath instead.
func resourceAddress(h *host, family, address string) (resourceClient, string, error) {
	c := resourceClient{host: h, endpoint: family, query: url.Values{}}
	if family == "output" {
		return c, address, nil
	}
	scope, key, _ := strings.Cut(address, "/")
	switch scope {
	case "project", "element", "run", "workflow", "assets":
	default:
		return c, "", fmt.Errorf("unknown object scope %q", scope)
	}
	c.query.Set("scope", scope)
	return c, key, nil
}

func runResources(ctx context.Context, h *host, family string, args []string, out, errs io.Writer) int {
	err := resourceCommand(ctx, h, family, args, out, errs)
	if err != nil {
		fmt.Fprintln(errs, family+":", err)
		return failureExitCode
	}
	return 0
}

// handleMissingResource names the absent source of a not-found error. With ignore, it
// reports the skipped source on errs and returns nil instead. Other errors
// are returned unchanged.
func handleMissingResource(err error, family, address, what string, ignore bool, errs io.Writer) error {
	if !isNotFound(err) {
		return err
	}
	if ignore {
		fmt.Fprintf(errs, "%s: %s: %s not found, skipped\n", family, address, what)
		return nil
	}
	return fmt.Errorf("%s: %s not found", address, what)
}

// resourceCommand writes command results to out; errs receives notices such
// as skipped sources.
func resourceCommand(ctx context.Context, h *host, family string, args []string, out, errs io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintf(out, "usage: ordosw %s ", family)
		switch family {
		case "input":
			fmt.Fprintln(out, "manifest | list <input-id>/<prefix> | get <input-id>/<key> <destination> [--extract] [--ignore-missing]")
		case "output":
			fmt.Fprintln(out, "action <name> [--element type] [--id id] [--body file] | put <source> <key> [-r | --archive] [--force]")
		default:
			fmt.Fprintln(out, "list|get|put|delete|sync|metadata <arguments> [options]")
			fmt.Fprintln(out, "metadata <key> [name=value ...] [--remove name] [--replace]")
			fmt.Fprintln(out, "get <key> <destination> [-r | --extract] [--ignore-missing]")
			fmt.Fprintln(out, "get <key> <key>... <directory> [--ignore-missing]")
			fmt.Fprintln(out, "put <source> <key> [-r | --archive] [--force] | sync <directory> <prefix> -r [--delete] [--dry-run] [--force]")
		}
		return nil
	}
	verb := args[0]
	if family == "input" && verb == "manifest" {
		if len(args) != 1 {
			return errors.New("usage: ordosw input manifest")
		}
		response, err := h.newRequest(ctx, http.MethodGet, "input", nil, nil)
		if err != nil {
			return err
		}
		r, err := h.send(response)
		if err != nil {
			return err
		}
		defer r.Body.Close()
		_, err = io.Copy(out, r.Body)
		return err
	}
	if family == "input" && verb != "get" && verb != "list" {
		return errors.New("input supports manifest, list and get")
	}
	if family == "output" && verb != "put" {
		return errors.New("output supports put")
	}
	f := flag.NewFlagSet("ordosw "+family+" "+verb, flag.ContinueOnError)
	f.SetOutput(out)
	recursive, force, dry, removeMissing := new(bool), new(bool), new(bool), new(bool)
	pack, extract, ignoreMissing := new(bool), new(bool), new(bool)
	var limits archive.Limits
	if verb == "put" {
		f.BoolVar(pack, "archive", false, "pack a directory into one .tar or .tar.gz object")
	}
	if verb == "get" {
		f.BoolVar(ignoreMissing, "ignore-missing", false, "skip a source that does not exist instead of failing")
		f.BoolVar(extract, "extract", false, "extract a tar or tar.gz object into a local directory")
		f.Int64Var(&limits.Bytes, "max-extracted-bytes", 1<<30, "maximum expanded archive size in bytes")
		f.IntVar(&limits.Entries, "max-archive-entries", 10000, "maximum archive entries")
	}
	offset, length := new(int64), new(int64)
	*length = -1
	cursor := new(string)
	removals, replace := new(repeatedFlag), new(bool)
	if verb == "metadata" {
		f.Var(removals, "remove", "remove this label; repeat for several")
		f.BoolVar(replace, "replace", false, "replace all labels with the supplied assignments")
	}
	if verb == "get" || verb == "list" || verb == "put" || verb == "sync" {
		f.BoolVar(recursive, "recursive", false, "include directory contents recursively")
		f.BoolVar(recursive, "r", false, "include directory contents recursively")
	}
	if verb == "put" || verb == "sync" || verb == "delete" {
		f.BoolVar(force, "force", false, "replace or delete without checking the previous version")
	}
	if verb == "sync" {
		f.BoolVar(dry, "dry-run", false, "show sync changes without writing")
		f.BoolVar(removeMissing, "delete", false, "delete destination objects absent locally")
	}
	if verb == "get" {
		f.Int64Var(offset, "offset", 0, "first byte to download")
		f.Int64Var(length, "length", -1, "bytes to download; -1 reads to the end")
	}
	if verb == "list" {
		f.StringVar(cursor, "cursor", "", "listing continuation cursor")
	}
	positional, err := cliargs.Parse(f, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	want := 1
	switch verb {
	case "get", "put", "sync":
		want = 2
	case "list", "delete":
	case "metadata":
		// The key, then any number of name=value assignments.
		want = -1
		if len(positional) < 1 {
			return errors.New("metadata expects a key")
		}
	default:
		return fmt.Errorf("unknown command %q", verb)
	}
	several := family == "objects" && verb == "get" && len(positional) > 2
	if want >= 0 && len(positional) != want && !several {
		return fmt.Errorf("%s expects %d arguments", verb, want)
	}
	if *offset < 0 || *length < -1 {
		return errors.New("offset and length must be nonnegative (or length -1)")
	}
	if several {
		if *recursive || *extract || *offset != 0 || *length != -1 {
			return errors.New("several sources cannot be combined with --recursive, --extract or byte ranges")
		}
		last := len(positional) - 1
		return getObjectsToDirectory(ctx, h, positional[:last], positional[last], *ignoreMissing, errs)
	}
	address := positional[0]
	if verb == "put" || verb == "sync" {
		address = positional[1]
	}
	var group objects.TransferGroup
	if *recursive && (verb == "get" || verb == "put" || verb == "sync") {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return err
		}
		group = objects.TransferGroup{ID: hex.EncodeToString(id[:]), Operation: verb, Root: address}
	}
	if family == "input" {
		return inputCommand(ctx, h, verb, address, positional, inputOptions{
			recursive: *recursive, extract: *extract, ignoreMissing: *ignoreMissing, cursor: *cursor,
			offset: *offset, length: *length, limits: limits,
		}, out, errs)
	}
	c, key, err := resourceAddress(h, family, address)
	if err != nil {
		return err
	}
	c.group = group
	switch verb {
	case "list":
		delimiter := "/"
		if *recursive {
			delimiter = ""
		}
		page, err := c.list(ctx, key, delimiter, *cursor)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(page)
	case "get":
		if *extract {
			if *recursive || *offset != 0 || *length != -1 {
				return errors.New("--extract cannot be combined with --recursive or byte ranges")
			}
			if positional[1] == "-" {
				return errors.New("--extract requires a destination directory")
			}
			err := c.getArchive(ctx, key, positional[1], limits)
			return handleMissingResource(err, family, address, "object", *ignoreMissing, errs)
		}
		// Listing an absent prefix finds nothing, so a recursive download has
		// no missing source to report.
		if *recursive {
			if *offset != 0 || *length != -1 {
				return errors.New("byte ranges cannot be used with recursive downloads")
			}
			return c.getDirectory(ctx, key, positional[1])
		}
		err := c.getFile(ctx, key, positional[1], *offset, *length)
		return handleMissingResource(err, family, address, "object", *ignoreMissing, errs)
	case "put", "sync":
		if *pack {
			if *recursive {
				return errors.New("use --archive or --recursive, not both")
			}
			object, err := c.putArchive(ctx, positional[0], key, *force)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(object)
		}
		info, err := os.Lstat(positional[0])
		if err != nil {
			return err
		}
		if info.IsDir() && !*recursive {
			return errors.New("directory transfer requires -r or --recursive")
		}
		if key == "" && verb == "put" && !info.IsDir() {
			return errors.New("destination key required")
		}
		return c.putPath(ctx, positional[0], key, transferOptions{
			force: *force, sync: verb == "sync", dry: *dry, delete: *removeMissing,
		}, out)
	case "metadata":
		if len(positional) == 1 && len(*removals) == 0 && !*replace {
			object, err := c.metadata(ctx, key)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(object)
		}
		if *replace && len(*removals) > 0 {
			return errors.New("--replace cannot be combined with --remove")
		}
		metadata, err := metaAssignments(positional[1:])
		if err != nil {
			return err
		}
		object, err := c.writeMetadata(ctx, key, metadata, *removals, *replace)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(object)
	case "delete":
		if *force {
			return c.remove(ctx, key, "", true)
		}
		meta, err := c.head(ctx, keyPath(key))
		if err != nil {
			return err
		}
		return c.remove(ctx, key, meta.ETag, *force)
	}
	return nil
}

// filterByPrefix groups a complete manifest file list by prefix and delimiter.
func filterByPrefix(list []objects.Object, prefix, delimiter string) objects.Page {
	page := objects.Page{Items: []objects.Object{}, Prefixes: []string{}}
	seen := map[string]bool{}
	for _, object := range list {
		if !strings.HasPrefix(object.Key, prefix) {
			continue
		}
		rest := object.Key[len(prefix):]
		if delimiter != "" {
			if idx := strings.Index(rest, delimiter); idx >= 0 {
				group := object.Key[:len(prefix)+idx+len(delimiter)]
				if !seen[group] {
					seen[group] = true
					page.Prefixes = append(page.Prefixes, group)
				}
				continue
			}
		}
		page.Items = append(page.Items, object)
	}
	sort.Strings(page.Prefixes)
	sort.Slice(page.Items, func(i, j int) bool { return page.Items[i].Key < page.Items[j].Key })
	return page
}
