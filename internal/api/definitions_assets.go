package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

type restoreDraftInput struct {
	ID   string `path:"id"`
	Body struct {
		Version int64  `json:"version" minimum:"1" doc:"Published version whose definitions and assets the draft takes."`
		ETag    string `json:"etag" doc:"ETag of the draft revision the restoration replaces."`
	}
}

type draftAssetsListInput struct {
	ID string `path:"id"`
	ObjectListParameters
}
type draftAssetsKeyInput struct {
	ID string `path:"id"`
	ObjectKeyInput
}
type draftAssetsContentInput struct {
	ID      string `path:"id"`
	Key     string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}

// draftAssetsWriteInput declares its fields directly: huma does not bind
// fields promoted through a type that implements Resolve.
type draftAssetsWriteInput struct {
	ID           string `path:"id"`
	Key          string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Force        bool   `query:"force"`
	AllowMissing bool   `query:"allowMissing"`
	Kind         string `query:"kind" default:"file" enum:"file,symlink"`
	Mode         uint32 `query:"mode" default:"420" maximum:"511"`
	body         io.ReadCloser
	size         int64
}

func (in *draftAssetsWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

type draftAssetsDeleteInput struct {
	ID      string `path:"id"`
	Key     string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
	IfMatch string `header:"If-Match"`
	Force   bool   `query:"force"`
}
type draftAssetsRenameInput struct {
	ID      string `path:"id"`
	Key     string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
	IfMatch string `header:"If-Match"`
	Body    ObjectRenameBody
}
type versionAssetsListInput struct {
	Version int64 `path:"version" minimum:"1"`
	ObjectListParameters
}
type versionAssetsKeyInput struct {
	Version int64 `path:"version" minimum:"1"`
	ObjectKeyInput
}
type versionAssetsContentInput struct {
	Version int64  `path:"version" minimum:"1"`
	Key     string `path:"key" doc:"The object key, base64url-encoded (RFC 4648 §5, unpadded)."`
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}

var zipResponses = map[string]*huma.Response{"200": {
	Description: "A definitions folder as a ZIP archive.",
	Content:     map[string]*huma.MediaType{"application/zip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
}}

// mountDefinitionsAssets mounts the routes of the files that travel with the
// definitions: those of the draft, editable, and those of each published
// version, read-only; the restoration of a version into the draft; and the
// export of either as a definitions folder.
func (s *Server) mountDefinitionsAssets(group huma.API) {
	mount(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "restore-definitions-version", Summary: "Restore a published version into the draft",
		Description: "Replace the definitions and assets of the draft revision named by etag with those of a published version, as a new revision written by the caller. Nothing is published.",
		Method:      http.MethodPost, Path: "/definitions/drafts/{id}:restore", Errors: refusals,
	}, s.restoreDraft)
	mount(group, access.DefinitionsDraftsGet, huma.Operation{
		OperationID: "export-definitions-draft", Summary: "Export the draft as a definitions folder",
		Description: exportDescription, Method: http.MethodGet, Path: "/definitions/drafts/{id}:export", Errors: refusals, Responses: zipResponses,
	}, func(ctx context.Context, in *draftExportInput) (*huma.StreamResponse, error) {
		draft, err := s.opts.DefinitionsDrafts.GetDraft(ctx, in.ID)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read definitions draft", err)
		}
		return s.exportFolder(ctx, draft.Definitions, ObjectTarget{Scope: objects.Assets, Draft: draft.ID}, "project-draft", exportPart{in.AssetsOnly, in.Prefix})
	})
	mount(group, access.DefinitionsVersionsGet, huma.Operation{
		OperationID: "export-definitions-version", Summary: "Export a published version as a definitions folder",
		Description: exportDescription, Method: http.MethodGet, Path: "/definitions/versions/{version}:export", Errors: refusals, Responses: zipResponses,
	}, func(ctx context.Context, in *versionExportInput) (*huma.StreamResponse, error) {
		version, err := s.opts.DefinitionsDrafts.GetVersion(ctx, in.Version)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read definitions version", err)
		}
		return s.exportFolder(ctx, version.Definitions, ObjectTarget{Scope: objects.Assets, Version: version.Version}, "project-v"+strconv.FormatInt(version.Version, 10), exportPart{in.AssetsOnly, in.Prefix})
	})
	if s.opts.Objects == nil {
		return
	}
	draftBase := "/definitions/drafts/{id}/assets/objects"
	mount(group, access.DefinitionsDraftsGet, huma.Operation{
		OperationID: "list-draft-assets", Summary: "List the draft's assets by prefix",
		Description: "The files published with the draft's definitions. A new draft starts with those of the latest version.",
		Method:      http.MethodGet, Path: draftBase, Errors: refusals,
	}, func(ctx context.Context, in *draftAssetsListInput) (*objectListOutput, error) {
		return s.objectList(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, in.ObjectListParameters)
	})
	mount(group, access.DefinitionsDraftsGet, huma.Operation{
		OperationID: "head-draft-assets", Summary: "Read a draft asset's metadata",
		Method: http.MethodHead, Path: draftBase + "/{key}", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *draftAssetsKeyInput) (*objectMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectHead(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, key)
	})
	mount(group, access.DefinitionsDraftsGet, huma.Operation{
		OperationID: "read-draft-assets", Summary: "Read a draft asset",
		Method: http.MethodGet, Path: draftBase + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *draftAssetsContentInput) (*huma.StreamResponse, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectContent(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, key, in.IfMatch, in.Offset, in.Length)
	})
	mount(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "write-draft-assets", Summary: "Create or replace a draft asset",
		Description: "Fails with 404 unless the object already exists, or allowMissing=true is given to create it. Published versions keep their own files.",
		Method:      http.MethodPut, Path: draftBase + "/{key}", Errors: objectOpErrors(), RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
	}, func(ctx context.Context, in *draftAssetsWriteInput) (*objectOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectPut(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, key, in.IfMatch, in.IfNoneMatch, in.Force, in.AllowMissing, in.Kind, in.Mode, in.body, in.size)
	})
	mount(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "delete-draft-assets", Summary: "Delete a draft asset",
		Method: http.MethodDelete, Path: draftBase + "/{key}", Errors: objectOpErrors(), DefaultStatus: 204,
	}, func(ctx context.Context, in *draftAssetsDeleteInput) (*emptyResponse, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectDelete(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, key, in.IfMatch, in.Force)
	})
	mount(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "rename-draft-assets", Summary: "Rename a draft asset",
		Description: renameDescription, Method: http.MethodPost, Path: draftBase + "/{key}:rename", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *draftAssetsRenameInput) (*objectOutput, error) {
		return s.renameObject(ctx, ObjectTarget{Scope: objects.Assets, Draft: in.ID}, in.Key, in.Body.Key, in.IfMatch)
	})
	versionBase := "/definitions/versions/{version}/assets/objects"
	mount(group, access.DefinitionsVersionsGet, huma.Operation{
		OperationID: "list-version-assets", Summary: "List a published version's assets by prefix",
		Description: "The files published with the version. Jobs of its runs read them under workflow/assets/. A version published before versions held assets has none.",
		Method:      http.MethodGet, Path: versionBase, Errors: refusals,
	}, func(ctx context.Context, in *versionAssetsListInput) (*objectListOutput, error) {
		return s.objectList(ctx, ObjectTarget{Scope: objects.Assets, Version: in.Version}, in.ObjectListParameters)
	})
	mount(group, access.DefinitionsVersionsGet, huma.Operation{
		OperationID: "head-version-assets", Summary: "Read a version asset's metadata",
		Method: http.MethodHead, Path: versionBase + "/{key}", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *versionAssetsKeyInput) (*objectMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectHead(ctx, ObjectTarget{Scope: objects.Assets, Version: in.Version}, key)
	})
	mount(group, access.DefinitionsVersionsGet, huma.Operation{
		OperationID: "read-version-assets", Summary: "Read a version asset",
		Method: http.MethodGet, Path: versionBase + "/{key}", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *versionAssetsContentInput) (*huma.StreamResponse, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.objectContent(ctx, ObjectTarget{Scope: objects.Assets, Version: in.Version}, key, in.IfMatch, in.Offset, in.Length)
	})
}

