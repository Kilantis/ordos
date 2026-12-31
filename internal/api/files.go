package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// FileKind names a kind of file set.
type FileKind string

const (
	// SharedFiles are the global files. A job sees them with the changes of its
	// element, and changes them for its element.
	SharedFiles FileKind = "files"
	// ContextFiles are what one element changed, for people.
	ContextFiles FileKind = "context"
	// KnowledgeFiles belong to a knowledge entry.
	KnowledgeFiles FileKind = "knowledge"
	ScratchFiles   FileKind = "scratch"
	// InputFiles and OutputFiles belong to one item of a run's inputs or
	// outputs.
	InputFiles  FileKind = "input"
	OutputFiles FileKind = "output"
	// DraftFiles and VersionFiles travel with the definitions. A job reads those
	// of its run's version as its resources.
	DraftFiles    FileKind = "draft"
	VersionFiles  FileKind = "version"
	ResourceFiles FileKind = "resources"
)

// FileSet names a set of files. A job names neither its run nor its element,
// which come from its token.
type FileSet struct {
	Kind FileKind
	// Writing distinguishes a write from a read when their grants differ.
	Writing bool
	// Element is a context's element, as type/id.
	Element string
	// Entry is the key of a knowledge entry.
	Entry string
	Run   string
	// Item is the ID of an input or of an output.
	Item  string
	Draft string
	// Import is the proposed draft when an archive changes files and declarations together.
	Import  *DraftContents
	Version int64
}

// FileStore is a set of files bound to one request.
type FileStore interface {
	Head(context.Context, objects.Address) (objects.Object, error)
	Open(ctx context.Context, address objects.Address, etag string, part objects.Range) (io.ReadCloser, objects.Object, error)
	List(ctx context.Context, namespace string, options objects.ListOptions) (objects.Page, error)
	Put(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64, options objectstore.PutOptions) (objects.Object, error)
	Delete(context.Context, objects.Address, objects.Condition) error
	Rename(ctx context.Context, address objects.Address, key string, condition objects.Condition) (objects.Object, error)
	SetLabels(ctx context.Context, address objects.Address, change objectstore.LabelChange, maxBytes int, condition objects.Condition) (objects.Object, error)
	KeepUnretained(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64) error
	RecordCall(ctx context.Context, operation string, outcome activity.Outcome, address objects.Address, submitted string) error
}

// FileSession is what one request may do with a set of files.
type FileSession struct {
	// CommitImport saves the candidate and all file changes in one transaction.
	CommitImport func(string, []objectstore.FileChange) (DefinitionsDraft, error)
	// AllowResources checks draft keys against the revision guarded by Files.
	AllowResources func(...string) error
	Files          FileStore
	Namespace      string
	// Reads and Writes are what the job's access grants. The permission of the
	// route already decided for people.
	Reads, Writes bool
	// Outcome is what the job's writes come to, Retained by default.
	Outcome activity.Outcome
}

func (s FileSession) at(key string) objects.Address {
	return objects.Address{Namespace: s.Namespace, Key: key}
}

// Files opens the sets of files requests address.
type Files interface {
	// Open serves a request on the standard API. The request of a job may
	// belong to a command that makes several.
	Open(context.Context, access.Caller, FileSet, *activity.Group) (FileSession, error)
	// OpenForJob serves a job's request on its context, which may belong to a
	// command. It refuses a job that has ended.
	OpenForJob(context.Context, access.Job, FileSet, *activity.Group) (FileSession, error)
	// OfKnowledge lists the files of a knowledge entry.
	OfKnowledge(ctx context.Context, key string) ([]objects.Object, error)

	// JobInputs returns what the job's step starts from, and RunInputs what
	// started a run.
	JobInputs(context.Context, access.Job) ([]Input, error)
	RunInputs(ctx context.Context, runID string) ([]Input, error)
	// RunOutputs returns what a run's jobs added.
	RunOutputs(ctx context.Context, runID string) ([]Output, error)
	// AddOutput adds an item whose files were sent before it.
	AddOutput(context.Context, access.Job, NewOutput) (activity.Outcome, error)

	// Recorded and OpenRecorded read a version one of the run's calls cites.
	Recorded(ctx context.Context, runID string, version activity.Version) (objects.Object, error)
	OpenRecorded(ctx context.Context, runID string, version activity.Version, etag string, part objects.Range) (io.ReadCloser, objects.Object, error)
}

// fileFamily declares the routes of one kind of file set.
type fileFamily struct {
	kind FileKind
	// path is the family's collection route, name its operation ID suffix and
	// noun how the documentation calls one file.
	path, name, noun string
	// job marks the routes of a job's context. The others need the permissions.
	job                       bool
	list, get, update, delete access.Permission
	// change describes what a write does.
	change                               string
	listed, written, labelled, renamable bool
}

