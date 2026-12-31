package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// Archive import limits. An import holds the archive, then the files it
// contains, in memory; these bound that memory and the decompression work.
const (
	MaxImportArchiveBytes = 1 << 30
	MaxImportContentBytes = 1 << 30
	MaxImportEntries      = 4096
	// maxImportDraftBytes matches the request limit for saving a draft, so
	// that an imported draft can still be read, edited and saved whole.
	maxImportDraftBytes = 16 << 20
)

// DraftImport reports what an archive import changed in a draft.
type DraftImport struct {
	ID         string             `json:"id"`
	Revision   int64              `json:"revision"`
	ETag       string             `json:"etag" doc:"ETag of the draft after the import, for its next edit or its publication."`
	AssetsETag string             `json:"assetsETag" doc:"Asset snapshot of the draft after the import."`
	Changes    []DefinitionChange `json:"changes" doc:"Every object the archive declares and every one removed, definitions first."`
}

// importDraftInput declares its path field directly: huma does not bind path
// parameters through a promoted field on a type that also implements Resolve.
type importDraftInput struct {
	Ignore     []string `query:"ignore,explode" maxItems:"1000" doc:"Leave these object paths unchanged."`
	AssetsETag string   `query:"assetsETag" doc:"Import only if the assets still match the value returned by the draft GET."`
	ID         string   `path:"id"`
	ETag       string   `query:"etag" required:"true" doc:"ETag of the draft version the import applies to."`
	Patch      bool     `query:"patch" doc:"Change only the fields the documents declare, as a JSON merge patch, instead of giving each declared object exactly its declared state."`
	Prune      bool     `query:"prune" doc:"Remove undeclared objects of the types in the archive, or under prefix when given. Incompatible with patch."`
	Prefix     string   `query:"prefix" doc:"Limits prune to the objects whose path starts with it, such as workflows/team/ or resources/."`
	body       io.ReadCloser
	size       int64
}

func (in *importDraftInput) Resolve(ctx huma.Context) []error {
	request, _ := humachi.Unwrap(ctx)
	in.body, in.size = request.Body, request.ContentLength
	return nil
}

type draftImportOutput struct{ Body DraftImport }

func (s *Server) mountDefinitionsImport(group huma.API) {
	archiveBody := &huma.MediaType{Schema: &huma.Schema{Type: "string", Format: "binary"}}
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "import-definitions-archive",
		Summary:     "Import the archive of a project folder into a draft",
		Description: "Apply the definition documents of a project folder sent as a ZIP or gzip-compressed tar archive to the draft version named by etag, and the files of its top-level assets directory to the draft's assets. Configuration documents are ignored. " +
			"Definitions and draft assets absent from the archive are kept unless prune is true. " +
			"The draft and its assets change in one transaction after both versions have been checked. Publication is separate.",
		Method:       http.MethodPost,
		Path:         "/definitions/drafts/{id}:import",
		MaxBodyBytes: -1,
		RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{
			"application/zip": archiveBody, "application/gzip": archiveBody, "application/octet-stream": archiveBody,
		}},
		Errors: append([]int{http.StatusRequestEntityTooLarge}, refusals...),
	}, s.importDraft)
}

func (s *Server) importDraft(ctx context.Context, in *importDraftInput) (*draftImportOutput, error) {
	draft, err := s.opts.DefinitionsDrafts.GetDraft(ctx, in.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read definitions draft", err)
	}
	if draft.ETag != in.ETag {
		changed := &definitions.DraftChangedError{Revision: draft.Revision, Author: draft.Author, SavedAt: draft.SavedAt}
		return nil, translateError(ctx, s.opts.Log, "import definitions archive", changed)
	}
	if in.AssetsETag != "" && draft.AssetsETag != in.AssetsETag {
		return nil, Refuse(Conflict, "draft assets changed")
	}
	how := DocumentsChange{Patch: in.Patch, Selection: documents.Selection{Prune: in.Prune, Prefix: in.Prefix, Ignore: in.Ignore}}
	if err := how.Check(); err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if in.Patch && in.Prune {
		return nil, Refuse(InvalidArgument, "patch cannot be combined with prune")
	}
	contents, assets, err := s.readImport(ctx, in.body, in.size)
	if err != nil {
		return nil, err
	}
	found, err := documents.Read(contents)
	if err != nil {
		return nil, documentsFailure(err)
	}
	declared, err := folder.Read(found, documents.MapReader(contents), in.Patch)
	if err != nil {
		return nil, documentsFailure(err)
	}
	how = how.Over(found, len(assets))
	if err := s.checkImportAssets(ctx, assets); err != nil {
		return nil, err
	}
	merged, changes, err := ChangeDefinitions(draft.Definitions, declared, how)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "apply definitions archive", err)
	}
	if encoded, err := json.Marshal(merged); err != nil {
		return nil, translateError(ctx, s.opts.Log, "encode imported definitions", err)
	} else if len(encoded) > maxImportDraftBytes {
		return nil, archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf("the imported draft would exceed the %d MiB definitions limit", maxImportDraftBytes>>20))
	}
	result := DraftImport{ID: draft.ID, Revision: draft.Revision, ETag: draft.ETag, AssetsETag: draft.AssetsETag, Changes: changes}
	if len(assets) == 0 && (!how.Prune || how.Ignores("resources") || s.opts.Files == nil) && !Changed(changes) {
		return &draftImportOutput{Body: result}, nil
	}
	if s.opts.Files == nil {
		return nil, Refuse(InvalidArgument, "draft storage unavailable")
	}
	caller, _ := CallerOf(ctx)
	session, err := s.opts.Files.Open(ctx, caller, FileSet{Kind: DraftFiles, Draft: draft.ID, Import: &DraftContents{ETag: draft.ETag, Definitions: merged}}, nil)
	if err != nil {
		return nil, s.fileError(ctx, err)
	}
	resources, err := s.planImportAssets(ctx, session, assets, how)
	if err != nil {
		return nil, err
	}
	result.Changes = append(changes, resources...)
	if !Changed(result.Changes) {
		return &draftImportOutput{Body: result}, nil
	}
	var batch []objectstore.FileChange
	for _, change := range resources {
		if change.Change == ObjectUnchanged {
			continue
		}
		key := change.resource()
		file := assets[key]
		batch = append(batch, objectstore.FileChange{Key: key, Remove: change.Change == ObjectRemoved, Mode: uint32(0644 | file.Mode&0111), Data: file.Data})
	}
	saved, err := session.CommitImport(draft.AssetsETag, batch)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "commit definitions import", err)
	}
	result.Revision, result.ETag, result.AssetsETag = saved.Revision, saved.ETag, saved.AssetsETag
	return &draftImportOutput{Body: result}, nil
}