const exportDescription = "Export a definitions folder ZIP: workflows/<id>/ contains workflow settings, steps, jobs and prompt texts; triggers/ contains trigger definitions. variables.yaml declares project variables and project.yaml project prompts, context and element declarations; prompts/ holds the prompt texts. Assets are under assets/; symbolic links are omitted. With assetsOnly, export only assets, filtered by prefix when supplied."

// exportPart narrows an export to the assets, under a prefix when given.
type exportPart struct {
	assetsOnly bool
	prefix     string
}

// The query fields are declared on each input: huma does not bind them
// through an embedded struct.
type draftExportInput struct {
	ID         string `path:"id"`
	AssetsOnly bool   `query:"assetsOnly" doc:"Export the assets alone, without the definitions."`
	Prefix     string `query:"prefix" maxLength:"1024" doc:"With assetsOnly, export only the assets whose keys start with this prefix."`
}

type versionExportInput struct {
	Version    int64  `path:"version" minimum:"1"`
	AssetsOnly bool   `query:"assetsOnly" doc:"Export the assets alone, without the definitions."`
	Prefix     string `query:"prefix" maxLength:"1024" doc:"With assetsOnly, export only the assets whose keys start with this prefix."`
}

func (s *Server) restoreDraft(ctx context.Context, in *restoreDraftInput) (*draftOutput, error) {
	caller, _ := CallerOf(ctx)
	draft, err := s.opts.DefinitionsDrafts.RestoreVersion(ctx, in.ID, in.Body.Version, in.Body.ETag, caller.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "restore definitions version", err)
	}
	return &draftOutput{Body: draft}, nil
}