var fileFamilies = []fileFamily{
	{kind: SharedFiles, path: "/files", name: "files", noun: "global file",
		list: access.FilesList, get: access.FilesGet, update: access.FilesUpdate, delete: access.FilesDelete,
		listed: true, written: true, labelled: true, renamable: true},
	{kind: ContextFiles, path: "/contexts/{type}/{id}/files", name: "context-files", noun: "file an element changed",
		list: access.ContextsList, get: access.ContextsGet, update: access.ContextsUpdate, delete: access.ContextsDelete,
		listed: true, written: true, labelled: true},
	{kind: KnowledgeFiles, path: "/knowledge/{entry}/files", name: "knowledge-files", noun: "file of a knowledge entry",
		list: access.KnowledgeList, get: access.KnowledgeGet, update: access.KnowledgeUpdate, delete: access.KnowledgeDelete,
		listed: true, written: true, change: "The entry must exist. Deleting it deletes its files."},
	{kind: DraftFiles, path: "/definitions/drafts/{id}/assets/objects", name: "draft-assets", noun: "draft asset",
		list: access.DefinitionsDraftsGet, get: access.DefinitionsDraftsGet, update: access.DefinitionsDraftsUpdate, delete: access.DefinitionsDraftsUpdate,
		listed: true, written: true, renamable: true, change: "Published versions keep their own files."},
	{kind: VersionFiles, path: "/definitions/versions/{version}/assets/objects", name: "version-assets", noun: "asset of a published version",
		list: access.DefinitionsVersionsGet, get: access.DefinitionsVersionsGet, listed: true},
	{kind: InputFiles, path: "/runs/{run}/input/{item}/files", name: "run-input-files", noun: "file of a run's input", get: access.RunsGet},
	{kind: OutputFiles, path: "/runs/{run}/outputs/{item}/files", name: "run-output-files", noun: "file of a run's output", get: access.RunsGet},
	{kind: ScratchFiles, path: "/runs/{run}/scratch", name: "run-scratch-files", noun: "file the jobs of a run share", list: access.RunsGet, get: access.RunsGet, listed: true},
}

var contextFileFamilies = []fileFamily{
	{kind: SharedFiles, path: "/{jobRun}/files", name: "files", noun: "file the job sees", job: true, listed: true, written: true, labelled: true,
		change: "The change belongs to the run's element; global files stay as they are."},
	{kind: ScratchFiles, path: "/{jobRun}/scratch", name: "scratch", noun: "file the jobs of the run share", job: true, listed: true, written: true, labelled: true,
		change: "Every job of the run sees the change."},
	{kind: KnowledgeFiles, path: "/{jobRun}/knowledge/{entry}/files", name: "knowledge-files", noun: "file of a knowledge entry", job: true, listed: true, written: true,
		change: "The change applies to global knowledge."},
	{kind: ResourceFiles, path: "/{jobRun}/resources", name: "resources", noun: "file published with the run's definitions", job: true, listed: true},
	{kind: InputFiles, path: "/{jobRun}/input/{item}/files", name: "input-files", noun: "file of an input", job: true},
}

var filePathParameters = map[string]string{
	"type":    "The element's type.",
	"entry":   "The entry's key, base64url-encoded (RFC 4648 §5, unpadded).",
	"run":     "The run's ID.",
	"jobRun":  "Job run ID matching the job token.",
	"item":    "The item's ID in the list of inputs or outputs.",
	"version": "The version's number.",
}

func (f fileFamily) operation(op huma.Operation) huma.Operation {
	if op.Errors == nil {
		op.Errors = corpusErrors
	}
	op.OperationID += "-" + f.name
	if f.job {
		op.OperationID = "job-" + op.OperationID
	}
	op.Path = f.path + op.Path
	for segment := range strings.SplitSeq(f.path, "/") {
		name, found := strings.CutPrefix(segment, "{")
		if !found {
			continue
		}
		name = strings.TrimSuffix(name, "}")
		doc := filePathParameters[name]
		switch {
		case name == "id" && f.kind == DraftFiles:
			doc = "The draft's ID."
		case name == "id":
			doc = "The element's identifier."
		}
		op.Parameters = append(op.Parameters, &huma.Param{Name: name, In: "path", Required: true, Description: doc, Schema: &huma.Schema{Type: huma.TypeString}})
	}
	if f.job {
		for name, schema := range map[string]*huma.Schema{
			"groupId":        {Type: huma.TypeString, Description: "32 hexadecimal digits shared by the requests of one command."},
			"groupOperation": {Type: huma.TypeString, Enum: []any{"get", "put", "sync"}},
			"groupRoot":      {Type: huma.TypeString, Description: "What the command names."},
		} {
			op.Parameters = append(op.Parameters, &huma.Param{Name: name, In: "query", Schema: schema})
		}
	}
	return op
}

// registerFileRoute declares a route of the family, behind a permission for
// people.
func registerFileRoute[I, O any, P fileRequest[I]](group huma.API, family fileFamily, permission access.Permission, op huma.Operation, handle func(context.Context, *I) (*O, error)) {
	op = family.operation(op)
	if family.job {
		huma.Register(group, op, handle)
		return
	}
	if permission == access.DefinitionsDraftsUpdate {
		// The handlers check the workflows that use the resource.
		mountHolding(group, permission, op, handle)
		return
	}
	mountReaching(group, permission, func(in *I) (access.Condition, error) { return P(in).reach(family) }, op, handle)
}

// fileRequest is a request on the files of a family.
type fileRequest[I any] interface {
	*I
	reach(fileFamily) (access.Condition, error)
}

