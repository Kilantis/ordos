package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// ObjectTarget describes the logical resource; workers resolve identity on the
// server. Job routes bind it from query parameters, since a job's own run and
// element come from its token rather than the request. Operator routes build
// it directly from their nested path instead of binding it from this struct.
type ObjectTarget struct {
	GroupID        string        `query:"groupId" maxLength:"32"`
	GroupOperation string        `query:"groupOperation" enum:"get,put,sync"`
	GroupRoot      string        `query:"groupRoot" maxLength:"2048"`
	Scope          objects.Scope `query:"scope"`
	ElementType    string        `query:"elementType"`
	ElementID      string        `query:"elementId"`
	RunID          string        `query:"runId"`
	JobRunID       string        `query:"jobRunId"`
	InputID        string        `query:"input"`
	Dedicated      bool          `json:"-"`
	// Draft and Version select, for the assets scope, the assets of a
	// definitions draft or of a published version instead of the shared ones.
	Draft   string `json:"-"`
	Version int64  `json:"-"`
	// WorkflowID selects a workflow's storage on operator routes; a job's
	// workflow comes from its run.
	WorkflowID string `json:"-"`
}

type ObjectCatalog interface {
	Head(context.Context, objects.Address) (objects.Object, error)
	Open(context.Context, objects.Address, string, objects.Range) (io.ReadCloser, objects.Object, error)
	Put(context.Context, objects.Address, objects.Object, io.Reader, int64, objects.Condition) (objects.Object, error)
	Delete(context.Context, objects.Address, objects.Condition) error
	List(context.Context, string, objects.ListOptions) (objects.Page, error)
	// Rename points the second address at the bytes catalogued under the
	// first and removes the first, in one transaction. The string is an
	// optional expected ETag for the source.
	Rename(context.Context, objects.Address, objects.Address, string) (objects.Object, error)
	// Metadata reads an object's labels, SetMetadata replaces them and PatchMetadata
	// merges changes into them, a nil value removing that label. All three
	// answer the object with its labels filled; none changes its ETag, which
	// describes the content.
	Metadata(context.Context, objects.Address) (objects.Object, error)
	SetMetadata(context.Context, objects.Address, map[string]string, objects.MetadataLimits, objects.Condition) (objects.Object, error)
	PatchMetadata(context.Context, objects.Address, map[string]*string, objects.MetadataLimits, objects.Condition) (objects.Object, error)
}

type ObjectSession struct {
	Objects   ObjectCatalog
	Namespace string
}

type ObjectStore interface {
	GlobalObjectCatalog
	ObjectActivity
	OpenObjects(context.Context, access.Caller, *access.Job, ObjectTarget, bool) (ObjectSession, error)
	InputManifest(context.Context, access.Caller, *access.Job, ObjectTarget) (InputManifest, error)

	// ForgetRun deletes a run's recorded object activity only (see
	// internal/objects/store/activity.go's ForgetActivity); the catalog,
	// blobs and the run's own execution record are untouched.
	ForgetRun(context.Context, string) error
}

type InputManifest struct {
	Latest string       `json:"latest"`
	Events []InputEvent `json:"events"`
}
type InputEvent struct {
	ID     string           `json:"id"`
	Event  string           `json:"event"`
	At     time.Time        `json:"at"`
	Source EventSource      `json:"source"`
	Values []string         `json:"values"`
	Files  []objects.Object `json:"files"`
}

// ObjectKeyInput carries an unpadded base64url key so slashes remain inside one segment.
type ObjectKeyInput struct {
	Key string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
}

// decodeObjectKey decodes a base64url-encoded path key back to its raw form.
func decodeObjectKey(encoded string) (string, error) {
	raw, err := cursorEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return "", Refusef(InvalidArgument, "field key: invalid base64url encoding %q", cutForMessage(encoded))
	}
	return string(raw), nil
}

