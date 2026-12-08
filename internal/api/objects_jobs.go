package api

import (
	"context"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// --- job-scoped objects/input: /api/v1/jobRuns/{jobRun}/... ---

type jobObjectKeyInput struct {
	ObjectTarget
	ObjectKeyInput
}
type jobObjectContentInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type jobObjectWriteInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Force        bool   `query:"force"`
	AllowMissing bool   `query:"allowMissing"`
	Kind         string `query:"kind" default:"file" enum:"file,symlink"`
	Mode         uint32 `query:"mode" default:"420" maximum:"511"`
	body         io.ReadCloser
	size         int64
}

func (in *jobObjectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type jobObjectDeleteInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}

type jobObjectRenameInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type jobObjectMetadataInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataBody
}
type jobObjectMetadataPatchInput struct {
	ObjectTarget
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataPatchBody
}

// JobInputKeyInput addresses one attachment of one incoming event. Event is a
// plain integer index into the manifest (inputNamespace, cmd/ordosd/objects.go),
// not base64: only Key is, since an event can hold several files.
type JobInputKeyInput struct {
	Event string `path:"event" doc:"The event's ordinal in the input manifest, starting at 1."`
	ObjectKeyInput
}
type jobInputContentInput struct {
	JobInputKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}

func (s *Server) mountJobObjects(group huma.API) {
	huma.Register(group, huma.Operation{
		OperationID: "job-list-elements", Summary: "List elements",
		Method: http.MethodGet, Path: "/{jobRun}/elements", Errors: refusals,
	}, s.queryJobElements)

	huma.Register(group, huma.Operation{
		OperationID: "job-list-objects", Summary: "List objects by prefix",
		Method: http.MethodGet, Path: "/{jobRun}/objects", Errors: refusals,
	}, s.listJobObjects)
	huma.Register(group, huma.Operation{
		OperationID: "job-head-objects", Summary: "Read an object's metadata",
		Method: http.MethodHead, Path: "/{jobRun}/objects/{key}", Errors: objectOpErrors(),
	}, s.headJobObjects)
	huma.Register(group, huma.Operation{
		OperationID: "job-read-objects", Summary: "Read an object's content",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: "/{jobRun}/objects/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getJobObjects)
	huma.Register(group, huma.Operation{
		OperationID: "job-write-objects", Summary: "Create or replace an object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: "/{jobRun}/objects/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putJobObjects)
	huma.Register(group, huma.Operation{
		OperationID: "job-delete-objects", Summary: "Delete an object",
		Method: http.MethodDelete, Path: "/{jobRun}/objects/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteJobObjects)
	// A job needs no rename permission of its own: like every other write,
	// the rename is admitted by the write access the job declared for that
	// scope, which already covers removing a key.
	huma.Register(group, huma.Operation{
		OperationID: "job-rename-objects", Summary: "Rename an object",
		Description: renameDescription, Method: http.MethodPost, Path: "/{jobRun}/objects/{key}:rename", Errors: objectOpErrors(),
	}, s.renameJobObjects)

	// Labels need no grant of their own for a job: they are part of the
	// object, so reading them is the read the job declared for that scope and
	// writing them is that scope's write.
	huma.Register(group, huma.Operation{
		OperationID: "job-read-objects-metadata", Summary: "Read an object's labels",
		Description: metadataDescription, Method: http.MethodGet, Path: "/{jobRun}/objects/{key}/metadata", Errors: objectOpErrors(),
	}, s.readJobObjectMetadata)
	huma.Register(group, huma.Operation{
		OperationID: "job-replace-objects-metadata", Summary: "Replace an object's labels",
		Description: metadataDescription, Method: http.MethodPut, Path: "/{jobRun}/objects/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.replaceJobObjectMetadata)
	huma.Register(group, huma.Operation{
		OperationID: "job-update-objects-metadata", Summary: "Update an object's labels",
		Description: metadataDescription, Method: http.MethodPatch, Path: "/{jobRun}/objects/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.updateJobObjectMetadata)

	huma.Register(group, huma.Operation{
		OperationID: "job-read-input", Summary: "Read incoming events and attachments",
		Description: "The manifest: every incoming event with its attached file objects embedded.",
		Method:      http.MethodGet, Path: "/{jobRun}/input", Errors: refusals,
	}, s.readInputManifest)
	huma.Register(group, huma.Operation{
		OperationID: "job-head-input-content", Summary: "Read an input attachment's metadata",
		Method: http.MethodHead, Path: "/{jobRun}/input/{event}/{key}", Errors: objectOpErrors(),
	}, s.headJobInput)
	huma.Register(group, huma.Operation{
		OperationID: "job-read-input-content", Summary: "Read an input attachment",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: "/{jobRun}/input/{event}/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getJobInput)

	huma.Register(group, huma.Operation{
		OperationID: "job-write-output-content", Summary: "Publish an output attachment",
		Method: http.MethodPut, Path: "/{jobRun}/output/content", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, func(ctx context.Context, in *objectWriteInput) (*objectOutput, error) {
		in.Scope = objects.Output
		in.Dedicated = true
		return s.writeObjectContent(ctx, in)
	})
}

func (s *Server) listJobObjects(ctx context.Context, in *objectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, in.ObjectTarget, in.ObjectListParameters)
}
func (s *Server) headJobObjects(ctx context.Context, in *jobObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, in.ObjectTarget, key)
}
func (s *Server) getJobObjects(ctx context.Context, in *jobObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, in.ObjectTarget, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putJobObjects(ctx context.Context, in *jobObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, in.ObjectTarget, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteJobObjects(ctx context.Context, in *jobObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, in.ObjectTarget, key, in.IfMatch, in.Force)
}
func (s *Server) renameJobObjects(ctx context.Context, in *jobObjectRenameInput) (*objectOutput, error) {
	return s.renameObject(ctx, in.ObjectTarget, in.Key, in.Body.Key, in.IfMatch)
}
func (s *Server) readJobObjectMetadata(ctx context.Context, in *jobObjectKeyInput) (*objectOutput, error) {
	return s.objectMetadataRead(ctx, in.ObjectTarget, in.Key)
}
func (s *Server) replaceJobObjectMetadata(ctx context.Context, in *jobObjectMetadataInput) (*objectOutput, error) {
	return s.objectMetadataWrite(ctx, in.ObjectTarget, in.Key, in.IfMatch, in.Body.Metadata, nil)
}
func (s *Server) updateJobObjectMetadata(ctx context.Context, in *jobObjectMetadataPatchInput) (*objectOutput, error) {
	changes, err := metaChanges(in.Body)
	if err != nil {
		return nil, err
	}
	return s.objectMetadataWrite(ctx, in.ObjectTarget, in.Key, in.IfMatch, nil, changes)
}
func (s *Server) headJobInput(ctx context.Context, in *JobInputKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Input, InputID: in.Event, Dedicated: true}, key)
}
func (s *Server) getJobInput(ctx context.Context, in *jobInputContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Input, InputID: in.Event, Dedicated: true}, key, in.IfMatch, in.Offset, in.Length)
}

func (s *Server) queryJobElements(ctx context.Context, in *elementsQuery) (*elementsOutput, error) {
	job, ok := JobOf(ctx)
	if !ok {
		return nil, Refuse(Forbidden, "a job is required")
	}
	if _, err := s.opts.Jobs.Context(ctx, job.Execution); err != nil {
		return nil, translateError(ctx, s.opts.Log, "list elements", err)
	}
	return s.queryElements(ctx, in)
}