// exportFolder streams definitions and the assets of target as an ordos project
// folder. Problems found before the first byte are answered as errors; a
// failure while streaming aborts the response.
func (s *Server) exportFolder(ctx context.Context, definitions Definitions, target ObjectTarget, name string, part exportPart) (*huma.StreamResponse, error) {
	if part.prefix != "" && !part.assetsOnly {
		return nil, Refuse(InvalidArgument, "prefix applies only with assetsOnly")
	}
	if part.assetsOnly {
		definitions = Definitions{}
		name += "-assets"
	}
	name += ".zip"
	files := map[string][]byte{}
	for _, id := range slices.Sorted(maps.Keys(definitions.Workflows)) {
		body, err := json.Marshal(definitions.Workflows[id])
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "encode workflow "+id, err)
		}
		documents, err := folder.WorkflowDocuments(id, body)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "write workflow "+id, err)
		}
		maps.Copy(files, documents)
	}
	for _, id := range slices.Sorted(maps.Keys(definitions.Triggers)) {
		body, err := json.Marshal(definitions.Triggers[id])
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "encode trigger "+id, err)
		}
		if files[folder.TriggerFile(id)], err = folder.TriggerDocument(id, body); err != nil {
			return nil, translateError(ctx, s.opts.Log, "write trigger "+id, err)
		}
	}
	if len(definitions.Variables) > 0 {
		var err error
		if files[folder.VariablesFile], err = folder.VariablesDocument(definitions.Variables); err != nil {
			return nil, translateError(ctx, s.opts.Log, "write variables", err)
		}
	}
	var context json.RawMessage
	if len(definitions.Context) > 0 {
		var err error
		if context, err = json.Marshal(definitions.Context); err != nil {
			return nil, translateError(ctx, s.opts.Log, "encode the project context", err)
		}
	}
	project, err := folder.ProjectDocuments(definitions.Prompts, context, definitions.Elements)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "write the project prompts", err)
	}
	maps.Copy(files, project)
	var session ObjectSession
	var assets []objects.Object
	if s.opts.Objects != nil {
		var err error
		if session, err = s.objectSession(ctx, target, false); err != nil {
			return nil, s.objectError(ctx, err)
		}
		cursor := ""
		for {
			page, err := session.Objects.List(ctx, session.Namespace, objects.ListOptions{Prefix: part.prefix, Cursor: cursor, Limit: 1000})
			if err != nil {
				return nil, s.objectError(ctx, err)
			}
			for _, object := range page.Items {
				if object.Kind != objects.Symlink {
					assets = append(assets, object)
				}
			}
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		out.SetHeader("Content-Type", "application/zip")
		out.SetHeader("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		out.SetHeader("Cache-Control", "no-store")
		out.SetStatus(http.StatusOK)
		archive := zip.NewWriter(out.BodyWriter())
		abort := func(err error) {
			s.opts.Log.Warn("definitions export interrupted", "error", err)
			panic(http.ErrAbortHandler)
		}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			writer, err := archive.Create(path)
			if err == nil {
				_, err = writer.Write(files[path])
			}
			if err != nil {
				abort(err)
			}
		}
		for _, asset := range assets {
			header := &zip.FileHeader{Name: folder.AssetsDirectory + "/" + asset.Key, Method: zip.Deflate, Modified: asset.UpdatedAt}
			header.SetMode(fs.FileMode(0o644 | asset.Mode&0o111))
			writer, err := archive.CreateHeader(header)
			if err != nil {
				abort(err)
			}
			body, _, err := session.Objects.Open(ctx, objects.Address{Namespace: session.Namespace, Key: asset.Key}, asset.ETag, objects.Range{Length: -1})
			if err != nil {
				abort(err)
			}
			_, err = io.Copy(writer, body)
			body.Close()
			if err != nil {
				abort(err)
			}
		}
		if err := archive.Close(); err != nil {
			abort(err)
		}
	}}, nil
}
