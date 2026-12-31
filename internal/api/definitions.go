package api

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/definitions"
	"github.com/danielgtaylor/huma/v2"
)

// Definitions contains workflows, triggers and variables published together.
type Definitions struct {
	Workflows   map[string]WorkflowSpec                    `json:"workflows"`
	Triggers    map[string]definitions.EndpointDeclaration `json:"triggers"`
	Variables   map[string]definitions.Variable            `json:"variables,omitempty" doc:"Text variables by name, common to every workflow of these definitions. A variable of an experiment has one text per arm instead: {experiment: name, arms: {arm: text}}. A job can read a variable with ordosw variable get if it references it in env, files or a prompt or lists it in access.read.variables. Names have 1 to 200 bytes without surrounding whitespace; values are at most 65536 bytes of UTF-8 text without NUL. Runs keep the values of the version they started with."`
	Experiments map[string]definitions.Experiment          `json:"experiments,omitempty" doc:"Experiments by name, each with the weight of its arms: whole numbers from 0, with one above 0. The first run of an element that uses a variable of an experiment draws an arm by weight, and the element keeps it while the arm exists. Arms are lowercase letters, digits and single hyphens."`
	Prompts     map[string]string                          `json:"prompts,omitempty" doc:"Prompts of the project by name, which every workflow reads with {prompt: name} unless it declares a prompt of the same name. Names and texts follow the rules of a workflow's prompts. Runs keep the prompts of the version they started with."`
	Context     definitions.Prompt                         `json:"context,omitempty" doc:"Prompt of the project that every agent command receives before its own, after which each workflow, step and job adds its context. It names prompts of the project."`
	Elements    map[string]definitions.ElementDeclaration  `json:"elements,omitempty" doc:"By element type: the counters its page shows as tiles and the sections of its tracking, each in display order. A counter key keeps one mode across element types."`
}

// DefinitionsDraft is one revision of a draft: the current revision, or an
// earlier one read by number.
type DefinitionsDraft struct {
	DefinitionsDraftSummary
	AssetsETag  string      `json:"assetsETag,omitempty" doc:"Identifies the asset keys, contents, kinds and permissions. Pass it with etag to refuse a change to assets modified since."`
	Definitions Definitions `json:"definitions"`
}

// DefinitionsDraftSummary describes a draft without its definitions.
type DefinitionsDraftSummary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty" doc:"Name given at creation. Omitted when none was given; clients then name the draft after its creator."`
	BaseVersion int64     `json:"baseVersion" doc:"Published version the draft started from or was last updated from; 0 when no version existed. Publishing a draft whose base is not the current version requires updating it or publishing it as it is."`
	CreatedBy   string    `json:"createdBy,omitempty" doc:"Identity that created the draft, when recorded."`
	Revision    int64     `json:"revision"`
	ETag        string    `json:"etag"`
	Author      string    `json:"author,omitempty" doc:"Identity that saved this revision. Omitted for revisions saved before authors were recorded."`
	SavedAt     time.Time `json:"savedAt,omitzero" doc:"Time this revision was saved. Omitted for revisions saved before authors were recorded."`
	Changes     *int      `json:"changes,omitempty" doc:"In listings, the number of workflows, trigger definitions, variables, experiments, project prompts and element declarations the draft adds, changes or removes compared with the version it started from, the project context counting as one. Omitted for a draft that cannot be read."`
}

// DefinitionsDraftList lists the drafts, the most recently saved first.
type DefinitionsDraftList struct {
	Items []DefinitionsDraftSummary `json:"items"`
}

// DraftCreation names a new draft and the version it copies.
type DraftCreation struct {
	Name  string `json:"name,omitempty" maxLength:"400" doc:"Optional name, at most 100 characters without surrounding spaces."`
	From  int64  `json:"from,omitempty" minimum:"0" doc:"Published version to copy, definitions and assets; 0 or omitted copies the current version."`
	Empty bool   `json:"empty,omitempty" doc:"Start from no definitions and no assets; the draft has no starting version. Refused together with from."`
}

// DraftRebase brings a draft up to the current version.
type DraftRebase struct {
	ETag        string            `json:"etag" doc:"ETag read with the draft."`
	Resolutions []MergeResolution `json:"resolutions,omitempty" maxItems:"10000" doc:"How to settle the conflicts a previous attempt reported. Every conflict needs one."`
}

