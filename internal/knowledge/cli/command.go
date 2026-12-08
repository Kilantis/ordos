// Package cli implements the knowledge entry commands shared by ordos and ordosw. Each
// executable supplies its existing authenticated HTTP transport. Memories are
// a separate resource with their own commands (internal/memories/cli).
package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

type Send func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error)

// family is the collection segment every request under this package targets.
const family = "knowledge"

// Keys occupy one unpadded base64url path segment. Search filters use raw keys.
var keyEncoding = base64.RawURLEncoding

func encodeKey(key string) string { return keyEncoding.EncodeToString([]byte(key)) }

type Command struct {
	verb   string
	worker bool
	flags  *flag.FlagSet

	scope       string
	key         string
	id          string
	elementType string
	elementID   string
	runID       string
	workflowID  string

	file          string
	entryFile     string
	title         string
	language      string
	mediaType     string
	source        string
	sourceID      string
	sourceURL     string
	sourceVersion string

	etag       string
	mode       string
	cursor     string
	state      string
	indexState string
	create     bool
	revision   int64
	limit      int
	maxBytes   int64
	pageBytes  int
	passage    string
	all        bool
	requestID  string
}

// New declares only flags used by the requested command.
func New(verb string, worker bool, flags *flag.FlagSet) (*Command, error) {
	c := &Command{verb: verb, worker: worker, flags: flags}
	switch verb {
	case "list", "stat", "get", "put", "delete", "exclude", "include", "index", "status", "search", "reindex", "audit":
	default:
		return nil, fmt.Errorf("unknown knowledge command %q", verb)
	}
	if worker && (verb == "exclude" || verb == "include" || verb == "audit" || verb == "status" || verb == "reindex") {
		return nil, fmt.Errorf("%s is an operator command", verb)
	}
	switch verb {
	case "list", "get", "put", "delete", "exclude", "include", "index", "search":
		flags.StringVar(&c.scope, "scope", "", "knowledge entry scope: project, element, run or workflow")
		if !worker {
			flags.StringVar(&c.elementType, "element-type", "", "element type for element scope")
			flags.StringVar(&c.elementID, "element-id", "", "element ID for element scope")
			flags.StringVar(&c.runID, "run-id", "", "run ID for run scope")
			flags.StringVar(&c.workflowID, "workflow-id", "", "workflow ID for workflow scope")
		}
	}
	if verb == "get" || verb == "put" || verb == "delete" || verb == "exclude" || verb == "include" || verb == "index" {
		flags.StringVar(&c.key, "key", "", "knowledge entry key")
	}
	if verb == "search" {
		flags.StringVar(&c.key, "key", "", "filter by exact knowledge entry key")
	}
	if verb == "stat" {
		flags.StringVar(&c.id, "id", "", "opaque knowledge entry ID found in another record (a run activity record, the audit journal, ...)")
	}
	if verb == "put" || verb == "delete" || verb == "exclude" || verb == "include" || verb == "reindex" {
		flags.StringVar(&c.etag, "etag", "", "strong ETag returned by get or a previous mutation")
	}
	if verb == "reindex" {
		flags.BoolVar(&c.all, "all", false, "rebuild the whole knowledge entry index")
		flags.StringVar(&c.id, "id", "", "reindex one knowledge entry by its opaque ID instead of --all")
	}
	if verb == "status" && !worker {
		flags.StringVar(&c.requestID, "request", "", "follow a reindex request")
	}
	if verb == "put" {
		flags.BoolVar(&c.create, "create", false, "allow creation at this scope and key")
		flags.StringVar(&c.file, "file", "", "content file, or - for stdin")
		flags.StringVar(&c.entryFile, "entry-file", "", "JSON or YAML metadata+content body, or - for stdin")
		flags.StringVar(&c.title, "title", "", "knowledge entry title")
		flags.StringVar(&c.mediaType, "media-type", "text/markdown", "content media type: text/markdown or text/plain")
		flags.StringVar(&c.language, "language", "", "content language; omission uses the server default")
		flags.StringVar(&c.source, "source", "", "source name")
		flags.StringVar(&c.sourceID, "source-id", "", "ID of the copied item in the source")
		flags.StringVar(&c.sourceURL, "source-url", "", "URL of the copied item in the source")
		flags.StringVar(&c.sourceVersion, "source-version", "", "source revision")
	}
	if verb == "get" || verb == "put" {
		flags.Int64Var(&c.maxBytes, "max-bytes", 8<<20, "maximum input or assembled content bytes")
	}
	if verb == "get" {
		flags.StringVar(&c.passage, "passage", "", "exact passage returned by search; requires --revision")
		flags.Int64Var(&c.revision, "revision", 0, "require this knowledge entry revision, including for --passage")
		flags.IntVar(&c.pageBytes, "page-bytes", 64<<10, "content bytes requested per page; must fit the server's configured page limit")
	}
	if verb == "list" || verb == "search" {
		flags.StringVar(&c.source, "source", "", "filter by source name")
		flags.StringVar(&c.language, "language", "", "filter by content language")
	}
	if verb == "list" || verb == "audit" {
		flags.StringVar(&c.cursor, "cursor", "", "continuation cursor returned by the server")
	}
	if verb == "list" {
		flags.StringVar(&c.indexState, "index-state", "", "filter by index state: pending, ready, failed, excluded or deleted")
	}
	if verb == "list" && !worker {
		flags.StringVar(&c.state, "state", "", "filter by state: active, excluded or deleted")
	}
	if verb == "list" || verb == "search" || verb == "audit" {
		flags.IntVar(&c.limit, "limit", 0, "maximum results; omission uses the server default")
	}
	if verb == "audit" {
		flags.StringVar(&c.id, "id", "", "filter by knowledge entry ID")
	}
	if verb == "search" {
		flags.StringVar(&c.mode, "mode", "vector", "search mode: vector, text or hybrid")
	}
	return c, nil
}

