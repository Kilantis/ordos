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
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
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

// DraftImport reports what an archive import uploaded and how it changed a draft.
type DraftImport struct {
	ID          string        `json:"id"`
	Revision    int64         `json:"revision"`
	ETag        string        `json:"etag" doc:"ETag of the draft after the import, for its next edit or its publication."`
	Workflows   ImportChanges `json:"workflows"`
	Triggers    ImportChanges `json:"triggers"`
	Variables   ImportChanges `json:"variables" doc:"Variable names by what the import did to them."`
	Experiments ImportChanges `json:"experiments" doc:"Experiment names by what the import did to them."`
	Prompts     ImportChanges `json:"prompts" doc:"Names of the project prompts by what the import did to them."`
	Context     bool          `json:"context" doc:"Whether the import changed the project context."`
	Elements    ImportChanges `json:"elements" doc:"Element types by what the import did to their declarations."`
	Assets      []string      `json:"assets" doc:"Draft asset keys created or replaced, in upload order."`
	// RemovedAssets is filled only when replace was requested.
	RemovedAssets []string `json:"removedAssets" doc:"Draft asset keys absent from the archive, removed because replace was requested."`
}

// ImportChanges lists definition IDs by what an import did to them.
type ImportChanges struct {
	Created   []string `json:"created"`
	Updated   []string `json:"updated"`
	Unchanged []string `json:"unchanged"`
	Removed   []string `json:"removed" doc:"Definitions absent from the archive, removed because replace was requested."`
}

func (c ImportChanges) changed() bool {
	return len(c.Created)+len(c.Updated)+len(c.Removed) > 0
}