// FileRequest is what every request on files has: the path of its family, read
// from the request, the body and, for a job, the command it belongs to. Only the
// routes of a job's context document the command.
type FileRequest struct {
	GroupID        string `query:"groupId" hidden:"true"`
	GroupOperation string `query:"groupOperation" hidden:"true"`
	GroupRoot      string `query:"groupRoot" hidden:"true"`

	param func(string) string
	body  io.ReadCloser
	size  int64
}

func (r *FileRequest) Resolve(ctx huma.Context) []error {
	request, _ := humachi.Unwrap(ctx)
	r.param, r.body, r.size = ctx.Param, request.Body, request.ContentLength
	return nil
}

func (r FileRequest) set(kind FileKind) (FileSet, error) {
	set := FileSet{Kind: kind, Run: r.param("run"), Item: r.param("item")}
	switch kind {
	case ContextFiles:
		set.Element = r.param("type") + "/" + r.param("id")
	case DraftFiles:
		set.Draft = r.param("id")
	case VersionFiles:
		var err error
		if set.Version, err = strconv.ParseInt(r.param("version"), 10, 64); err != nil || set.Version < 1 {
			return set, Refuse(InvalidArgument, "field version: must be a positive number")
		}
	case KnowledgeFiles:
		var err error
		set.Entry, err = decodeKey(r.param("entry"))
		return set, err
	}
	return set, nil
}

// within describes the files under a prefix, as the permissions of the family
// tell them apart: the files of a knowledge entry go with their entry.
func (r FileRequest) within(family fileFamily, prefix string) (access.Condition, error) {
	set, err := r.set(family.kind)
	if err != nil {
		return access.Condition{}, err
	}
	switch family.kind {
	case SharedFiles:
		return access.Condition{Prefix: prefix}, nil
	case ContextFiles:
		return access.Condition{Prefix: prefix, ElementType: r.param("type")}, nil
	case KnowledgeFiles:
		return access.Condition{Prefix: set.Entry}, nil
	}
	return access.Condition{}, nil
}

func (r FileRequest) group() *activity.Group {
	if r.GroupID == "" && r.GroupOperation == "" && r.GroupRoot == "" {
		return nil
	}
	return &activity.Group{ID: r.GroupID, Operation: r.GroupOperation, Root: r.GroupRoot}
}

func (s *Server) openFiles(ctx context.Context, family fileFamily, request FileRequest, writing bool) (FileSession, error) {
	set, err := request.set(family.kind)
	if err != nil {
		return FileSession{}, err
	}
	set.Writing = writing
	group := request.group()
	caller, _ := CallerOf(ctx)
	if group != nil {
		if !family.job && caller.Proof != access.ByJobToken {
			return FileSession{}, Refuse(InvalidArgument, "only the requests of a job belong to a command")
		}
		if err := group.Check(); err != nil {
			return FileSession{}, Refuse(InvalidArgument, err.Error())
		}
	}
	if !family.job {
		session, err := s.opts.Files.Open(ctx, caller, set, group)
		return session, s.fileError(ctx, err)
	}
	claims, err := s.jobClaims(ctx, set.Run)
	if err != nil {
		return FileSession{}, err
	}
	session, err := s.opts.Files.OpenForJob(ctx, claims, set, group)
	return session, s.fileError(ctx, err)
}

// openForReading refuses a read the job's access does not grant, and records it.
func (s *Server) openForReading(ctx context.Context, family fileFamily, request FileRequest, operation, key string) (FileSession, error) {
	session, err := s.openFiles(ctx, family, request, false)
	if err != nil || !family.job || session.Reads {
		return session, err
	}
	return session, s.refuseFileRead(ctx, session, operation, key)
}

func (s *Server) refuseFileRead(ctx context.Context, session FileSession, operation, key string) error {
	if err := session.Files.RecordCall(ctx, operation, activity.Refused, session.at(key), ""); err != nil {
		return s.fileError(ctx, err)
	}
	return Refuse(Forbidden, "the job's access does not grant this read")
}

// decodeKey decodes a key carried as one path segment.
func decodeKey(encoded string) (string, error) {
	raw, err := cursorEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return "", Refusef(InvalidArgument, "field key: invalid base64url encoding %q", cutForMessage(encoded))
	}
	return string(raw), nil
}

// FileInput addresses one file, whose key is one path segment.
type FileInput struct {
	FileRequest
	Key string `path:"key" doc:"The file's key, base64url-encoded (RFC 4648 §5, unpadded)."`
}

func (in FileInput) decode() (string, error) { return decodeKey(in.Key) }

func (in *FileInput) reach(family fileFamily) (access.Condition, error) {
	key, err := in.decode()
	if err != nil {
		return access.Condition{}, err
	}
	return in.within(family, key)
}