// identitySegments nests operator routes under their scope. Worker routes
// carry the scope kind in a query; the server supplies the run and element IDs.
func (c *Command) identitySegments() ([]string, error) {
	if c.worker {
		if c.scope == "" {
			return nil, fmt.Errorf("--scope is required")
		}
		if c.scope != "project" && c.scope != "element" && c.scope != "run" && c.scope != "workflow" {
			return nil, fmt.Errorf("--scope must be project, element, run or workflow")
		}
		return []string{family}, nil
	}
	switch c.scope {
	case "project":
		if c.elementType != "" || c.elementID != "" || c.runID != "" || c.workflowID != "" {
			return nil, fmt.Errorf("identity options do not match --scope")
		}
		return []string{"project", family}, nil
	case "element":
		if c.elementType == "" || c.elementID == "" {
			return nil, fmt.Errorf("--element-type and --element-id are required for element scope")
		}
		if c.runID != "" || c.workflowID != "" {
			return nil, fmt.Errorf("identity options do not match --scope")
		}
		return []string{"elements", c.elementType, c.elementID, family}, nil
	case "run":
		if c.runID == "" {
			return nil, fmt.Errorf("--run-id is required for run scope")
		}
		if c.elementType != "" || c.elementID != "" || c.workflowID != "" {
			return nil, fmt.Errorf("identity options do not match --scope")
		}
		return []string{"runs", c.runID, family}, nil
	case "workflow":
		if c.workflowID == "" {
			return nil, fmt.Errorf("--workflow-id is required for workflow scope")
		}
		if c.elementType != "" || c.elementID != "" || c.runID != "" {
			return nil, fmt.Errorf("identity options do not match --scope")
		}
		return []string{"workflows", c.workflowID, family}, nil
	case "":
		return nil, fmt.Errorf("--scope is required")
	default:
		return nil, fmt.Errorf("--scope must be project, element, run or workflow")
	}
}