// ObjectListParameters is exported so Huma binds its embedded query fields.
type ObjectListParameters struct {
	Prefix    string `query:"prefix"`
	Delimiter string `query:"delimiter"`
	Cursor    string `query:"cursor"`
	Limit     int    `query:"limit" default:"50" minimum:"1" maximum:"1000"`
	Sort      string `query:"sort" default:"key" enum:"key,size" doc:"Column the page is ordered by. Sorting by size lists keys individually and is refused together with a delimiter, which groups by key."`
	Order     string `query:"order" default:"asc" enum:"asc,desc" doc:"Ordering direction. Key breaks the ties size leaves."`
	// Meta and MetaPrefix are repeatable name=value conditions on the
	// object's labels, and are part of what the cursor is bound to for the
	// same reason the prefix is: a page positioned over one set of rows and
	// computed over another skips or repeats keys.
	Meta            []string `query:"meta" doc:"Keep only the objects whose label name is exactly value, spelled name=value. Repeat the parameter to require several labels at once; each repetition is one whole condition, so a comma in a value is an ordinary character."`
	MetaPrefix      []string `query:"metaPrefix" doc:"Keep only the objects whose label name starts with value, spelled name=value, repeatable like meta. An empty value asks only that the object carry the label."`
	IncludeMetadata bool     `query:"includeMetadata" doc:"Report each object's labels in the answer. Without it the metadata field is absent, which says the listing did not report labels, not that the objects carry none."`
}

// Resolve takes the label conditions from the raw query. huma reads a slice
// parameter as one comma-separated value, which would split a label value
// containing a comma; repeating the parameter is this filter's spelling, and
// each repetition stays one whole condition.
func (in *ObjectListParameters) Resolve(ctx huma.Context) []error {
	request, _ := humachi.Unwrap(ctx)
	query := request.URL.Query()
	in.Meta, in.MetaPrefix = query["meta"], query["metaPrefix"]
	return nil
}

// objectMetaConditions parses repeated name=value filters and rejects conflicting values.
func objectMetaConditions(field string, values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	conditions := make(map[string]string, len(values))
	for _, value := range values {
		name, want, found := strings.Cut(value, "=")
		if !found {
			return nil, Refusef(InvalidArgument, "field %s: want name=value, got %q", field, cutForMessage(value))
		}
		if _, exists := conditions[name]; exists {
			return nil, Refusef(InvalidArgument, "field %s: %q is given twice", field, cutForMessage(name))
		}
		conditions[name] = want
	}
	return conditions, nil
}

// ObjectMetadataBody replaces the complete label set.
type ObjectMetadataBody struct {
	Metadata map[string]string `json:"metadata" doc:"The object's labels, by name."`
}

// ObjectMetadataPatchBody sets named labels and removes the explicitly listed names.
type ObjectMetadataPatchBody struct {
	Metadata map[string]string `json:"metadata,omitempty" doc:"Labels to set, by name. Labels this field does not name are left alone."`
	Remove   []string          `json:"remove,omitempty" doc:"Labels to drop, by name. Dropping a label the object does not carry changes nothing."`
}

// metadataDescription describes the metadata route for all scopes.
const metadataDescription = "GET returns the object and its labels. PUT replaces all labels; PATCH sets metadata and removes the named labels. Content replacement and renaming preserve labels. Label writes preserve the content ETag: If-Match checks content changes, not concurrent label edits. Names and values together must fit objectMetadataKiB; otherwise the server returns 413."

// metadataBodyBytes bounds a label request. The configurable budget covers the
// names and values; this covers the JSON carrying them.
const metadataBodyBytes = 2 << 20

type objectListInput struct {
	ObjectTarget
	ObjectListParameters
}

// ObjectInput addresses one object by scope/identity query parameters
// and its key. Only the job-scoped output route uses this shape; every other
// keyed route addresses its key on the path instead (ObjectKeyInput).
type ObjectInput struct {
	ObjectTarget
	Key string `query:"key" required:"true"`
}
type objectWriteInput struct {
	ObjectInput
	IfMatch     string `header:"If-Match"`
	IfNoneMatch string `header:"If-None-Match"`
	Force       bool   `query:"force"`
	Kind        string `query:"kind" default:"file" enum:"file,symlink"`
	Mode        uint32 `query:"mode" default:"420" maximum:"511"`
	body        io.ReadCloser
	size        int64
}