type fileListInput struct {
	FileRequest
	Prefix        string    `query:"prefix" doc:"Beginning of the keys to select."`
	Delimiter     string    `query:"delimiter" enum:"/" doc:"Group the keys that continue with a folder, and list each folder once in prefixes. Keys only."`
	Text          string    `query:"q" maxLength:"512" doc:"Text in the key or a label name or value. ASCII letters match either case."`
	Labels        []string  `query:"label,explode" doc:"name=value. Keep the files whose label has this value. Repeat it to require several labels."`
	LabelPrefixes []string  `query:"labelPrefix,explode" doc:"name=value. Keep the files whose label starts with this value; an empty value only requires the label."`
	UpdatedAfter  time.Time `query:"updatedAfter" doc:"Select files changed after this time."`
	UpdatedBefore time.Time `query:"updatedBefore" doc:"Select files changed before this time."`
	OrderBy       string    `query:"orderBy" enum:"key,updated,size" default:"key"`
	Order         string    `query:"order" enum:"asc,desc" doc:"Omission lists keys in ascending order, and the latest change or the largest file first."`
	PageSize      int       `query:"pageSize" default:"50" minimum:"1" maximum:"1000"`
	PageToken     string    `query:"pageToken" doc:"The nextPageToken of the previous page of the same list."`
}

func (in *fileListInput) reach(family fileFamily) (access.Condition, error) {
	return in.within(family, in.Prefix)
}

func (in fileListInput) options() (objects.ListOptions, error) {
	options := objects.ListOptions{Prefix: in.Prefix, Delimiter: in.Delimiter, Text: in.Text, UpdatedAfter: in.UpdatedAfter, UpdatedBefore: in.UpdatedBefore, Sort: in.OrderBy, Order: in.Order}
	var err error
	if options.Labels, err = labelConditions("label", in.Labels); err != nil {
		return options, err
	}
	options.LabelPrefixes, err = labelConditions("labelPrefix", in.LabelPrefixes)
	return options, err
}

// labelConditions parses repeated name=value filters.
func labelConditions(field string, values []string) (map[string]string, error) {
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

// filePage is one page of a list of files.
type filePage struct {
	Items         []objects.Object `json:"items"`
	Prefixes      []string         `json:"prefixes" doc:"With a delimiter, the folders under the prefix."`
	NextPageToken string           `json:"nextPageToken,omitempty"`
}

type fileContentInput struct {
	FileInput
	IfMatch string `header:"If-Match" doc:"Refuse any other version of the content."`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1" doc:"-1 reads to the end."`
}

// FilePutInput writes a file.
type FilePutInput struct {
	FileInput
	IfMatch     string `header:"If-Match"`
	IfNoneMatch string `header:"If-None-Match"`
	Kind        string `query:"kind" default:"file" enum:"file,symlink" doc:"The body of a symlink is its target."`
	Mode        uint32 `query:"mode" default:"420" maximum:"511" doc:"Permission bits, in decimal."`
}

type layerFilePutInput struct {
	FilePutInput
	Base string `query:"base" maxLength:"64" doc:"ETag of the global file the element's version now accounts for, or none when there is no global file. Omission keeps the one it started from."`
}

type fileDeleteInput struct {
	FileInput
	IfMatch string `header:"If-Match"`
}

type fileLabelsInput struct {
	FileInput
	IfMatch string `header:"If-Match" doc:"Refuse a file whose content has changed. Changing labels keeps the ETag."`
	Body    struct {
		Labels map[string]string `json:"labels" doc:"Every label of the file, by name."`
	}
}

type fileLabelsPatchInput struct {
	FileInput
	IfMatch string `header:"If-Match" doc:"Refuse a file whose content has changed. Changing labels keeps the ETag."`
	Body    struct {
		Labels map[string]string `json:"labels,omitempty" doc:"Labels to set, by name. The others stay."`
		Remove []string          `json:"remove,omitempty" doc:"Names of the labels to remove."`
	}
}

type fileRenameInput struct {
	FileInput
	IfMatch string `header:"If-Match"`
	Body    struct {
		Key string `json:"key" minLength:"1" maxLength:"1024" doc:"The file's new key, as text. It must be free."`
	}
}

type fileOutput[T any] struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Status       int
	Body         T
}

func fileBody(file objects.Object) *fileOutput[objects.Object] {
	return &fileOutput[objects.Object]{ETag: strconv.Quote(file.ETag), CacheControl: "no-store", Status: fileStatus(file), Body: file}
}

func fileStatus(file objects.Object) int {
	if file.Created {
		return http.StatusCreated
	}
	return http.StatusOK
}

// fileChange tells a job what became of its write.
type fileChange struct {
	Outcome activity.Outcome `json:"outcome" enum:"retained,unretained" doc:"unretained means the job's access does not grant this write: it is only recorded in the run's activity."`
	File    *objects.Object  `json:"file,omitempty"`
}

func fileChanged(outcome activity.Outcome, file *objects.Object) *fileOutput[fileChange] {
	output := &fileOutput[fileChange]{CacheControl: "no-store", Status: http.StatusOK, Body: fileChange{Outcome: outcome}}
	if file != nil {
		seen := file.ForJob()
		output.ETag, output.Status, output.Body.File = strconv.Quote(file.ETag), fileStatus(*file), &seen
	}
	return output
}

// fileHeaders describes a file's content without a body.
type fileHeaders struct {
	ETag          string `header:"ETag"`
	ContentLength string `header:"Content-Length"`
	Size          string `header:"X-Object-Size"`
	Kind          string `header:"X-Object-Kind"`
	Mode          string `header:"X-Object-Mode"`
	CacheControl  string `header:"Cache-Control"`
}