// keyPath builds the full path to one knowledge entry: the scope-nested prefix plus
// its base64url-encoded key.
func (c *Command) keyPath() ([]string, error) {
	if c.key == "" {
		return nil, fmt.Errorf("--key is required")
	}
	segments, err := c.identitySegments()
	if err != nil {
		return nil, err
	}
	return append(segments, encodeKey(c.key)), nil
}

// jobScopeQuery returns the ?scope= query the worker job routes require.
func (c *Command) jobScopeQuery() url.Values {
	if !c.worker {
		return nil
	}
	return url.Values{"scope": {c.scope}}
}

func (c *Command) Execute(ctx context.Context, args []string, send Send, stdin io.Reader, out io.Writer) error {
	want := 0
	if c.verb == "search" {
		want = 1
	}
	if len(args) != want {
		return fmt.Errorf("knowledge %s expects %d positional arguments", c.verb, want)
	}
	if (c.verb == "put" || c.verb == "get") && (c.maxBytes < 1 || c.maxBytes == 1<<63-1) {
		return fmt.Errorf("--max-bytes must be positive and less than 9223372036854775807")
	}
	if c.verb == "get" && (c.pageBytes < 4 || c.pageBytes > 1<<30) {
		return fmt.Errorf("--page-bytes must be between 4 and 1073741824")
	}
	if c.revision < 0 {
		return fmt.Errorf("--revision must be positive")
	}
	if c.provided("limit") && c.limit < 1 {
		return fmt.Errorf("--limit must be positive")
	}
	switch c.verb {
	case "status":
		q := url.Values{}
		if c.requestID != "" {
			q.Set("request", c.requestID)
		}
		return call(ctx, send, "GET", []string{"indexes", family}, q, nil, "", out)
	case "index":
		path, err := c.keyPath()
		if err != nil {
			return err
		}
		return call(ctx, send, "GET", append(path, "index"), c.jobScopeQuery(), nil, "", out)
	case "reindex":
		if c.all {
			if c.id != "" || c.etag != "" {
				return fmt.Errorf("--all cannot be combined with --id or --etag")
			}
		} else if c.id == "" || c.etag == "" {
			return fmt.Errorf("use --all, or --id with --etag")
		}
		return call(ctx, send, "POST", []string{family + ":reindex"}, nil, knowledge.ReindexRequest{ID: c.id}, c.etag, out)
	case "get":
		return c.get(ctx, send, out)
	case "put":
		return c.put(ctx, send, stdin, out)
	case "stat":
		if c.id == "" {
			return fmt.Errorf("--id is required")
		}
		return call(ctx, send, "POST", []string{family + ":lookup"}, nil, knowledge.LookupRequest{ID: c.id}, "", out)
	case "list":
		path, err := c.identitySegments()
		if err != nil {
			return err
		}
		q, err := c.filters()
		if err != nil {
			return err
		}
		if c.indexState != "" {
			q.Set("indexState", c.indexState)
		}
		if c.state != "" {
			q.Set("state", c.state)
		}
		if c.cursor != "" {
			q.Set("cursor", c.cursor)
		}
		for k, v := range c.jobScopeQuery() {
			q[k] = v
		}
		return call(ctx, send, "GET", path, q, nil, "", out)
	case "audit":
		q := url.Values{}
		if c.id != "" {
			q.Set("entry", c.id)
		}
		if c.cursor != "" {
			q.Set("cursor", c.cursor)
		}
		if c.limit > 0 {
			q.Set("limit", strconv.Itoa(c.limit))
		}
		return call(ctx, send, "GET", []string{"audits", family}, q, nil, "", out)
	case "search":
		if _, err := c.filters(); err != nil {
			return err
		}
		request := knowledge.SearchRequest{Query: args[0], Mode: c.mode, Limit: c.limit}
		if c.scope != "" {
			scope, err := c.selectedScope()
			if err != nil {
				return err
			}
			request.Scopes = []corpus.Scope{scope}
		}
		if c.key != "" {
			request.Keys = []string{c.key}
		}
		if c.source != "" {
			request.Sources = []string{c.source}
		}
		if c.language != "" {
			request.Languages = []string{c.language}
		}
		return call(ctx, send, "POST", []string{family + ":search"}, nil, request, "", out)
	case "delete", "exclude", "include":
		path, err := c.keyPath()
		if err != nil {
			return err
		}
		if c.etag == "" {
			return fmt.Errorf("--etag is required")
		}
		if c.verb == "delete" {
			return call(ctx, send, "DELETE", path, c.jobScopeQuery(), nil, c.etag, out)
		}
		last := len(path) - 1
		path[last] = path[last] + ":" + c.verb
		return call(ctx, send, "POST", path, c.jobScopeQuery(), nil, c.etag, out)
	default:
		return fmt.Errorf("unknown knowledge command %q", c.verb)
	}
}