// DefinitionsVersionSummary describes the version one publication recorded.
type DefinitionsVersionSummary struct {
	Version     int64             `json:"version" minimum:"1" doc:"Version number, from 1 in publication order."`
	PublishedAt time.Time         `json:"publishedAt" doc:"Publication time."`
	Author      string            `json:"author" doc:"Identity that published this version, or migration for the version recorded at upgrade from the definitions already published."`
	Name        string            `json:"name,omitempty" doc:"Short name given at publication."`
	Metadata    map[string]string `json:"metadata" doc:"Key-value pairs supplied with the publication."`
}

// DefinitionsVersion contains the workflows and triggers published after one publication.
type DefinitionsVersion struct {
	DefinitionsVersionSummary
	Definitions
}

// VersionSummary describes a version without its definitions.
func VersionSummary(version definitions.Version) DefinitionsVersionSummary {
	metadata := version.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	return DefinitionsVersionSummary{Version: version.Number, PublishedAt: version.PublishedAt, Author: version.Author, Name: version.Name, Metadata: metadata}
}

type DefinitionsVersionPage struct {
	Items []DefinitionsVersionSummary `json:"items"`
	Next  string                      `json:"next,omitempty"`
}

// DraftPublication describes the version a publication records.
type DraftPublication struct {
	AssetsETag string            `json:"assetsETag,omitempty" doc:"assetsETag of the reviewed draft; the publication is refused if its assets changed since."`
	Name       string            `json:"name,omitempty" doc:"Short name of the version: at most 24 characters without control characters, nor leading or trailing spaces."`
	Metadata   map[string]string `json:"metadata,omitempty" doc:"At most 32 entries. Keys have 1 to 64 characters among a-z, 0-9, '.', '-' and '_', starting with a letter or digit; values have 1 to 512 bytes of text without control characters."`
	AsIs       bool              `json:"asIs,omitempty" doc:"Publish a draft that started from an earlier version without updating it: its contents replace those of the current version."`
}

// DefinitionsDrafts separates editing from validation and atomic publication.
// Several drafts can exist, each starting from a published version. Each
// draft write records a revision with its author, the caller's identity, and
// each publication records the published definitions as a new version.
// A save or publication based on a stale etag is refused with a
// definitions.DraftChangedError describing the current revision.
type DefinitionsDrafts interface {
	GetPublishedDefinitions(context.Context) (Definitions, error)
	ListVersions(context.Context, definitions.VersionQuery) (DefinitionsVersionPage, error)
	GetVersion(context.Context, int64) (DefinitionsVersion, error)
	CreateDraft(ctx context.Context, author string, start definitions.DraftStart) (DefinitionsDraft, error)
	ListDrafts(context.Context) (DefinitionsDraftList, error)
	GetDraft(context.Context, string) (DefinitionsDraft, error)
	SaveDraft(ctx context.Context, id string, definitions Definitions, etag, author string) (DefinitionsDraft, error)
	// RestoreVersion replaces the definitions and assets of the draft read
	// with etag by those of a published version, as a new revision.
	RestoreVersion(ctx context.Context, id string, version int64, etag, author string) (DefinitionsDraft, error)
	// RebaseDraft merges into the draft read with etag the changes from the
	// version it started from to the current version, settling conflicts
	// with resolutions; unsettled conflicts return a MergeConflictsError.
	RebaseDraft(ctx context.Context, id, etag, author string, resolutions []MergeResolution) (DefinitionsDraft, error)
	// CheckDraft runs the checks of a publication by the caller and describes
	// what it would do.
	CheckDraft(ctx context.Context, id string, caller access.Caller) (DraftCheck, error)
	// CheckDefinitions makes the same checks for definitions no draft holds.
	CheckDefinitions(ctx context.Context, candidate DefinitionsCandidate, caller access.Caller) (DraftCheck, error)
	// PublishDraft publishes the draft read with etag, gives workflows and jobs
	// their declared roles with the caller's rights, and returns the version
	// it recorded.
	PublishDraft(ctx context.Context, id, etag string, caller access.Caller, publication DraftPublication) (DefinitionsVersionSummary, error)
	DeleteDraft(ctx context.Context, id, etag string) error
}

type draftInput struct {
	ID string `path:"id"`
}
type deleteDraftInput struct {
	ID   string `path:"id"`
	ETag string `query:"etag" doc:"If specified, discard the draft only if its revision still matches."`
}
type publishDraftInput struct {
	ID   string `path:"id"`
	ETag string `query:"etag"`
	Body *DraftPublication
}