func headersOf(file objects.Object) *fileHeaders {
	size := strconv.FormatInt(file.Size, 10)
	return &fileHeaders{ETag: strconv.Quote(file.ETag), ContentLength: size, Size: size, Kind: file.Kind, Mode: strconv.FormatUint(uint64(file.Mode), 10), CacheControl: "no-store"}
}

var binaryMediaType = map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}

// binaryContentResponses declares raw bytes rather than the JSON huma would
// infer from a streaming body.
func binaryContentResponses() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {Description: "The file's bytes, or the requested range of them. The X-Object headers give its size, kind and mode.", Content: binaryMediaType}}
}

// binaryRequestBody declares a request body of raw bytes.
func binaryRequestBody() *huma.RequestBody {
	return &huma.RequestBody{Required: true, Content: binaryMediaType}
}

// labelBodyBytes bounds a label request: the setting bounds the names and
// values, this the JSON carrying them.
const labelBodyBytes = 2 << 20

const labelDescription = "Labels belong to the key: replacing the content keeps them, and changing them keeps the content's ETag. Their names and values together must fit fileLabelsKiB; larger labels answer 413."

func (s *Server) mountFiles(group huma.API, families []fileFamily) {
	if s.opts.Files == nil {
		return
	}
	for _, family := range families {
		if family.listed {
			s.mountFileList(group, family)
		}
		s.mountFileReads(group, family)
		if family.written {
			s.mountFileWrites(group, family)
		}
		if family.labelled {
			s.mountFileLabels(group, family)
		}
		if family.renamable {
			s.mountFileRename(group, family)
		}
	}
}

func (s *Server) mountFileList(group huma.API, family fileFamily) {
	registerFileRoute(group, family, family.list, huma.Operation{
		OperationID: "list", Method: http.MethodGet, Errors: refusals, Summary: "List files: " + family.noun,
	}, func(ctx context.Context, in *fileListInput) (*bodyOutput[filePage], error) {
		session, err := s.openForReading(ctx, family, in.FileRequest, activity.List, in.Prefix)
		if err != nil {
			return nil, err
		}
		options, err := in.options()
		if err != nil {
			return nil, err
		}
		// The page size may change between pages.
		binding := queryDigest([]any{session.Namespace, options})
		if options.Cursor, err = decodeCursor(in.PageToken, binding); err != nil {
			return nil, err
		}
		options.Limit = in.PageSize
		page, err := session.Files.List(ctx, session.Namespace, options)
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		if family.job {
			for i := range page.Items {
				page.Items[i] = page.Items[i].ForJob()
			}
		} else {
			for i, file := range page.Items {
				if !s.mayReadFile(ctx, family, session, in.FileRequest, file.Key) {
					page.Items[i].Target = ""
				}
			}
		}
		return body(filePage{Items: page.Items, Prefixes: page.Prefixes, NextPageToken: encodeCursor(binding, page.Next)}), nil
	})
}

func (s *Server) mountFileReads(group huma.API, family fileFamily) {
	registerFileRoute(group, family, family.get, huma.Operation{
		OperationID: "head", Method: http.MethodHead, Path: "/{key}", Summary: "Read a file's size, kind and mode: " + family.noun,
	}, func(ctx context.Context, in *FileInput) (*fileHeaders, error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		session, err := s.openForReading(ctx, family, in.FileRequest, activity.Read, key)
		if err != nil {
			return nil, err
		}
		file, err := session.Files.Head(ctx, session.at(key))
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return headersOf(file), nil
	})
	registerFileRoute(group, family, family.get, huma.Operation{
		OperationID: "read", Method: http.MethodGet, Path: "/{key}", Summary: "Read a file: " + family.noun, Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *fileContentInput) (*huma.StreamResponse, error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		session, err := s.openForReading(ctx, family, in.FileRequest, activity.Read, key)
		if err != nil {
			return nil, err
		}
		etag, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		content, file, err := session.Files.Open(ctx, session.at(key), etag, objects.Range{Offset: in.Offset, Length: in.Length})
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return s.streamFile(content, file, in.Offset, in.Length), nil
	})
}

func (s *Server) streamFile(content io.ReadCloser, file objects.Object, offset, length int64) *huma.StreamResponse {
	size := file.Size - offset
	if length >= 0 {
		size = min(size, length)
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		defer content.Close()
		headers := headersOf(file)
		for name, value := range map[string]string{
			"Content-Type": "application/octet-stream", "Cache-Control": headers.CacheControl, "ETag": headers.ETag, "Content-Length": strconv.FormatInt(size, 10),
			"X-Object-Size": headers.Size, "X-Object-Kind": headers.Kind, "X-Object-Mode": headers.Mode, "X-Content-Type-Options": "nosniff",
		} {
			out.SetHeader(name, value)
		}
		out.SetStatus(http.StatusOK)
		if _, err := io.Copy(out.BodyWriter(), content); err != nil {
			s.opts.Log.Warn("file download interrupted", "error", err)
			panic(http.ErrAbortHandler)
		}
	}}
}