func (in *objectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type objectOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         objects.Object
}
type objectListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         objects.Page
}

// objectMetaOutput reports an object's ETag/size/kind/mode as headers alone,
// no body: the response to HEAD on an object/input content route. Mode is
// included alongside kind so a client can restore a downloaded regular
// file's permission bits without a separate metadata request.
type objectMetaOutput struct {
	ETag          string `header:"ETag"`
	ContentLength string `header:"Content-Length"`
	ObjectSize    string `header:"X-Object-Size"`
	ObjectKind    string `header:"X-Object-Kind"`
	ObjectMode    string `header:"X-Object-Mode"`
	CacheControl  string `header:"Cache-Control"`
}

func objectMetaResponse(obj objects.Object) *objectMetaOutput {
	return &objectMetaOutput{
		ETag:          strconv.Quote(obj.ETag),
		ContentLength: strconv.FormatInt(obj.Size, 10),
		ObjectSize:    strconv.FormatInt(obj.Size, 10),
		ObjectKind:    obj.Kind,
		ObjectMode:    strconv.FormatUint(uint64(obj.Mode), 10),
		CacheControl:  "no-store",
	}
}

func (s *Server) objectSession(ctx context.Context, target ObjectTarget, write bool) (ObjectSession, error) {
	caller, operator := CallerOf(ctx)
	var job *access.Job
	if claims, ok := JobOf(ctx); ok {
		job = &claims
	} else if !operator {
		return ObjectSession{}, Refuse(Forbidden, "authentication required")
	}
	return s.opts.Objects.OpenObjects(ctx, caller, job, target, write)
}

// objectOpErrors declares the additional error statuses object routes can
// return beyond the common refusals: 412 on a version conflict, 413 over the
// artifact size limit, 428 when a deletion supplies neither If-Match nor
// force.
func objectOpErrors() []int {
	return append([]int{http.StatusPreconditionFailed, http.StatusRequestEntityTooLarge, http.StatusPreconditionRequired}, refusals...)
}

var binaryMediaType = map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}

// binaryContentResponses declares a GET/HEAD content route's 200 as raw bytes
// rather than the JSON huma would otherwise infer from the streaming body.
func binaryContentResponses() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {Description: "Object bytes or the requested byte range.", Content: binaryMediaType}}
}

// binaryRequestBody declares a PUT content route's request body as raw bytes.
func binaryRequestBody() *huma.RequestBody {
	return &huma.RequestBody{Required: true, Content: binaryMediaType}
}

func (s *Server) mountObjects(group huma.API, worker bool) {
	if s.opts.Objects == nil {
		return
	}
	if worker {
		s.mountJobObjects(group)
		return
	}
	s.mountGlobalObjects(group)
	s.mountProjectObjects(group)
	s.mountAssetsObjects(group)
	s.mountElementsObjects(group)
	s.mountRunsObjects(group)
	s.mountWorkflowsObjects(group)
}

