package api

import (
	"context"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// --- project-scope objects: /api/v1/project/objects/... ---

// The scopeObject* inputs serve the two scopes a name alone addresses,
// project and assets: their routes take the object's key and nothing else.
// Element- and run-scope objects bind their owner's path segments as well.
type scopeObjectListInput struct {
	ObjectListParameters
}
type scopeObjectContentInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type scopeObjectWriteInput struct {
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

func (in *scopeObjectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type scopeObjectDeleteInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}

// renameDescription describes the rename action for every operator scope.
const renameDescription = "Point a free key at this object's bytes and remove the old key, in one transaction. The blob is content-addressed and never moves, so the object keeps its ETag, its content and its place in the run diff, which reports one rename carrying the key it came from. An occupied destination is refused. `If-Match` makes the rename conditional on the version read."

// ObjectRenameBody carries the destination of a rename. The key is raw here,
// not base64url: it is a JSON string, not a path segment, so nothing needs
// encoding away.
type ObjectRenameBody struct {
	Key string `json:"key" minLength:"1" maxLength:"1024" doc:"The key the object takes, raw. It must be free."`
}

type scopeObjectRenameInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type scopeObjectMetadataInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataBody
}
type scopeObjectMetadataPatchInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataPatchBody
}

// mountScopeObjectMetadata mounts the three label routes of a scope addressed by
// key alone, project and assets.
func (s *Server) mountScopeObjectMetadata(group huma.API, base, name string, scope objects.Scope, read, update access.Permission) {
	target := ObjectTarget{Scope: scope}
	mount(group, read, huma.Operation{
		OperationID: "read-" + name + "-objects-metadata", Summary: "Read a " + name + "-scope object's labels",
		Description: metadataDescription, Method: http.MethodGet, Path: base + "/{key}/metadata", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *ObjectKeyInput) (*objectOutput, error) {
		return s.objectMetadataRead(ctx, target, in.Key)
	})
	mount(group, update, huma.Operation{
		OperationID: "replace-" + name + "-objects-metadata", Summary: "Replace a " + name + "-scope object's labels",
		Description: metadataDescription, Method: http.MethodPut, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, func(ctx context.Context, in *scopeObjectMetadataInput) (*objectOutput, error) {
		return s.objectMetadataWrite(ctx, target, in.Key, in.IfMatch, in.Body.Metadata, nil)
	})
	mount(group, update, huma.Operation{
		OperationID: "update-" + name + "-objects-metadata", Summary: "Update a " + name + "-scope object's labels",
		Description: metadataDescription, Method: http.MethodPatch, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, func(ctx context.Context, in *scopeObjectMetadataPatchInput) (*objectOutput, error) {
		changes, err := metaChanges(in.Body)
		if err != nil {
			return nil, err
		}
		return s.objectMetadataWrite(ctx, target, in.Key, in.IfMatch, nil, changes)
	})
}

func (s *Server) mountProjectObjects(group huma.API) {
	base := "/project/objects"
	mount(group, access.ProjectObjectsList, huma.Operation{
		OperationID: "list-project-objects", Summary: "List project-scope objects by prefix",
		Method: http.MethodGet, Path: base, Errors: refusals,
	}, s.listProjectObjects)
	mount(group, access.ProjectObjectsGet, huma.Operation{
		OperationID: "head-project-objects", Summary: "Read a project-scope object's metadata",
		Method: http.MethodHead, Path: base + "/{key}", Errors: objectOpErrors(),
	}, s.headProjectObjects)
	mount(group, access.ProjectObjectsGet, huma.Operation{
		OperationID: "read-project-objects", Summary: "Read a project-scope object",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: base + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getProjectObjects)
	mount(group, access.ProjectObjectsUpdate, huma.Operation{
		OperationID: "write-project-objects", Summary: "Create or replace a project-scope object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: base + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putProjectObjects)
	mount(group, access.ProjectObjectsDelete, huma.Operation{
		OperationID: "delete-project-objects", Summary: "Delete a project-scope object",
		Method: http.MethodDelete, Path: base + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteProjectObjects)
	mount(group, access.ProjectObjectsRename, huma.Operation{
		OperationID: "rename-project-objects", Summary: "Rename a project-scope object",
		Description: renameDescription, Method: http.MethodPost, Path: base + "/{key}:rename", Errors: objectOpErrors(),
	}, s.renameProjectObjects)
	s.mountScopeObjectMetadata(group, base, "project", objects.Project, access.ProjectObjectsMetadataGet, access.ProjectObjectsMetadataUpdate)
}

func (s *Server) listProjectObjects(ctx context.Context, in *scopeObjectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, ObjectTarget{Scope: objects.Project}, in.ObjectListParameters)
}
func (s *Server) headProjectObjects(ctx context.Context, in *ObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Project}, key)
}
func (s *Server) getProjectObjects(ctx context.Context, in *scopeObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Project}, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putProjectObjects(ctx context.Context, in *scopeObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, ObjectTarget{Scope: objects.Project}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteProjectObjects(ctx context.Context, in *scopeObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, ObjectTarget{Scope: objects.Project}, key, in.IfMatch, in.Force)
}
func (s *Server) renameProjectObjects(ctx context.Context, in *scopeObjectRenameInput) (*objectOutput, error) {
	return s.objectRename(ctx, access.ProjectObjectsDelete, ObjectTarget{Scope: objects.Project}, in.Key, in.Body.Key, in.IfMatch)
}

// --- asset-scope objects: /api/v1/assets/objects/... ---

// Shared assets remain mutable during a run. Versioned assets are addressed
// separately through the run's definitions version.
func (s *Server) mountAssetsObjects(group huma.API) {
	base := "/assets/objects"
	mount(group, access.AssetsObjectsList, huma.Operation{
		OperationID: "list-assets-objects", Summary: "List asset objects by prefix",
		Method: http.MethodGet, Path: base, Errors: refusals,
	}, s.listAssetsObjects)
	mount(group, access.AssetsObjectsGet, huma.Operation{
		OperationID: "head-assets-objects", Summary: "Read an asset object's metadata",
		Method: http.MethodHead, Path: base + "/{key}", Errors: objectOpErrors(),
	}, s.headAssetsObjects)
	mount(group, access.AssetsObjectsGet, huma.Operation{
		OperationID: "read-assets-objects", Summary: "Read an asset object",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: base + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getAssetsObjects)
	mount(group, access.AssetsObjectsUpdate, huma.Operation{
		OperationID: "write-assets-objects", Summary: "Create or replace an asset object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it. Changes affect subsequent reads of shared assets, including active runs.",
		Method:      http.MethodPut, Path: base + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putAssetsObjects)
	mount(group, access.AssetsObjectsDelete, huma.Operation{
		OperationID: "delete-assets-objects", Summary: "Delete an asset object",
		Description: "Remove the shared asset key. Subsequent reads no longer find it, including reads by active runs.",
		Method:      http.MethodDelete, Path: base + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteAssetsObjects)
	mount(group, access.AssetsObjectsRename, huma.Operation{
		OperationID: "rename-assets-objects", Summary: "Rename an asset object",
		Description: renameDescription, Method: http.MethodPost, Path: base + "/{key}:rename", Errors: objectOpErrors(),
	}, s.renameAssetsObjects)
	s.mountScopeObjectMetadata(group, base, "assets", objects.Assets, access.AssetsObjectsMetadataGet, access.AssetsObjectsMetadataUpdate)
}

func (s *Server) listAssetsObjects(ctx context.Context, in *scopeObjectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, ObjectTarget{Scope: objects.Assets}, in.ObjectListParameters)
}
func (s *Server) headAssetsObjects(ctx context.Context, in *ObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Assets}, key)
}
func (s *Server) getAssetsObjects(ctx context.Context, in *scopeObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Assets}, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putAssetsObjects(ctx context.Context, in *scopeObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, ObjectTarget{Scope: objects.Assets}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteAssetsObjects(ctx context.Context, in *scopeObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, ObjectTarget{Scope: objects.Assets}, key, in.IfMatch, in.Force)
}
func (s *Server) renameAssetsObjects(ctx context.Context, in *scopeObjectRenameInput) (*objectOutput, error) {
	return s.objectRename(ctx, access.AssetsObjectsDelete, ObjectTarget{Scope: objects.Assets}, in.Key, in.Body.Key, in.IfMatch)
}

// --- element-scope objects: /api/v1/elements/{type}/{id}/objects/... ---

type elementsObjectListInput struct {
	ElementPathInput
	ObjectListParameters
}
type elementsObjectKeyInput struct {
	ElementPathInput
	ObjectKeyInput
}
type elementsObjectContentInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type elementsObjectWriteInput struct {
	ElementPathInput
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

func (in *elementsObjectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type elementsObjectDeleteInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}

type elementsObjectRenameInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type elementsObjectMetadataInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataBody
}
type elementsObjectMetadataPatchInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataPatchBody
}

func (s *Server) mountElementsObjects(group huma.API) {
	base := "/elements/{type}/{id}/objects"
	mount(group, access.ElementsObjectsList, huma.Operation{
		OperationID: "list-elements-objects", Summary: "List an element's objects by prefix",
		Method: http.MethodGet, Path: base, Errors: refusals,
	}, s.listElementsObjects)
	mount(group, access.ElementsObjectsGet, huma.Operation{
		OperationID: "head-elements-objects", Summary: "Read an element-scope object's metadata",
		Method: http.MethodHead, Path: base + "/{key}", Errors: objectOpErrors(),
	}, s.headElementsObjects)
	mount(group, access.ElementsObjectsGet, huma.Operation{
		OperationID: "read-elements-objects", Summary: "Read an element-scope object",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: base + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getElementsObjects)
	mount(group, access.ElementsObjectsUpdate, huma.Operation{
		OperationID: "write-elements-objects", Summary: "Create or replace an element-scope object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: base + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putElementsObjects)
	mount(group, access.ElementsObjectsDelete, huma.Operation{
		OperationID: "delete-elements-objects", Summary: "Delete an element-scope object",
		Method: http.MethodDelete, Path: base + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteElementsObjects)
	mount(group, access.ElementsObjectsRename, huma.Operation{
		OperationID: "rename-elements-objects", Summary: "Rename an element-scope object",
		Description: renameDescription, Method: http.MethodPost, Path: base + "/{key}:rename", Errors: objectOpErrors(),
	}, s.renameElementsObjects)
	mount(group, access.ElementsObjectsMetadataGet, huma.Operation{
		OperationID: "read-elements-objects-metadata", Summary: "Read an element-scope object's labels",
		Description: metadataDescription, Method: http.MethodGet, Path: base + "/{key}/metadata", Errors: objectOpErrors(),
	}, s.readElementsObjectMetadata)
	mount(group, access.ElementsObjectsMetadataUpdate, huma.Operation{
		OperationID: "replace-elements-objects-metadata", Summary: "Replace an element-scope object's labels",
		Description: metadataDescription, Method: http.MethodPut, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.replaceElementsObjectMetadata)
	mount(group, access.ElementsObjectsMetadataUpdate, huma.Operation{
		OperationID: "update-elements-objects-metadata", Summary: "Update an element-scope object's labels",
		Description: metadataDescription, Method: http.MethodPatch, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.updateElementsObjectMetadata)
}

func (s *Server) listElementsObjects(ctx context.Context, in *elementsObjectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, in.ObjectListParameters)
}
func (s *Server) headElementsObjects(ctx context.Context, in *elementsObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, key)
}
func (s *Server) getElementsObjects(ctx context.Context, in *elementsObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putElementsObjects(ctx context.Context, in *elementsObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteElementsObjects(ctx context.Context, in *elementsObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, key, in.IfMatch, in.Force)
}
func (s *Server) renameElementsObjects(ctx context.Context, in *elementsObjectRenameInput) (*objectOutput, error) {
	return s.objectRename(ctx, access.ElementsObjectsDelete, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, in.Key, in.Body.Key, in.IfMatch)
}
func (s *Server) readElementsObjectMetadata(ctx context.Context, in *elementsObjectKeyInput) (*objectOutput, error) {
	return s.objectMetadataRead(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, in.Key)
}
func (s *Server) replaceElementsObjectMetadata(ctx context.Context, in *elementsObjectMetadataInput) (*objectOutput, error) {
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, in.Key, in.IfMatch, in.Body.Metadata, nil)
}
func (s *Server) updateElementsObjectMetadata(ctx context.Context, in *elementsObjectMetadataPatchInput) (*objectOutput, error) {
	changes, err := metaChanges(in.Body)
	if err != nil {
		return nil, err
	}
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Element, ElementType: in.Type, ElementID: in.ID}, in.Key, in.IfMatch, nil, changes)
}

// --- run-scope objects: /api/v1/runs/{run}/objects/... ---

// RunPathInput must be exported so Huma binds it when embedded in route inputs.
type RunPathInput struct {
	Run string `path:"run" doc:"Run ID."`
}

type WorkflowPathInput struct {
	Workflow string `path:"workflow" doc:"Workflow ID."`
}

type runsObjectListInput struct {
	RunPathInput
	ObjectListParameters
}
type runsObjectKeyInput struct {
	RunPathInput
	ObjectKeyInput
}
type runsObjectContentInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type runsObjectWriteInput struct {
	RunPathInput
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

func (in *runsObjectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type runsObjectDeleteInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}

type runsObjectRenameInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type runsObjectMetadataInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataBody
}
type runsObjectMetadataPatchInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataPatchBody
}

func (s *Server) mountRunsObjects(group huma.API) {
	base := "/runs/{run}/objects"
	// The run's incoming events live in its dedicated input namespace, so this
	// read is mounted with the run's objects rather than with the engine routes.
	mount(group, access.RunsInputGet, huma.Operation{
		OperationID: "read-run-input", Summary: "Read a run's incoming events",
		Description: "Return the incoming trigger events admitted to this run, each with the object attachments it references.",
		Method:      http.MethodGet, Path: "/runs/{run}/input", Errors: refusals,
	}, s.readRunInput)
	mount(group, access.RunsObjectsList, huma.Operation{
		OperationID: "list-runs-objects", Summary: "List a run's objects by prefix",
		Method: http.MethodGet, Path: base, Errors: refusals,
	}, s.listRunsObjects)
	mount(group, access.RunsObjectsGet, huma.Operation{
		OperationID: "head-runs-objects", Summary: "Read a run-scope object's metadata",
		Method: http.MethodHead, Path: base + "/{key}", Errors: objectOpErrors(),
	}, s.headRunsObjects)
	mount(group, access.RunsObjectsGet, huma.Operation{
		OperationID: "read-runs-objects", Summary: "Read a run-scope object",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: base + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getRunsObjects)
	mount(group, access.RunsObjectsUpdate, huma.Operation{
		OperationID: "write-runs-objects", Summary: "Create or replace a run-scope object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: base + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putRunsObjects)
	mount(group, access.RunsObjectsDelete, huma.Operation{
		OperationID: "delete-runs-objects", Summary: "Delete a run-scope object",
		Method: http.MethodDelete, Path: base + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteRunsObjects)
	mount(group, access.RunsObjectsRename, huma.Operation{
		OperationID: "rename-runs-objects", Summary: "Rename a run-scope object",
		Description: renameDescription, Method: http.MethodPost, Path: base + "/{key}:rename", Errors: objectOpErrors(),
	}, s.renameRunsObjects)
	mount(group, access.RunsObjectsMetadataGet, huma.Operation{
		OperationID: "read-runs-objects-metadata", Summary: "Read a run-scope object's labels",
		Description: metadataDescription, Method: http.MethodGet, Path: base + "/{key}/metadata", Errors: objectOpErrors(),
	}, s.readRunsObjectMetadata)
	mount(group, access.RunsObjectsMetadataUpdate, huma.Operation{
		OperationID: "replace-runs-objects-metadata", Summary: "Replace a run-scope object's labels",
		Description: metadataDescription, Method: http.MethodPut, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.replaceRunsObjectMetadata)
	mount(group, access.RunsObjectsMetadataUpdate, huma.Operation{
		OperationID: "update-runs-objects-metadata", Summary: "Update a run-scope object's labels",
		Description: metadataDescription, Method: http.MethodPatch, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.updateRunsObjectMetadata)
}

func (s *Server) listRunsObjects(ctx context.Context, in *runsObjectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, in.ObjectListParameters)
}
func (s *Server) headRunsObjects(ctx context.Context, in *runsObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, key)
}
func (s *Server) getRunsObjects(ctx context.Context, in *runsObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putRunsObjects(ctx context.Context, in *runsObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteRunsObjects(ctx context.Context, in *runsObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, key, in.IfMatch, in.Force)
}
func (s *Server) renameRunsObjects(ctx context.Context, in *runsObjectRenameInput) (*objectOutput, error) {
	return s.objectRename(ctx, access.RunsObjectsDelete, ObjectTarget{Scope: objects.Run, RunID: in.Run}, in.Key, in.Body.Key, in.IfMatch)
}
func (s *Server) readRunsObjectMetadata(ctx context.Context, in *runsObjectKeyInput) (*objectOutput, error) {
	return s.objectMetadataRead(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, in.Key)
}
func (s *Server) replaceRunsObjectMetadata(ctx context.Context, in *runsObjectMetadataInput) (*objectOutput, error) {
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, in.Key, in.IfMatch, in.Body.Metadata, nil)
}
func (s *Server) updateRunsObjectMetadata(ctx context.Context, in *runsObjectMetadataPatchInput) (*objectOutput, error) {
	changes, err := metaChanges(in.Body)
	if err != nil {
		return nil, err
	}
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Run, RunID: in.Run}, in.Key, in.IfMatch, nil, changes)
}

// --- workflow-scope objects: /api/v1/workflows/{workflow}/objects/... ---

// The stored objects of a workflow, shared by its runs. Keys under assets/ are
// reserved: a job reads the assets of its run's version there.
type workflowsObjectListInput struct {
	WorkflowPathInput
	ObjectListParameters
}
type workflowsObjectKeyInput struct {
	WorkflowPathInput
	ObjectKeyInput
}
type workflowsObjectContentInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type workflowsObjectWriteInput struct {
	WorkflowPathInput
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

func (in *workflowsObjectWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type workflowsObjectDeleteInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}

type workflowsObjectRenameInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type workflowsObjectMetadataInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataBody
}
type workflowsObjectMetadataPatchInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    ObjectMetadataPatchBody
}

func (s *Server) mountWorkflowsObjects(group huma.API) {
	base := "/workflows/{workflow}/objects"
	mount(group, access.WorkflowsObjectsList, huma.Operation{
		OperationID: "list-workflows-objects", Summary: "List a workflow's stored objects by prefix",
		Method: http.MethodGet, Path: base, Errors: refusals,
	}, s.listWorkflowsObjects)
	mount(group, access.WorkflowsObjectsGet, huma.Operation{
		OperationID: "head-workflows-objects", Summary: "Read a workflow-scope object's metadata",
		Method: http.MethodHead, Path: base + "/{key}", Errors: objectOpErrors(),
	}, s.headWorkflowsObjects)
	mount(group, access.WorkflowsObjectsGet, huma.Operation{
		OperationID: "read-workflows-objects", Summary: "Read a workflow-scope object",
		Description: "Content plus ETag/size/kind as headers.",
		Method:      http.MethodGet, Path: base + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, s.getWorkflowsObjects)
	mount(group, access.WorkflowsObjectsUpdate, huma.Operation{
		OperationID: "write-workflows-objects", Summary: "Create or replace a workflow-scope object",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: base + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, s.putWorkflowsObjects)
	mount(group, access.WorkflowsObjectsDelete, huma.Operation{
		OperationID: "delete-workflows-objects", Summary: "Delete a workflow-scope object",
		Method: http.MethodDelete, Path: base + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, s.deleteWorkflowsObjects)
	mount(group, access.WorkflowsObjectsRename, huma.Operation{
		OperationID: "rename-workflows-objects", Summary: "Rename a workflow-scope object",
		Description: renameDescription, Method: http.MethodPost, Path: base + "/{key}:rename", Errors: objectOpErrors(),
	}, s.renameWorkflowsObjects)
	mount(group, access.WorkflowsObjectsMetadataGet, huma.Operation{
		OperationID: "read-workflows-objects-metadata", Summary: "Read a workflow-scope object's labels",
		Description: metadataDescription, Method: http.MethodGet, Path: base + "/{key}/metadata", Errors: objectOpErrors(),
	}, s.readWorkflowsObjectMetadata)
	mount(group, access.WorkflowsObjectsMetadataUpdate, huma.Operation{
		OperationID: "replace-workflows-objects-metadata", Summary: "Replace a workflow-scope object's labels",
		Description: metadataDescription, Method: http.MethodPut, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.replaceWorkflowsObjectMetadata)
	mount(group, access.WorkflowsObjectsMetadataUpdate, huma.Operation{
		OperationID: "update-workflows-objects-metadata", Summary: "Update a workflow-scope object's labels",
		Description: metadataDescription, Method: http.MethodPatch, Path: base + "/{key}/metadata", Errors: objectOpErrors(), MaxBodyBytes: metadataBodyBytes,
	}, s.updateWorkflowsObjectMetadata)
}

func (s *Server) listWorkflowsObjects(ctx context.Context, in *workflowsObjectListInput) (*objectListOutput, error) {
	return s.objectList(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, in.ObjectListParameters)
}
func (s *Server) headWorkflowsObjects(ctx context.Context, in *workflowsObjectKeyInput) (*objectMetaOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectHead(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, key)
}
func (s *Server) getWorkflowsObjects(ctx context.Context, in *workflowsObjectContentInput) (*huma.StreamResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectContent(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, key, in.IfMatch, in.Offset, in.Length)
}
func (s *Server) putWorkflowsObjects(ctx context.Context, in *workflowsObjectWriteInput) (*objectOutput, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectPut(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
}
func (s *Server) deleteWorkflowsObjects(ctx context.Context, in *workflowsObjectDeleteInput) (*emptyResponse, error) {
	key, err := decodeObjectKey(in.Key)
	if err != nil {
		return nil, err
	}
	return s.objectDelete(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, key, in.IfMatch, in.Force)
}
func (s *Server) renameWorkflowsObjects(ctx context.Context, in *workflowsObjectRenameInput) (*objectOutput, error) {
	return s.objectRename(ctx, access.WorkflowsObjectsDelete, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, in.Key, in.Body.Key, in.IfMatch)
}
func (s *Server) readWorkflowsObjectMetadata(ctx context.Context, in *workflowsObjectKeyInput) (*objectOutput, error) {
	return s.objectMetadataRead(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, in.Key)
}
func (s *Server) replaceWorkflowsObjectMetadata(ctx context.Context, in *workflowsObjectMetadataInput) (*objectOutput, error) {
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, in.Key, in.IfMatch, in.Body.Metadata, nil)
}
func (s *Server) updateWorkflowsObjectMetadata(ctx context.Context, in *workflowsObjectMetadataPatchInput) (*objectOutput, error) {
	changes, err := metaChanges(in.Body)
	if err != nil {
		return nil, err
	}
	return s.objectMetadataWrite(ctx, ObjectTarget{Scope: objects.Workflow, WorkflowID: in.Workflow}, in.Key, in.IfMatch, nil, changes)
}