// DefinitionsCandidate is a set of definitions to check before writing them to a
// draft.
type DefinitionsCandidate struct {
	Definitions      Definitions `json:"definitions"`
	Resources        []string    `json:"resources,omitempty" doc:"Keys of the files that would be published with the definitions."`
	ChangedResources []string    `json:"changedResources,omitempty" doc:"Keys of the files that differ from those of the current version, removed ones included."`
	Secrets          []string    `json:"secrets,omitempty" doc:"Names of secrets to consider as existing, because they are about to be created."`
	Parameters       []string    `json:"parameters,omitempty" doc:"Names of parameters to consider as existing, because they are about to be created."`
}

// A duplicated key can turn an update into a deletion in a draft patch.
func decodeStrict(body []byte, target any) error {
	err := jsonv2.Unmarshal(body, target, jsonv2.RejectUnknownMembers(true))
	var problem *jsonv2.SemanticError
	if errors.As(err, &problem) && errors.Is(problem.Err, jsonv2.ErrUnknownName) {
		return fmt.Errorf("json: unknown field %q", problem.JSONPointer.LastToken())
	}
	return err
}

// Validation must reject the same unknown fields as a draft save.
func (c *DefinitionsCandidate) UnmarshalJSON(data []byte) error {
	type candidate DefinitionsCandidate
	return decodeStrict(data, (*candidate)(c))
}

type definitionsCandidateInput struct{ Body DefinitionsCandidate }

// DraftCheck describes what publishing valid definitions would do.
type DraftCheck struct {
	Affected    []AffectedPath      `json:"affected" doc:"What the publication affects: each workflow that would run differently, and each changed part of the definitions that none of them uses."`
	RoleChanges []access.RoleChange `json:"roleChanges" doc:"Roles the publication gives to workflows and jobs or withdraws from them. Publishing needs the permission to update bindings only when there are some."`
	Secrets     []string            `json:"secrets" doc:"Names of the secrets the definitions use, which cannot be deleted once they are published."`
	Parameters  []string            `json:"parameters" doc:"Names of the parameters the definitions use, which cannot be deleted once they are published."`
}

// AffectedPath is a definition path a publication affects.
type AffectedPath struct {
	Path    string `json:"path" doc:"workflows/<id>/, variables/<name>, experiments/<name>, prompts/<name>, context, triggers/<id>, elements/<type> or resources/<key>."`
	Refused bool   `json:"refused,omitempty" doc:"The caller's roles do not let it publish this path. Publication is refused."`
}

type draftCheckOutput struct{ Body DraftCheck }
type definitionsVersionsInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Cursor string `query:"cursor"`
}
type definitionsVersionsOutput struct{ Body DefinitionsVersionPage }
type publishedVersionOutput struct{ Body DefinitionsVersionSummary }
type definitionsVersionInput struct {
	Version int64 `path:"version" minimum:"1"`
}
type definitionsVersionOutput struct{ Body DefinitionsVersion }
type draftOutput struct{ Body DefinitionsDraft }
type draftListOutput struct{ Body DefinitionsDraftList }
type createDraftInput struct {
	// An omitted body copies the current version without a name.
	Body *DraftCreation
}
type rebaseDraftInput struct {
	ID   string `path:"id"`
	Body DraftRebase
}
type definitionsOutput struct{ Body Definitions }
type saveDraftInput struct {
	ID   string `path:"id"`
	Body DraftContents
}

type DraftContents struct {
	ETag        string      `json:"etag"`
	Definitions Definitions `json:"definitions"`
}

// Drafts allow incomplete domain values, but misspelled fields must not vanish
// when the API decodes the JSON into typed declarations.
func (d *DraftContents) UnmarshalJSON(data []byte) error {
	type contents DraftContents
	return decodeStrict(data, (*contents)(d))
}