// checkImportAssets refuses assets the object
// store would refuse, before anything is uploaded.
func (s *Server) checkImportAssets(ctx context.Context, assets map[string]archive.File) error {
	if len(assets) == 0 {
		return nil
	}
	if s.opts.Files == nil {
		message := "this project has no object storage for the archive's assets"
		return Refuse(InvalidArgument, message, WithFieldViolations(FieldViolation{Field: documents.AssetsDirectory, Description: message}))
	}
	limit := s.artifactLimit()
	var violations []FieldViolation
	for _, key := range slices.Sorted(maps.Keys(assets)) {
		if _, err := objects.Key(key); err != nil {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: %v", documents.AssetsDirectory, key, err)})
		} else if !validAssetPath(key) {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: a resource needs a relative file path", documents.AssetsDirectory, key)})
		} else if int64(len(assets[key].Data)) > limit {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: the file exceeds the %d-byte object size limit", documents.AssetsDirectory, key, limit)})
		}
	}
	if len(violations) > 0 {
		return Refuse(InvalidArgument, "the archive holds assets ordos cannot store", WithFieldViolations(violations...))
	}
	return nil
}

func (s *Server) planImportAssets(ctx context.Context, session FileSession, assets map[string]archive.File, how DocumentsChange) ([]DefinitionChange, error) {
	if len(assets) == 0 && (!how.Prune || how.Ignores("resources")) {
		return nil, nil
	}
	stored := map[string]objects.Object{}
	for cursor := ""; ; {
		page, err := session.Files.List(ctx, session.Namespace, objects.ListOptions{Cursor: cursor, Limit: 1000})
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		for _, object := range page.Items {
			stored[object.Key] = object
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	current, declared := map[string]Resource{}, map[string]Resource{}
	for key, object := range stored {
		current[key] = ResourceOf(object)
	}
	for key, file := range assets {
		etag, err := objects.ContentETag(bytes.NewReader(file.Data))
		if err != nil {
			return nil, err
		}
		declared[key] = Resource{ETag: etag, Executable: file.Mode&0o111 != 0}
	}
	changes := ChangeResources(current, declared, how)
	var concerned []string
	for _, change := range changes {
		if change.Change != ObjectUnchanged {
			concerned = append(concerned, change.resource())
		}
	}
	if err := s.allowDraftFiles(ctx, session, concerned...); err != nil {
		return nil, err
	}
	return changes, nil
}

// readImport reads the project folder an archive holds: the definitions its
// documents declare and the files of its assets directory.
func (s *Server) readImport(ctx context.Context, body io.Reader, size int64) (map[string][]byte, map[string]archive.File, error) {
	tooLarge := archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf("the archive exceeds the %d MiB limit", MaxImportArchiveBytes>>20))
	if size > MaxImportArchiveBytes {
		return nil, nil, tooLarge
	}
	content, err := io.ReadAll(io.LimitReader(body, MaxImportArchiveBytes+1))
	if err != nil {
		return nil, nil, archiveRefusal(http.StatusBadRequest, "read the archive: "+err.Error())
	}
	if len(content) > MaxImportArchiveBytes {
		return nil, nil, tooLarge
	}
	files, err := archive.ReadFiles(ctx, content, archive.Limits{Bytes: MaxImportContentBytes, Entries: MaxImportEntries})
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return nil, nil, translateError(ctx, s.opts.Log, "read definitions archive", err)
	case errors.Is(err, archive.ErrLimit):
		return nil, nil, archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf(
			"the archive exceeds %d entries or %d MiB of uncompressed content", MaxImportEntries, MaxImportContentBytes>>20))
	case err != nil:
		return nil, nil, archiveRefusal(http.StatusBadRequest, err.Error())
	}
	files = documents.Unwrap(files)
	contents := make(map[string][]byte, len(files))
	for name, file := range files {
		contents[name] = file.Data
	}
	return contents, documents.Assets(files), nil
}

// archiveRefusal refuses the archive as a whole, naming it as the invalid
// field so that clients showing field violations show the reason.
func archiveRefusal(status int, message string) *Failure {
	failure := failureOf(status, message)
	WithFieldViolations(FieldViolation{Field: "archive", Code: InvalidArgument, Description: message})(failure)
	return failure
}