func (s *Server) objectList(ctx context.Context, target ObjectTarget, in ObjectListParameters) (*objectListOutput, error) {
	session, err := s.objectSession(ctx, target, false)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	metadata, err := objectMetaConditions("meta", in.Meta)
	if err != nil {
		return nil, err
	}
	metaPrefixes, err := objectMetaConditions("metaPrefix", in.MetaPrefix)
	if err != nil {
		return nil, err
	}
	page, err := session.Objects.List(ctx, session.Namespace, objects.ListOptions{
		Prefix: in.Prefix, Delimiter: in.Delimiter, Cursor: in.Cursor, Limit: in.Limit, Sort: in.Sort, Order: in.Order,
		Metadata: metadata, MetaPrefixes: metaPrefixes, IncludeMetadata: in.IncludeMetadata,
	})
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	if page.Items == nil {
		page.Items = []objects.Object{}
	}
	if page.Prefixes == nil {
		page.Prefixes = []string{}
	}
	return &objectListOutput{CacheControl: "no-store", Body: page}, nil
}
func (s *Server) objectHead(ctx context.Context, target ObjectTarget, key string) (*objectMetaOutput, error) {
	session, err := s.objectSession(ctx, target, false)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	obj, err := session.Objects.Head(ctx, objects.Address{Namespace: session.Namespace, Key: key})
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return objectMetaResponse(obj), nil
}
func (s *Server) objectContent(ctx context.Context, target ObjectTarget, key, ifMatch string, offset, length int64) (*huma.StreamResponse, error) {
	session, err := s.objectSession(ctx, target, false)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	match, err := objectMatch(ifMatch)
	if err != nil {
		return nil, err
	}
	address := objects.Address{Namespace: session.Namespace, Key: key}
	body, obj, err := session.Objects.Open(ctx, address, match, objects.Range{Offset: offset, Length: length})
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	// A job's read is attributed transparently inside Open itself, through the
	// actor WithActor bound to session.Objects (see cmd/ordosd/objects.go and
	// internal/objects/store/activity.go's audit); no separate recording
	// call is needed here.
	return s.streamObject(body, obj, offset, length), nil
}