func (s *Server) mountDefinitions(group huma.API) {
	mount(group, access.DefinitionsGet, huma.Operation{OperationID: "read-published-definitions", Summary: "Read published workflows and triggers", Method: http.MethodGet, Path: "/definitions", Errors: refusals}, s.readPublishedDefinitions)
	mount(group, access.DefinitionsVersionsList, huma.Operation{OperationID: "list-definitions-versions", Summary: "List published definitions versions", Description: "Most recent first, without their definitions.", Method: http.MethodGet, Path: "/definitions/versions", Errors: refusals}, s.listVersions)
	mount(group, access.DefinitionsVersionsGet, huma.Operation{OperationID: "read-definitions-version", Summary: "Read the workflows and triggers of a definitions version", Method: http.MethodGet, Path: "/definitions/versions/{version}", Errors: refusals}, s.readVersion)
	mountHolding(group, access.DefinitionsDraftsCreate, huma.Operation{OperationID: "create-definitions-draft", Summary: "Create a definitions draft", Description: "Copy the workflows, trigger definitions and assets of a published version, the current one by default. Several drafts can exist.", Method: http.MethodPost, Path: "/definitions/drafts", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 10, Errors: refusals}, s.createDraft)
	s.mountDraftPresence(group)
	mount(group, access.DefinitionsDraftsList, huma.Operation{OperationID: "list-definitions-drafts", Summary: "List definitions drafts", Description: "Every draft without its definitions, the most recently saved first.", Method: http.MethodGet, Path: "/definitions/drafts", Errors: refusals}, s.listDrafts)
	mount(group, access.DefinitionsDraftsGet, huma.Operation{OperationID: "read-definitions-draft", Summary: "Read a definitions draft", Method: http.MethodGet, Path: "/definitions/drafts/{id}", Errors: refusals}, s.readDraft)
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{OperationID: "save-definitions-draft", Summary: "Replace draft contents", Description: "Incomplete definitions and unresolved dependencies are allowed until check or publication. Published definitions remain unchanged.", Method: http.MethodPut, Path: "/definitions/drafts/{id}", MaxBodyBytes: 16 << 20, SkipValidateBody: true, Errors: refusals}, s.saveDraft)
	s.mountDraftPatch(group)
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{OperationID: "rebase-definitions-draft", Summary: "Bring a draft up to the current version", Description: "Merge into the draft the changes from the version it started from to the current version: objects field by field, a workflow's steps by name, jobs, prompts, variables and trigger definitions by key, assets file by file. Without conflicts, or with every conflict settled by resolutions, the result is saved as a new revision that starts from the current version. Otherwise nothing is saved and the 409 answer lists the conflicts in a merge_conflicts detail.", Method: http.MethodPost, Path: "/definitions/drafts/{id}:rebase", MaxBodyBytes: 16 << 20, Errors: refusals}, s.rebaseDraft)
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{OperationID: "validate-definitions-draft", Summary: "Validate a draft without publishing it", Description: "Run the publication checks against current dependencies and list the affected paths and role changes. Publication checks again.", Method: http.MethodPost, Path: "/definitions/drafts/{id}:validate", Metadata: auditedAs(audit.Reads), Errors: refusals}, s.checkDraft)
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{OperationID: "validate-definitions", Summary: "Validate definitions that no draft holds", Description: "Run the publication checks on the definitions sent, as they would replace the current version, and list the affected paths and role changes. Nothing is saved.", Method: http.MethodPost, Path: "/definitions:validate", MaxBodyBytes: 16 << 20, SkipValidateBody: true, Metadata: auditedAs(audit.Reads), Errors: refusals}, s.checkDefinitions)
	mountHolding(group, access.DefinitionsDraftsPublish, huma.Operation{OperationID: "publish-definitions-draft", Summary: "Atomically publish workflows and triggers", Description: "Reject invalid definitions, dependencies, name or metadata. A draft that started from another version than the current one is refused with 409 and the args baseVersion and currentVersion, unless asIs publishes it as it is. Existing runs retain their snapshots. Workflows and jobs receive the roles they declare, and lose the others, with the rights of the caller; the publication is refused when the caller may not make one of these changes. Successful publication consumes the draft, leaves the other drafts, and records the published definitions as a new version, with the caller as author and the supplied name and metadata. The response describes that version.", Method: http.MethodPost, Path: "/definitions/drafts/{id}:publish", MaxBodyBytes: 64 << 10, Errors: refusals}, s.publishDraft)
	mountHolding(group, access.DefinitionsDraftsDelete, huma.Operation{OperationID: "delete-definitions-draft", Summary: "Discard a draft", Method: http.MethodDelete, Path: "/definitions/drafts/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, s.deleteDraft)
	s.mountDefinitionsImport(group)
	s.mountDefinitionsAssets(group)
}

func (s *Server) createDraft(ctx context.Context, in *createDraftInput) (*draftOutput, error) {
	var start definitions.DraftStart
	if in.Body != nil {
		start = definitions.DraftStart{Name: in.Body.Name, From: in.Body.From, Empty: in.Body.Empty}
	}
	caller, _ := CallerOf(ctx)
	draft, err := s.opts.DefinitionsDrafts.CreateDraft(ctx, caller.ID, start)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "create definitions draft", err)
	}
	audit.Changed(ctx, "/definitions/drafts/"+draft.ID)
	return &draftOutput{Body: draft}, nil
}
func (s *Server) listDrafts(ctx context.Context, _ *struct{}) (*draftListOutput, error) {
	drafts, err := s.opts.DefinitionsDrafts.ListDrafts(ctx)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list definitions drafts", err)
	}
	if drafts.Items == nil {
		drafts.Items = []DefinitionsDraftSummary{}
	}
	return &draftListOutput{Body: drafts}, nil
}
func (s *Server) rebaseDraft(ctx context.Context, in *rebaseDraftInput) (*draftOutput, error) {
	caller, _ := CallerOf(ctx)
	draft, err := s.opts.DefinitionsDrafts.RebaseDraft(ctx, in.ID, in.Body.ETag, caller.ID, in.Body.Resolutions)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "rebase definitions draft", err)
	}
	return &draftOutput{Body: draft}, nil
}
func (s *Server) readDraft(ctx context.Context, in *draftInput) (*draftOutput, error) {
	draft, err := s.opts.DefinitionsDrafts.GetDraft(ctx, in.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read definitions draft", err)
	}
	return &draftOutput{Body: draft}, nil
}
func (s *Server) saveDraft(ctx context.Context, in *saveDraftInput) (*draftOutput, error) {
	if in.Body.Definitions.Workflows == nil || in.Body.Definitions.Triggers == nil {
		return nil, Refuse(InvalidArgument, "definitions must include workflows and triggers objects")
	}
	caller, _ := CallerOf(ctx)
	draft, err := s.opts.DefinitionsDrafts.SaveDraft(ctx, in.ID, in.Body.Definitions, in.Body.ETag, caller.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "save definitions draft", err)
	}
	return &draftOutput{Body: draft}, nil
}
func (s *Server) checkDefinitions(ctx context.Context, in *definitionsCandidateInput) (*draftCheckOutput, error) {
	caller, _ := CallerOf(ctx)
	check, err := s.opts.DefinitionsDrafts.CheckDefinitions(ctx, in.Body, caller)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "validate definitions", err)
	}
	return &draftCheckOutput{Body: check}, nil
}
func (s *Server) checkDraft(ctx context.Context, in *draftInput) (*draftCheckOutput, error) {
	caller, _ := CallerOf(ctx)
	check, err := s.opts.DefinitionsDrafts.CheckDraft(ctx, in.ID, caller)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "check definitions draft", err)
	}
	return &draftCheckOutput{Body: check}, nil
}
func (s *Server) publishDraft(ctx context.Context, in *publishDraftInput) (*publishedVersionOutput, error) {
	var publication DraftPublication
	if in.Body != nil {
		publication = *in.Body
	}
	caller, _ := CallerOf(ctx)
	version, err := s.opts.DefinitionsDrafts.PublishDraft(ctx, in.ID, in.ETag, caller, publication)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "publish definitions draft", err)
	}
	audit.Changed(ctx, "/definitions/versions/"+strconv.FormatInt(version.Version, 10))
	return &publishedVersionOutput{Body: version}, nil
}
func (s *Server) deleteDraft(ctx context.Context, in *deleteDraftInput) (*struct{}, error) {
	if err := s.opts.DefinitionsDrafts.DeleteDraft(ctx, in.ID, in.ETag); err != nil {
		return nil, translateError(ctx, s.opts.Log, "delete definitions draft", err)
	}
	return nil, nil
}

func (s *Server) readPublishedDefinitions(ctx context.Context, _ *struct{}) (*definitionsOutput, error) {
	definitions, err := s.opts.DefinitionsDrafts.GetPublishedDefinitions(ctx)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read published definitions", err)
	}
	return &definitionsOutput{Body: definitions}, nil
}

func (s *Server) listVersions(ctx context.Context, in *definitionsVersionsInput) (*definitionsVersionsOutput, error) {
	const queryKey = "definitions-versions"
	cursor, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.DefinitionsDrafts.ListVersions(ctx, definitions.VersionQuery{Limit: in.Limit, Cursor: cursor})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list definitions versions", err)
	}
	if page.Items == nil {
		page.Items = []DefinitionsVersionSummary{}
	}
	page.Next = encodeCursor(queryKey, page.Next)
	return &definitionsVersionsOutput{Body: page}, nil
}

func (s *Server) readVersion(ctx context.Context, in *definitionsVersionInput) (*definitionsVersionOutput, error) {
	version, err := s.opts.DefinitionsDrafts.GetVersion(ctx, in.Version)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read definitions version", err)
	}
	return &definitionsVersionOutput{Body: version}, nil
}