// importDraftInput declares its path field directly: huma does not bind path
// parameters through a promoted field on a type that also implements Resolve.
type importDraftInput struct {
	ID      string `path:"id"`
	ETag    string `query:"etag" required:"true" doc:"ETag of the draft version the import applies to."`
	Replace bool   `query:"replace" doc:"Make the draft's workflows, triggers and assets exactly those of the archive, removing the others."`
	body    io.ReadCloser
	size    int64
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
		Summary:     "Import a definitions folder archive into a draft",
		Description: "Assemble the workflows and triggers of a definitions folder sent as a ZIP or gzip-compressed tar archive, upload the files of its top-level assets directory into the draft's assets, then save the definitions in the draft version named by etag. " +
			"Definitions and draft assets absent from the archive are kept unless replace is true. " +
			"Archive structure, asset permissions and size limits are checked before uploading. A failed upload stops the import before the draft is saved and the error lists the assets already uploaded or removed. " +
			"If saving the draft fails, the error also lists the assets already uploaded or removed. The draft is saved only when the import changes it; publication remains a separate operation.",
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
	incoming, assets, err := s.readImport(ctx, in.body, in.size)
	if err != nil {
		return nil, err
	}
	if err := s.checkImportAssets(ctx, assets); err != nil {
		return nil, err
	}
	workflows, workflowChanges := ApplyImport(draft.Definitions.Workflows, incoming.Workflows, in.Replace)
	triggers, triggerChanges := ApplyImport(draft.Definitions.Triggers, incoming.Triggers, in.Replace)
	variables, variableChanges := ApplyImport(draft.Definitions.Variables, incoming.Variables, in.Replace)
	experiments, experimentChanges := ApplyImport(draft.Definitions.Experiments, incoming.Experiments, in.Replace)
	prompts, promptChanges := ApplyImport(draft.Definitions.Prompts, incoming.Prompts, in.Replace)
	projectContext, contextChanged := ApplyContext(draft.Definitions.Context, incoming.Context, in.Replace)
	declared, elementChanges := ApplyImport(draft.Definitions.Elements, incoming.Elements, in.Replace)
	merged := Definitions{Workflows: workflows, Triggers: triggers, Variables: variables, Experiments: experiments, Prompts: prompts, Context: projectContext, Elements: declared}
	if encoded, err := json.Marshal(merged); err != nil {
		return nil, translateError(ctx, s.opts.Log, "encode imported definitions", err)
	} else if len(encoded) > maxImportDraftBytes {
		return nil, archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf("the imported draft would exceed the %d MiB definitions limit", maxImportDraftBytes>>20))
	}
	uploaded, removed, err := s.uploadImportAssets(ctx, draft.ID, DraftContents{ETag: draft.ETag, Definitions: merged}, assets, in.Replace)
	if err != nil {
		return nil, err
	}
	result := DraftImport{ID: draft.ID, Revision: draft.Revision, ETag: draft.ETag, Workflows: workflowChanges, Triggers: triggerChanges, Variables: variableChanges, Experiments: experimentChanges, Prompts: promptChanges, Context: contextChanged, Elements: elementChanges, Assets: uploaded, RemovedAssets: removed}
	if !workflowChanges.changed() && !triggerChanges.changed() && !variableChanges.changed() && !experimentChanges.changed() && !promptChanges.changed() && !contextChanged && !elementChanges.changed() {
		return &draftImportOutput{Body: result}, nil
	}
	caller, _ := CallerOf(ctx)
	saved, err := s.opts.DefinitionsDrafts.SaveDraft(ctx, draft.ID, merged, draft.ETag, caller.ID)
	if err != nil {
		err = translateError(ctx, s.opts.Log, "save imported definitions", err)
		if len(uploaded)+len(removed) > 0 {
			err = importFailure(err, uploaded, removed, "the draft definitions were not saved")
		}
		return nil, err
	}
	result.Revision, result.ETag = saved.Revision, saved.ETag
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
		return Refuse(InvalidArgument, message, WithFieldViolations(FieldViolation{Field: folder.AssetsDirectory, Description: message}))
	}
	limit := s.artifactLimit()
	var violations []FieldViolation
	for _, key := range slices.Sorted(maps.Keys(assets)) {
		if _, err := objects.Key(key); err != nil {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: %v", folder.AssetsDirectory, key, err)})
		} else if !validAssetPath(key) {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: a resource needs a relative file path", folder.AssetsDirectory, key)})
		} else if int64(len(assets[key].Data)) > limit {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s/%s: the file exceeds the %d-byte object size limit", folder.AssetsDirectory, key, limit)})
		}
	}
	if len(violations) > 0 {
		return Refuse(InvalidArgument, "the archive holds assets ordos cannot store", WithFieldViolations(violations...))
	}
	return nil
}