func (s *Server) mountFileWrites(group huma.API, family fileFamily) {
	write := huma.Operation{
		OperationID: "write", Method: http.MethodPut, Path: "/{key}", Summary: "Create or replace a file: " + family.noun, RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
		Description: strings.TrimSpace(family.change + " If-None-Match: * creates the file, If-Match with its ETag replaces the version read, and If-Match: * replaces whatever is there."),
	}
	remove := huma.Operation{
		OperationID: "delete", Method: http.MethodDelete, Path: "/{key}", Summary: "Delete a file: " + family.noun, Description: family.change,
	}
	if family.job {
		registerFileRoute(group, family, "", write, func(ctx context.Context, in *FilePutInput) (*fileOutput[fileChange], error) {
			file, outcome, err := s.putFile(ctx, family, *in, nil)
			if err != nil {
				return nil, err
			}
			return fileChanged(outcome, file), nil
		})
		registerFileRoute(group, family, "", remove, func(ctx context.Context, in *fileDeleteInput) (*fileOutput[fileChange], error) {
			outcome, err := s.deleteFile(ctx, family, *in)
			if err != nil {
				return nil, err
			}
			return fileChanged(outcome, nil), nil
		})
		return
	}
	if family.kind == ContextFiles {
		registerFileRoute(group, family, family.update, write, func(ctx context.Context, in *layerFilePutInput) (*fileOutput[objects.Object], error) {
			var base *string
			switch in.Base {
			case "":
			case "none":
				base = new(string)
			default:
				base = &in.Base
			}
			file, _, err := s.putFile(ctx, family, in.FilePutInput, base)
			if err != nil {
				return nil, err
			}
			return fileBody(*file), nil
		})
		remove.Description = "The element sees the global file again, if there is one."
	} else {
		registerFileRoute(group, family, family.update, write, func(ctx context.Context, in *FilePutInput) (*fileOutput[objects.Object], error) {
			file, _, err := s.putFile(ctx, family, *in, nil)
			if err != nil {
				return nil, err
			}
			return fileBody(*file), nil
		})
	}
	remove.DefaultStatus = http.StatusNoContent
	registerFileRoute(group, family, family.delete, remove, func(ctx context.Context, in *fileDeleteInput) (*emptyResponse, error) {
		if _, err := s.deleteFile(ctx, family, *in); err != nil {
			return nil, err
		}
		return &emptyResponse{}, nil
	})
}

func (s *Server) tooLarge() error {
	return failureOf(http.StatusRequestEntityTooLarge, "the file exceeds the configured size limit")
}

// putFile returns no file when the job's access does not grant the write.
func (s *Server) putFile(ctx context.Context, family fileFamily, in FilePutInput, base *string) (*objects.Object, activity.Outcome, error) {
	key, err := in.decode()
	if err != nil {
		return nil, "", err
	}
	session, err := s.openFiles(ctx, family, in.FileRequest, true)
	if err != nil {
		return nil, "", err
	}
	if family.kind == DraftFiles && !validAssetPath(key) {
		return nil, "", Refuse(InvalidArgument, "a resource needs a relative file path")
	}
	if err := s.allowDraftFiles(ctx, session, key); err != nil {
		return nil, "", err
	}
	retained := !family.job || session.Writes
	var options objectstore.PutOptions
	if retained {
		options.Base = base
		if options.Condition, err = filePrecondition(in.IfMatch, in.IfNoneMatch); err != nil {
			return nil, "", err
		}
	}
	write := putUnder(ctx, session, key, options)
	if !retained {
		write = func(fields objects.Object, content io.Reader, size int64) (objects.Object, error) {
			return objects.Object{}, session.Files.KeepUnretained(ctx, session.at(key), fields, content, size)
		}
	}
	file, err := s.writeFile(ctx, in, write)
	if err != nil {
		return nil, "", err
	}
	if !retained {
		return nil, activity.Unretained, nil
	}
	if !s.mayReadFile(ctx, family, session, in.FileRequest, key) {
		file.Labels = nil
	}
	return &file, activity.Retained, nil
}

type fileWrite func(fields objects.Object, content io.Reader, size int64) (objects.Object, error)

func putUnder(ctx context.Context, session FileSession, key string, options objectstore.PutOptions) fileWrite {
	return func(fields objects.Object, content io.Reader, size int64) (objects.Object, error) {
		return session.Files.Put(ctx, session.at(key), fields, content, size, options)
	}
}

// writeFile bounds the request's body and reads the target of a link from it.
func (s *Server) writeFile(ctx context.Context, in FilePutInput, write fileWrite) (objects.Object, error) {
	limit := s.artifactLimit()
	if in.size > limit {
		return objects.Object{}, s.tooLarge()
	}
	content := &uploadBody{ReadCloser: http.MaxBytesReader(nil, in.body, limit)}
	fields := objects.Object{Kind: in.Kind, Mode: in.Mode}
	if in.Kind == objects.Symlink {
		target, err := io.ReadAll(io.LimitReader(content, 4097))
		switch {
		case content.tooLarge:
			return objects.Object{}, s.tooLarge()
		case err != nil:
			return objects.Object{}, Refuse(InvalidArgument, "could not read the link's target")
		}
		fields.Target = string(target)
	}
	file, err := write(fields, content, in.size)
	if content.tooLarge {
		return objects.Object{}, s.tooLarge()
	}
	if err != nil {
		return objects.Object{}, s.fileError(ctx, err)
	}
	return file, nil
}