func (c *Command) provided(name string) bool {
	found := false
	c.flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func (c *Command) selectedScope() (corpus.Scope, error) {
	scope := corpus.Scope{Kind: corpus.ScopeKind(c.scope)}
	if c.scope == "element" {
		scope.Type, scope.ID = c.elementType, c.elementID
	}
	if c.scope == "run" {
		scope.ID = c.runID
	}
	if c.scope == "workflow" {
		scope.ID = c.workflowID
	}
	if c.scope != "element" && (c.elementType != "" || c.elementID != "") || c.scope != "run" && c.runID != "" || c.scope != "workflow" && c.workflowID != "" {
		return scope, fmt.Errorf("identity options do not match --scope")
	}
	if c.worker {
		if scope.Kind != corpus.ProjectScope && scope.Kind != corpus.ElementScope && scope.Kind != corpus.RunScope && scope.Kind != corpus.WorkflowScope {
			return scope, fmt.Errorf("--scope must be project, element, run or workflow")
		}
		return scope, nil
	}
	return scope, scope.Validate()
}

func (c *Command) filters() (url.Values, error) {
	if c.scope != "" {
		if _, err := c.selectedScope(); err != nil {
			return nil, err
		}
	} else if c.elementType != "" || c.elementID != "" || c.runID != "" || c.workflowID != "" {
		return nil, fmt.Errorf("identity options require --scope")
	}
	q := url.Values{}
	for name, value := range map[string]string{"source": c.source, "language": c.language} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if c.limit > 0 {
		q.Set("limit", strconv.Itoa(c.limit))
	}
	return q, nil
}

func request(ctx context.Context, send Send, method string, path []string, query url.Values, body any, etag string) (*http.Response, error) {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	return send(ctx, method, path, query, data, etag)
}

func call(ctx context.Context, send Send, method string, path []string, query url.Values, body any, etag string, out io.Writer) error {
	response, err := request(ctx, send, method, path, query, body, etag)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	// Collection responses are bounded by the configured server limits and streamed.
	_, err = io.Copy(out, response.Body)
	return err
}

func decode(ctx context.Context, send Send, method string, path []string, query url.Values, body any, result any, max int64) (http.Header, error) {
	response, err := request(ctx, send, method, path, query, body, "")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("knowledge entry response exceeds %d bytes", max)
	}
	return response.Header, json.Unmarshal(data, result)
}

// knowledgeEnvelope adds the HTTP ETag to the merged metadata and content response.
type knowledgeEnvelope struct {
	knowledge.Entry
	Content knowledge.ContentPage `json:"content"`
	ETag    string                `json:"etag"`
}

