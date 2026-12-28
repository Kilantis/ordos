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
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

type restoreDraftInput struct {
	ID   string `path:"id"`
	Body struct {
		Version int64  `json:"version" minimum:"1" doc:"Published version whose definitions and assets the draft takes."`
		ETag    string `json:"etag" doc:"ETag of the draft revision the restoration replaces."`
	}
}

var zipResponses = map[string]*huma.Response{"200": {
	Description: "A definitions folder as a ZIP archive.",
	Content:     map[string]*huma.MediaType{"application/zip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
}}

// mountDefinitionsAssets mounts the restoration of a version into the draft, and
// the export of either as a definitions folder.
func (s *Server) mountDefinitionsAssets(group huma.API) {
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{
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
		return s.exportFolder(ctx, draft.Definitions, FileSet{Kind: DraftFiles, Draft: draft.ID}, "project-draft", exportPart{in.AssetsOnly, in.Prefix})
	})
	mount(group, access.DefinitionsVersionsGet, huma.Operation{
		OperationID: "export-definitions-version", Summary: "Export a published version as a definitions folder",
		Description: exportDescription, Method: http.MethodGet, Path: "/definitions/versions/{version}:export", Errors: refusals, Responses: zipResponses,
	}, func(ctx context.Context, in *versionExportInput) (*huma.StreamResponse, error) {
		version, err := s.opts.DefinitionsDrafts.GetVersion(ctx, in.Version)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read definitions version", err)
		}
		return s.exportFolder(ctx, version.Definitions, FileSet{Kind: VersionFiles, Version: version.Version}, "project-v"+strconv.FormatInt(version.Version, 10), exportPart{in.AssetsOnly, in.Prefix})
	})
}

const exportDescription = "Export a definitions folder ZIP: workflows/<id>/ contains workflow settings, steps, jobs and prompt texts; triggers/ contains trigger definitions. variables.yaml declares variables and experiments, and project.yaml project prompts, context and element declarations; prompts/ holds the prompt texts. Assets are under assets/; symbolic links are omitted. With assetsOnly, export only assets, filtered by prefix when supplied."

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

// A resource key becomes a member name under assets/ in the exported ZIP.
func validAssetPath(key string) bool {
	return key != "." && fs.ValidPath(key) && !strings.Contains(key, "\\")
}

// exportFolder streams definitions and their files as an ordos project
// folder. Problems found before the first byte are answered as errors; a
// failure while streaming aborts the response.
func (s *Server) exportFolder(ctx context.Context, definitions Definitions, set FileSet, name string, part exportPart) (*huma.StreamResponse, error) {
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
	if len(definitions.Variables)+len(definitions.Experiments) > 0 {
		var err error
		if files[folder.VariablesFile], err = folder.VariablesDocument(folder.VariableSet{Variables: definitions.Variables, Experiments: definitions.Experiments}); err != nil {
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
	var session FileSession
	var assets []objects.Object
	if s.opts.Files != nil {
		caller, _ := CallerOf(ctx)
		if session, err = s.opts.Files.Open(ctx, caller, set, nil); err != nil {
			return nil, s.fileError(ctx, err)
		}
		cursor := ""
		for {
			page, err := session.Files.List(ctx, session.Namespace, objects.ListOptions{Prefix: part.prefix, Cursor: cursor, Limit: 1000})
			if err != nil {
				return nil, s.fileError(ctx, err)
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
			body, _, err := session.Files.Open(ctx, session.at(asset.Key), asset.ETag, objects.Range{Length: -1})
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