func (s *Server) deleteFile(ctx context.Context, family fileFamily, in fileDeleteInput) (activity.Outcome, error) {
	key, err := in.decode()
	if err != nil {
		return "", err
	}
	session, err := s.openFiles(ctx, family, in.FileRequest, true)
	if err != nil {
		return "", err
	}
	if family.job && !session.Writes {
		return activity.Unretained, s.fileError(ctx, session.Files.RecordCall(ctx, activity.Delete, activity.Unretained, session.at(key), ""))
	}
	if err := s.allowDraftFiles(ctx, session, key); err != nil {
		return "", err
	}
	condition, err := filePrecondition(in.IfMatch, "")
	if err != nil {
		return "", err
	}
	return activity.Retained, s.fileError(ctx, session.Files.Delete(ctx, session.at(key), condition))
}

// A write grant alone does not disclose inherited labels or a link's target.
func (s *Server) mayReadFile(ctx context.Context, family fileFamily, session FileSession, request FileRequest, key string) bool {
	if family.job {
		return session.Reads
	}
	reach, err := request.within(family, key)
	if err != nil {
		return false
	}
	caller, _ := CallerOf(ctx)
	return caller.Allow(family.get, reach) == nil
}

func (s *Server) mountFileLabels(group huma.API, family fileFamily) {
	registerFileRoute(group, family, family.get, huma.Operation{
		OperationID: "read-labels-of", Method: http.MethodGet, Path: "/{key}/labels", Summary: "Read a file's description and labels: " + family.noun, Description: labelDescription,
	}, func(ctx context.Context, in *FileInput) (*fileOutput[objects.Object], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		session, err := s.openForReading(ctx, family, in.FileRequest, activity.Read, key)
		if err != nil {
			return nil, err
		}
		file, err := session.Files.Head(ctx, session.at(key))
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		if family.job {
			file = file.ForJob()
		}
		return fileBody(file), nil
	})
	replace := huma.Operation{OperationID: "replace-labels-of", Method: http.MethodPut, Path: "/{key}/labels", Summary: "Replace a file's labels: " + family.noun, Description: labelDescription, MaxBodyBytes: labelBodyBytes}
	update := huma.Operation{OperationID: "update-labels-of", Method: http.MethodPatch, Path: "/{key}/labels", Summary: "Set and remove labels of a file: " + family.noun, Description: labelDescription, MaxBodyBytes: labelBodyBytes}
	replacement := func(in *fileLabelsInput) (labelRequest, error) {
		return labelRequest{in.FileInput, in.IfMatch, objectstore.ReplaceLabels(in.Body.Labels), in.Body}, nil
	}
	merge := func(in *fileLabelsPatchInput) (labelRequest, error) {
		changes := make(map[string]*string, len(in.Body.Labels)+len(in.Body.Remove))
		for name, value := range in.Body.Labels {
			changes[name] = &value
		}
		for _, name := range in.Body.Remove {
			if err := objects.CheckLabelName(name); err != nil {
				return labelRequest{}, Refuse(InvalidArgument, err.Error())
			}
			if _, set := changes[name]; set {
				return labelRequest{}, Refusef(InvalidArgument, "field remove: %q is both set and removed", cutForMessage(name))
			}
			changes[name] = nil
		}
		return labelRequest{in.FileInput, in.IfMatch, objectstore.MergeLabels(changes), in.Body}, nil
	}
	registerLabelChange(s, group, family, replace, replacement)
	registerLabelChange(s, group, family, update, merge)
}

type labelRequest struct {
	file      FileInput
	ifMatch   string
	change    objectstore.LabelChange
	submitted any
}

func registerLabelChange[I any, P fileRequest[I]](s *Server, group huma.API, family fileFamily, op huma.Operation, read func(*I) (labelRequest, error)) {
	apply := func(ctx context.Context, in *I) (*objects.Object, error) {
		request, err := read(in)
		if err != nil {
			return nil, err
		}
		key, err := request.file.decode()
		if err != nil {
			return nil, err
		}
		session, err := s.openFiles(ctx, family, request.file.FileRequest, true)
		if err != nil {
			return nil, err
		}
		if family.job && !session.Writes {
			if err := objects.CheckLabels(request.change(nil), int(s.fileLabelsLimit())); err != nil {
				return nil, s.fileError(ctx, err)
			}
			submitted, err := json.Marshal(request.submitted)
			if err != nil {
				return nil, err
			}
			return nil, s.fileError(ctx, session.Files.RecordCall(ctx, activity.Label, activity.Unretained, session.at(key), string(submitted)))
		}
		etag, err := strongETag(request.ifMatch)
		if err != nil {
			return nil, err
		}
		file, err := session.Files.SetLabels(ctx, session.at(key), request.change, int(s.fileLabelsLimit()), objects.Condition{ETag: etag})
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		if !s.mayReadFile(ctx, family, session, request.file.FileRequest, key) {
			file.Target, file.Labels = "", nil
		}
		return &file, nil
	}
	if family.job {
		registerFileRoute[I, fileOutput[fileChange], P](group, family, "", op, func(ctx context.Context, in *I) (*fileOutput[fileChange], error) {
			file, err := apply(ctx, in)
			switch {
			case err != nil:
				return nil, err
			case file == nil:
				return fileChanged(activity.Unretained, nil), nil
			}
			output := fileChanged(activity.Retained, file)
			output.Status = http.StatusOK
			return output, nil
		})
		return
	}
	registerFileRoute[I, fileOutput[objects.Object], P](group, family, family.update, op, func(ctx context.Context, in *I) (*fileOutput[objects.Object], error) {
		file, err := apply(ctx, in)
		if err != nil {
			return nil, err
		}
		return fileBody(*file), nil
	})
}