// uploadImportAssets creates or replaces each asset of the draft in key
// order, then with replace removes the draft's other assets. A failure stops
// and lists the uploads and removals already made.
func (s *Server) uploadImportAssets(ctx context.Context, draft string, candidate DraftContents, assets map[string]archive.File, replace bool) ([]string, []string, error) {
	uploaded, removed := []string{}, []string{}
	if len(assets) == 0 && (!replace || s.opts.Files == nil) {
		return uploaded, removed, nil
	}
	caller, _ := CallerOf(ctx)
	session, err := s.opts.Files.Open(ctx, caller, FileSet{Kind: DraftFiles, Draft: draft, Import: &candidate}, nil)
	if err != nil {
		return nil, nil, importFailure(s.fileError(ctx, err), uploaded, removed, "the draft definitions were not changed")
	}
	var absent []objects.Object
	if replace {
		cursor := ""
		for {
			page, err := session.Files.List(ctx, session.Namespace, objects.ListOptions{Cursor: cursor, Limit: 1000})
			if err != nil {
				return nil, nil, importFailure(s.fileError(ctx, err), uploaded, removed, "the draft definitions were not changed")
			}
			for _, object := range page.Items {
				if _, kept := assets[object.Key]; !kept {
					absent = append(absent, object)
				}
			}
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
	}
	keys := slices.Sorted(maps.Keys(assets))
	changed := keys
	for _, file := range absent {
		changed = append(changed, file.Key)
	}
	if err := s.allowDraftFiles(ctx, session, changed...); err != nil {
		return nil, nil, err
	}
	for _, key := range keys {
		file := assets[key]
		if _, err := session.Files.Put(ctx, session.at(key), objects.Object{Kind: "file", Mode: uint32(0o644 | file.Mode&0o111)}, bytes.NewReader(file.Data), int64(len(file.Data)), objectstore.PutOptions{}); err != nil {
			return nil, nil, importFailure(s.fileError(ctx, err), uploaded, removed, "uploading "+key+" failed; the draft definitions were not changed")
		}
		uploaded = append(uploaded, key)
	}
	for _, file := range absent {
		key := file.Key
		if err := session.Files.Delete(ctx, session.at(key), objects.Condition{ETag: file.ETag}); err != nil && !errors.Is(err, objects.ErrNotFound) {
			return nil, nil, importFailure(s.fileError(ctx, err), uploaded, removed, "removing "+key+" failed; the draft definitions were not changed")
		}
		removed = append(removed, key)
	}
	return uploaded, removed, nil
}

// importFailure states which assets an import uploaded or removed before it stopped, so
// that the caller knows the state it leaves.
func importFailure(err error, uploaded, removed []string, outcome string) error {
	var failure *Failure
	if !errors.As(err, &failure) {
		return err
	}
	state := "no asset was uploaded"
	if len(uploaded) > 0 {
		state = "uploaded assets: " + strings.Join(uploaded, ", ")
	}
	if len(removed) > 0 {
		state += "; removed assets: " + strings.Join(removed, ", ")
	}
	detail := state + "; " + outcome
	described := *failure
	described.Message = failure.Message + "; " + detail
	described.Details = append(slices.Clone(failure.Details), Detail{Type: OfFieldViolations, Violations: []FieldViolation{{Field: "assets", Description: detail}}})
	return &described
}

// readImport reads the archive and assembles the definitions folder it holds:
// its definitions and the files of its assets directory.
func (s *Server) readImport(ctx context.Context, body io.Reader, size int64) (Definitions, map[string]archive.File, error) {
	tooLarge := archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf("the archive exceeds the %d MiB limit", MaxImportArchiveBytes>>20))
	if size > MaxImportArchiveBytes {
		return Definitions{}, nil, tooLarge
	}
	content, err := io.ReadAll(io.LimitReader(body, MaxImportArchiveBytes+1))
	if err != nil {
		return Definitions{}, nil, archiveRefusal(http.StatusBadRequest, "read the archive: "+err.Error())
	}
	if len(content) > MaxImportArchiveBytes {
		return Definitions{}, nil, tooLarge
	}
	files, err := archive.ReadFiles(ctx, content, archive.Limits{Bytes: MaxImportContentBytes, Entries: MaxImportEntries})
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return Definitions{}, nil, translateError(ctx, s.opts.Log, "read definitions archive", err)
	case errors.Is(err, archive.ErrLimit):
		return Definitions{}, nil, archiveRefusal(http.StatusRequestEntityTooLarge, fmt.Sprintf(
			"the archive exceeds %d entries or %d MiB of uncompressed content", MaxImportEntries, MaxImportContentBytes>>20))
	case err != nil:
		return Definitions{}, nil, archiveRefusal(http.StatusBadRequest, err.Error())
	}
	files = folder.Unwrap(files)
	contents := make(map[string][]byte, len(files))
	for name, file := range files {
		contents[name] = file.Data
	}
	defs, err := DecodeFolder(contents, folder.MapReader(contents))
	var refused *Failure
	if errors.As(err, &refused) {
		return Definitions{}, nil, err
	}
	if err != nil {
		return Definitions{}, nil, translateError(ctx, s.opts.Log, "assemble definitions archive", err)
	}
	return defs, folder.Assets(files), nil
}