func (s *Server) streamObject(body io.ReadCloser, obj objects.Object, offset, length int64) *huma.StreamResponse {
	size := obj.Size - offset
	if length >= 0 {
		size = min(size, length)
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		defer body.Close()
		out.SetHeader("Content-Type", "application/octet-stream")
		out.SetHeader("Cache-Control", "no-store")
		out.SetHeader("ETag", strconv.Quote(obj.ETag))
		out.SetHeader("Content-Length", strconv.FormatInt(size, 10))
		out.SetHeader("X-Object-Size", strconv.FormatInt(obj.Size, 10))
		out.SetHeader("X-Object-Kind", obj.Kind)
		out.SetHeader("X-Object-Mode", strconv.FormatUint(uint64(obj.Mode), 10))
		out.SetHeader("X-Content-Type-Options", "nosniff")
		out.SetStatus(http.StatusOK)
		if _, err := io.Copy(out.BodyWriter(), body); err != nil {
			s.opts.Log.Warn("object download interrupted", "error", err)
			panic(http.ErrAbortHandler)
		}
	}}
}
func (s *Server) objectPut(ctx context.Context, target ObjectTarget, key, ifMatch, ifNoneMatch string, force, allowMissing bool, kind string, mode uint32, body io.ReadCloser, size int64) (*objectOutput, error) {
	session, err := s.objectSession(ctx, target, true)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	// Condition.RequireExisting below refuses a missing key on its own, but
	// the catalogue checks it only after streaming the body into a blob. This
	// answers 404 before the upload rather than after it.
	if !allowMissing {
		if _, err := session.Objects.Head(ctx, objects.Address{Namespace: session.Namespace, Key: key}); err != nil {
			return nil, s.objectError(ctx, err)
		}
	}
	condition, err := objectCondition(ifMatch, ifNoneMatch, force)
	if err != nil {
		return nil, err
	}
	condition.RequireExisting = !allowMissing
	limit := s.artifactLimit()
	if size > limit {
		return nil, failureOf(http.StatusRequestEntityTooLarge, "object exceeds the configured size limit")
	}
	address := objects.Address{Namespace: session.Namespace, Key: key}
	wrapped := &uploadBody{ReadCloser: http.MaxBytesReader(nil, body, limit)}
	fields := objects.Object{Kind: kind, Mode: mode}
	if kind == "symlink" {
		data, err := io.ReadAll(io.LimitReader(wrapped, 4097))
		if wrapped.tooLarge {
			return nil, failureOf(http.StatusRequestEntityTooLarge, "object exceeds the configured size limit")
		}
		if err != nil {
			return nil, Refuse(InvalidArgument, "cannot read symlink target")
		}
		if len(data) > 4096 {
			return nil, Refuse(InvalidArgument, "symlink target exceeds 4096 bytes")
		}
		fields.Target = string(data)
	}
	obj, err := session.Objects.Put(ctx, address, fields, wrapped, size, condition)
	if wrapped.tooLarge {
		return nil, failureOf(http.StatusRequestEntityTooLarge, "object exceeds the configured size limit")
	}
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	// A job's write is attributed transparently inside Put itself; see
	// objectContent's equivalent comment above.
	return objectResponse(obj), nil
}
func (s *Server) objectDelete(ctx context.Context, target ObjectTarget, key, ifMatch string, force bool) (*emptyResponse, error) {
	session, err := s.objectSession(ctx, target, true)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	condition, err := objectCondition(ifMatch, "", force)
	if err != nil {
		return nil, err
	}
	if !condition.Force && condition.ETag == "" {
		return nil, failureOf(http.StatusPreconditionRequired, "deletion requires If-Match or force")
	}
	if err = session.Objects.Delete(ctx, objects.Address{Namespace: session.Namespace, Key: key}, condition); err != nil {
		return nil, s.objectError(ctx, err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) objectMetadataRead(ctx context.Context, target ObjectTarget, encoded string) (*objectOutput, error) {
	key, err := decodeObjectKey(encoded)
	if err != nil {
		return nil, err
	}
	session, err := s.objectSession(ctx, target, false)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	obj, err := session.Objects.Metadata(ctx, objects.Address{Namespace: session.Namespace, Key: key})
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return objectResponse(obj), nil
}

// objectMetadataWrite applies a patch when changes is non-nil; otherwise it
// replaces all labels, treating a nil replacement as an empty set.
func (s *Server) objectMetadataWrite(ctx context.Context, target ObjectTarget, encoded, ifMatch string, replacement map[string]string, changes map[string]*string) (*objectOutput, error) {
	key, err := decodeObjectKey(encoded)
	if err != nil {
		return nil, err
	}
	session, err := s.objectSession(ctx, target, true)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	match, err := objectMatch(ifMatch)
	if err != nil {
		return nil, err
	}
	address := objects.Address{Namespace: session.Namespace, Key: key}
	limits := objects.MetadataLimits{TotalBytes: int(s.objectMetadataLimit())}
	var obj objects.Object
	if changes != nil {
		obj, err = session.Objects.PatchMetadata(ctx, address, changes, limits, objects.Condition{ETag: match})
	} else {
		if replacement == nil {
			replacement = map[string]string{}
		}
		obj, err = session.Objects.SetMetadata(ctx, address, replacement, limits, objects.Condition{ETag: match})
	}
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return objectResponse(obj), nil
}

// objectRename admits an operator's rename. It requires the scope's delete
// permission alongside the scope's rename permission, because the rename
// removes the old key.
func (s *Server) objectRename(ctx context.Context, removal access.Permission, target ObjectTarget, encoded, destination, match string) (*objectOutput, error) {
	caller, ok := CallerOf(ctx)
	if !ok {
		return nil, Refuse(Forbidden, "an authenticated caller is required")
	}
	if err := s.opts.Guard.Check(caller, removal); err != nil {
		return nil, translateError(ctx, s.opts.Log, "authorize object rename", err)
	}
	return s.renameObject(ctx, target, encoded, destination, match)
}

// renameObject performs the rename itself, once the caller is authorized.
func (s *Server) renameObject(ctx context.Context, target ObjectTarget, encoded, destination, match string) (*objectOutput, error) {
	key, err := decodeObjectKey(encoded)
	if err != nil {
		return nil, err
	}
	session, err := s.objectSession(ctx, target, true)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	expected, err := objectMatch(match)
	if err != nil {
		return nil, err
	}
	obj, err := session.Objects.Rename(ctx, objects.Address{Namespace: session.Namespace, Key: key}, objects.Address{Namespace: session.Namespace, Key: destination}, expected)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return objectResponse(obj), nil
}

// writeObjectContent publishes the job-scoped output attachment. It is the
// one surviving caller of the query-parameter key shape (ObjectInput);
// every other write goes through objectPut.
func (s *Server) writeObjectContent(ctx context.Context, in *objectWriteInput) (*objectOutput, error) {
	return s.objectPut(ctx, in.ObjectTarget, in.Key, in.IfMatch, in.IfNoneMatch, in.Force, true, in.Kind, in.Mode, in.body, in.size)
}

type inputManifestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         InputManifest
}

// readRunInput serves the operator-side read of a run's incoming events. It is
// the same manifest the run's jobs read, addressed by the run instead of by a
// job token.
func (s *Server) readRunInput(ctx context.Context, in *RunPathInput) (*inputManifestOutput, error) {
	target := ObjectTarget{Scope: objects.Input, RunID: in.Run, Dedicated: true}
	if _, err := s.objectSession(ctx, target, false); err != nil {
		return nil, s.objectError(ctx, err)
	}
	caller, _ := CallerOf(ctx)
	manifest, err := s.opts.Objects.InputManifest(ctx, caller, nil, target)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return &inputManifestOutput{CacheControl: "no-store", Body: manifest}, nil
}

func (s *Server) readInputManifest(ctx context.Context, in *struct{ ObjectTarget }) (*inputManifestOutput, error) {
	in.Scope = objects.Input
	in.Dedicated = true
	if _, err := s.objectSession(ctx, in.ObjectTarget, false); err != nil {
		return nil, s.objectError(ctx, err)
	}
	caller, _ := CallerOf(ctx)
	var job *access.Job
	if claims, ok := JobOf(ctx); ok {
		job = &claims
	}
	manifest, err := s.opts.Objects.InputManifest(ctx, caller, job, in.ObjectTarget)
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return &inputManifestOutput{CacheControl: "no-store", Body: manifest}, nil
}

func objectResponse(obj objects.Object) *objectOutput {
	return &objectOutput{ETag: strconv.Quote(obj.ETag), CacheControl: "no-store", Body: obj}
}
func objectMatch(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return "", Refuse(InvalidArgument, "If-Match must contain one strong quoted ETag")
	}
	match, err := strconv.Unquote(value)
	if err != nil || match == "" || strings.ContainsAny(match, "\"\r\n") {
		return "", Refuse(InvalidArgument, "If-Match must contain one strong quoted ETag")
	}
	return match, nil
}
func objectCondition(match, none string, force bool) (objects.Condition, error) {
	if force && (match != "" || none != "") || match != "" && none != "" || none != "" && none != "*" {
		return objects.Condition{}, Refuse(InvalidArgument, "use If-Match, If-None-Match: *, or force")
	}
	etag, err := objectMatch(match)
	return objects.Condition{ETag: etag, Force: force}, err
}
func (s *Server) objectError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, objects.ErrNotFound):
		return Refuse(NotFound, "object not found")
	case errors.Is(err, objects.ErrReadOnly):
		return Refuse(Forbidden, "this collection is closed and cannot be changed")
	case errors.Is(err, objects.ErrConflict):
		return failureOf(http.StatusPreconditionFailed, "object changed; read the current version before retrying, or use force for an intentional replacement")
	case errors.Is(err, objects.ErrTooLarge):
		return failureOf(http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, objects.ErrInvalid):
		return Refuse(InvalidArgument, err.Error())
	}
	return translateError(ctx, s.opts.Log, "access objects", err)
}

// metaChanges turns a merge body into the store's one-map form, where a nil
// value is a removal. It always returns a map, even an empty one, so the write
// path can tell "merge nothing" from "replace with nothing".
func metaChanges(body ObjectMetadataPatchBody) (map[string]*string, error) {
	changes := make(map[string]*string, len(body.Metadata)+len(body.Remove))
	for name, value := range body.Metadata {
		changes[name] = &value
	}
	for _, name := range body.Remove {
		if _, set := changes[name]; set {
			return nil, Refusef(InvalidArgument, "field remove: %q is both set and removed", cutForMessage(name))
		}
		changes[name] = nil
	}
	return changes, nil
}