// allowDraftFiles refuses to change resources of a draft used by workflows the
// caller may not change. The files of other families are checked with the route.
func (s *Server) allowDraftFiles(ctx context.Context, session FileSession, keys ...string) error {
	if session.AllowResources == nil {
		return nil
	}
	if err := session.AllowResources(keys...); err != nil {
		return translateError(ctx, s.opts.Log, "change draft resources", err)
	}
	return nil
}

// allowRename requires deleting the former key and writing the new one. The
// route already requires writing the former.
func (s *Server) allowRename(ctx context.Context, family fileFamily, request FileRequest, from, to string) error {
	if family.kind == DraftFiles {
		return nil
	}
	former, err := request.within(family, from)
	if err != nil {
		return err
	}
	next, err := request.within(family, to)
	if err != nil {
		return err
	}
	if err := allow(ctx, family.delete, former); err != nil {
		return err
	}
	return allow(ctx, family.update, next)
}

func (s *Server) mountFileRename(group huma.API, family fileFamily) {
	registerFileRoute(group, family, family.update, huma.Operation{
		OperationID: "rename", Method: http.MethodPost, Path: "/{key}:rename", Summary: "Rename a file: " + family.noun,
		Description: "Move the file to a free key. Its content, its ETag and its labels stay. An occupied key is refused. Renaming also needs the permission to delete.",
	}, func(ctx context.Context, in *fileRenameInput) (*fileOutput[objects.Object], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		if err := s.allowRename(ctx, family, in.FileRequest, key, in.Body.Key); err != nil {
			return nil, err
		}
		session, err := s.openFiles(ctx, family, in.FileRequest, true)
		if err != nil {
			return nil, err
		}
		if err := s.allowDraftFiles(ctx, session, key, in.Body.Key); err != nil {
			return nil, err
		}
		etag, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		if family.kind == DraftFiles && !validAssetPath(in.Body.Key) {
			return nil, Refuse(InvalidArgument, "a resource needs a relative file path")
		}
		file, err := session.Files.Rename(ctx, session.at(key), in.Body.Key, objects.Condition{ETag: etag})
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		if !s.mayReadFile(ctx, family, session, in.FileRequest, key) {
			file.Target, file.Labels = "", nil
		}
		return fileBody(file), nil
	})
}

// strongETag reads an optional If-Match header: the version it names, or
// nothing when any version will do.
func strongETag(value string) (string, error) {
	if value == "" || value == "*" {
		return "", nil
	}
	etag, err := strconv.Unquote(value)
	if err != nil || value[0] != '"' || etag == "" || strings.ContainsAny(etag, "\"\r\n") {
		return "", Refuse(InvalidArgument, "If-Match must contain one strong quoted ETag, or *")
	}
	return etag, nil
}

// precondition requires an explicit creation or replacement policy.
func precondition(ifMatch, ifNoneMatch, noun string) (create bool, etag string, err error) {
	switch {
	case ifMatch != "" && ifNoneMatch != "" || ifNoneMatch != "" && ifNoneMatch != "*":
		return false, "", Refuse(InvalidArgument, "use either If-Match or If-None-Match: *")
	case ifNoneMatch != "":
		return true, "", nil
	case ifMatch == "":
		return false, "", Refuse(PreconditionRequired, "send If-None-Match: * to create the "+noun+", If-Match with its ETag to replace it, or If-Match: * to replace whatever is there")
	}
	etag, err = strongETag(ifMatch)
	return false, etag, err
}

const conditionalWrite = "If-Match with an ETag refuses to replace any other version; If-None-Match: * with allowMissing=true refuses to replace any."

// optionalPrecondition reads the condition of a change that can go without.
func optionalPrecondition(ifMatch, ifNoneMatch string, allowMissing bool) (create bool, etag string, err error) {
	if ifMatch == "" && ifNoneMatch == "" {
		return false, "", nil
	}
	create, etag, err = precondition(ifMatch, ifNoneMatch, "")
	if err == nil && create && !allowMissing {
		err = Refuse(InvalidArgument, "creation requires allowMissing=true")
	}
	return create, etag, err
}

func filePrecondition(ifMatch, ifNoneMatch string) (objects.Condition, error) {
	create, etag, err := precondition(ifMatch, ifNoneMatch, "file")
	return objects.Condition{Create: create, ETag: etag}, err
}

func (s *Server) fileError(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, objects.ErrNotFound):
		return Refuse(NotFound, "no such file")
	case errors.Is(err, objects.ErrReadOnly):
		return Refuse(Forbidden, "these files are closed and cannot be changed")
	case errors.Is(err, objects.ErrConflict):
		return refusePrecondition(RevisionConflict, "the key holds another version, or is already in use")
	case errors.Is(err, objects.ErrTooLarge):
		return failureOf(http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, objects.ErrInvalid):
		return Refuse(InvalidArgument, err.Error())
	}
	return s.corpusError(ctx, err)
}