// DecodeFolder assembles the definitions of a definitions folder's fragments and
// decodes them as the API does; read returns the files its prompts name.
// Invalid definitions return a Failure listing each problem with the files
// it comes from. Context is nil when the folder declares none.
func DecodeFolder(files map[string][]byte, read folder.Reader) (Definitions, error) {
	assembled, err := folder.Assemble(files, read)
	var variables folder.VariableSet
	var project folder.Project
	if err == nil {
		variables, err = folder.Variables(files)
	}
	if err == nil {
		project, err = folder.ReadProject(files, read)
	}
	var invalid *folder.Error
	if errors.As(err, &invalid) {
		violations := make([]FieldViolation, 0, len(invalid.Problems))
		for _, problem := range invalid.Problems {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: problem})
		}
		return Definitions{}, Refuse(InvalidArgument, "the folder holds invalid definitions", WithFieldViolations(violations...))
	}
	if err != nil {
		return Definitions{}, err
	}
	defs := Definitions{Workflows: map[string]WorkflowSpec{}, Triggers: map[string]definitions.EndpointDeclaration{}, Variables: variables.Variables, Experiments: variables.Experiments, Prompts: project.Prompts, Elements: project.Elements}
	var violations []FieldViolation
	if project.Context != nil {
		defs.Context = definitions.Prompt{}
		if err := json.Unmarshal(project.Context, &defs.Context); err != nil {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: "context: " + err.Error()})
		}
	}
	for _, definition := range assembled {
		body, err := definition.Body(definition.Type)
		if err == nil {
			if definition.Type == "workflow" {
				var spec WorkflowSpec
				if err = decodeStrict(body, &spec); err == nil {
					defs.Workflows[definition.ID] = spec
				}
			} else {
				var trigger definitions.EndpointDeclaration
				if err = decodeStrict(body, &trigger); err == nil {
					defs.Triggers[definition.ID] = trigger
				}
			}
		}
		if err != nil {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf(
				"%s %q (%s): %v", definition.Type, definition.ID, strings.Join(definition.Files, ", "), err)})
		}
	}
	if len(violations) > 0 {
		return Definitions{}, Refuse(InvalidArgument, "the folder holds invalid definitions", WithFieldViolations(violations...))
	}
	return defs, nil
}

// archiveRefusal refuses the archive as a whole, naming it as the invalid
// field so that clients showing field violations show the reason.
func archiveRefusal(status int, message string) *Failure {
	failure := failureOf(status, message)
	WithFieldViolations(FieldViolation{Field: "archive", Code: InvalidArgument, Description: message})(failure)
	return failure
}

// decodeStrict decodes like a draft save: misspelled fields are refused.
func decodeStrict(body []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

// ApplyImport merges incoming definitions into a collection by ID, or
// replaces the collection, and reports the change made to each ID.
func ApplyImport[T any](current, incoming map[string]T, replace bool) (map[string]T, ImportChanges) {
	result := map[string]T{}
	if !replace {
		maps.Copy(result, current)
	}
	changes := ImportChanges{Created: []string{}, Updated: []string{}, Unchanged: []string{}, Removed: []string{}}
	for _, id := range slices.Sorted(maps.Keys(incoming)) {
		previous, existed := current[id]
		switch {
		case !existed:
			changes.Created = append(changes.Created, id)
		case sameEncoding(previous, incoming[id]):
			changes.Unchanged = append(changes.Unchanged, id)
		default:
			changes.Updated = append(changes.Updated, id)
		}
		result[id] = incoming[id]
	}
	if replace {
		for _, id := range slices.Sorted(maps.Keys(current)) {
			if _, kept := incoming[id]; !kept {
				changes.Removed = append(changes.Removed, id)
			}
		}
	}
	return result, changes
}

// ApplyContext replaces the context when the archive declares one.
// With replace, an archive without context clears the current context.
func ApplyContext(current, incoming definitions.Prompt, replace bool) (definitions.Prompt, bool) {
	result := current
	if incoming != nil || replace {
		result = incoming
	}
	return result, !sameEncoding(current, result)
}

func sameEncoding(a, b any) bool {
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}