// get reads a cited passage or assembles the content pages.
func (c *Command) get(ctx context.Context, send Send, out io.Writer) error {
	path, err := c.keyPath()
	if err != nil {
		return err
	}
	if c.passage != "" {
		return c.getPassage(ctx, send, path, out)
	}
	limit := c.pageBytes
	if int64(limit) > c.maxBytes {
		limit = max(4, int(c.maxBytes))
	}
	// Leave room for escaped text and metadata without overflowing the reader limit.
	overhead := int64(limit)*6 + 4096
	responseLimit := min(c.maxBytes, math.MaxInt64-1-overhead) + overhead
	scopeQuery := c.jobScopeQuery()
	pageQuery := func(revision, offset int64) url.Values {
		q := url.Values{"limit": {strconv.Itoa(limit)}}
		if revision != 0 {
			q.Set("revision", strconv.FormatInt(revision, 10))
			q.Set("offset", strconv.FormatInt(offset, 10))
		}
		for k, v := range scopeQuery {
			q[k] = v
		}
		return q
	}
	var envelope knowledgeEnvelope
	headers, err := decode(ctx, send, "GET", path, pageQuery(c.revision, 0), nil, &envelope, responseLimit)
	if err != nil {
		return err
	}
	envelope.ETag = headers.Get("ETag")
	if envelope.Content.TotalBytes > c.maxBytes {
		return fmt.Errorf("knowledge entry content exceeds --max-bytes (%d of %d bytes)", envelope.Content.TotalBytes, c.maxBytes)
	}
	if envelope.ID == "" || envelope.Content.ID != envelope.ID || envelope.Content.Revision != envelope.Revision || envelope.Content.Offset != 0 || (c.revision != 0 && envelope.Content.Revision != c.revision) {
		return fmt.Errorf("inconsistent knowledge entry content page")
	}
	if int64(len(envelope.Content.Content)) > c.maxBytes {
		return fmt.Errorf("knowledge entry content exceeds --max-bytes (%d bytes)", c.maxBytes)
	}
	revision := envelope.Content.Revision
	var body bytes.Buffer
	body.WriteString(envelope.Content.Content)
	for next := envelope.Content.NextOffset; next != nil; {
		if *next != int64(body.Len()) || *next <= 0 || *next >= envelope.Content.TotalBytes {
			return fmt.Errorf("knowledge entry content page did not advance")
		}
		var page knowledgeEnvelope
		if _, err := decode(ctx, send, "GET", path, pageQuery(revision, *next), nil, &page, responseLimit); err != nil {
			return err
		}
		if page.ID != envelope.ID || page.Content.ID != envelope.ID || page.Revision != revision || page.Content.Revision != revision || page.Content.Offset != *next || page.Content.TotalBytes != envelope.Content.TotalBytes {
			return fmt.Errorf("inconsistent knowledge entry content page")
		}
		if page.Content.Content == "" {
			return fmt.Errorf("knowledge entry content page did not advance")
		}
		if int64(body.Len()+len(page.Content.Content)) > c.maxBytes {
			return fmt.Errorf("knowledge entry content exceeds --max-bytes (%d bytes)", c.maxBytes)
		}
		body.WriteString(page.Content.Content)
		next = page.Content.NextOffset
	}
	if int64(body.Len()) != envelope.Content.TotalBytes {
		return fmt.Errorf("incomplete knowledge entry content")
	}
	envelope.Content.Offset, envelope.Content.Content, envelope.Content.NextOffset = 0, body.String(), nil
	return json.NewEncoder(out).Encode(envelope)
}

func (c *Command) getPassage(ctx context.Context, send Send, path []string, out io.Writer) error {
	span, err := corpus.ParsePassage(c.passage)
	if err != nil {
		return err
	}
	length := span.End - span.Start
	if c.revision < 1 || length > c.maxBytes || length > int64(c.pageBytes) {
		return fmt.Errorf("--passage requires --revision and must fit --max-bytes and --page-bytes")
	}
	q := url.Values{"revision": {strconv.FormatInt(c.revision, 10)}}
	for k, v := range c.jobScopeQuery() {
		q[k] = v
	}
	var page knowledge.ContentPage
	if _, err := decode(ctx, send, "GET", append(path, "passages", c.passage), q, nil, &page, min(int64(c.pageBytes), c.maxBytes)*6+4096); err != nil {
		return err
	}
	if page.Revision != c.revision || page.Offset != span.Start || int64(len(page.Content)) != length || page.NextOffset != nil {
		return fmt.Errorf("inconsistent knowledge entry passage")
	}
	return json.NewEncoder(out).Encode(page)
}
