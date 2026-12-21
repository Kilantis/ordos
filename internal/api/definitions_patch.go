package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
)

// DraftPatch changes some definitions of a draft and leaves the others as
// they are.
type DraftPatch struct {
	ETag        string           `json:"etag" doc:"ETag read with the draft."`
	Definitions DefinitionsPatch `json:"definitions"`
}

// DefinitionsPatch names the definitions to change. In each map, an entry
// sets the definition of that name and a null entry removes it; names absent
// from the map are left as they are.
type DefinitionsPatch struct {
	Workflows map[string]*WorkflowSpec                    `json:"workflows,omitempty" doc:"Workflows to set by name; null removes one."`
	Triggers  map[string]*definitions.EndpointDeclaration `json:"triggers,omitempty" doc:"Trigger endpoints to set by name; null removes one."`
	Variables map[string]*string                          `json:"variables,omitempty" doc:"Text variables to set by name; null removes one."`
	Prompts   map[string]*string                          `json:"prompts,omitempty" doc:"Prompts of the project to set by name; null removes one."`
	Context   *definitions.Prompt                         `json:"context,omitempty" doc:"Replaces the context of the project; an empty list removes it."`
	Elements  map[string]*definitions.ElementDeclaration  `json:"elements,omitempty" doc:"Element type declarations to set by type; null removes one."`
}

// Drafts allow incomplete domain values, but misspelled fields must not vanish
// when the API decodes the JSON into typed declarations.
func (d *DraftPatch) UnmarshalJSON(data []byte) error {
	type patch DraftPatch
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*patch)(d))
}

type patchDraftInput struct {
	ID   string `path:"id"`
	Body DraftPatch
}

func (s *Server) mountDraftPatch(group huma.API) {
	mount(group, access.DefinitionsDraftsUpdate, huma.Operation{
		OperationID: "patch-definitions-draft", Summary: "Change some draft definitions",
		Description: "Set or remove the named workflows, triggers, variables, prompts and element declarations, and leave the others as they are. The change applies to the revision read with etag; a stale etag is refused like a save.",
		Method:      http.MethodPatch, Path: "/definitions/drafts/{id}", MaxBodyBytes: 16 << 20, SkipValidateBody: true, Errors: refusals,
	}, s.patchDraft)
}

func (s *Server) patchDraft(ctx context.Context, in *patchDraftInput) (*draftOutput, error) {
	draft, err := s.opts.DefinitionsDrafts.GetDraft(ctx, in.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read definitions draft", err)
	}
	changed := draft.Definitions
	patch := in.Body.Definitions
	changed.Workflows = patchEntries(changed.Workflows, patch.Workflows)
	changed.Triggers = patchEntries(changed.Triggers, patch.Triggers)
	changed.Variables = patchEntries(changed.Variables, patch.Variables)
	changed.Prompts = patchEntries(changed.Prompts, patch.Prompts)
	changed.Elements = patchEntries(changed.Elements, patch.Elements)
	if patch.Context != nil {
		changed.Context = *patch.Context
	}
	if changed.Workflows == nil {
		changed.Workflows = map[string]WorkflowSpec{}
	}
	if changed.Triggers == nil {
		changed.Triggers = map[string]definitions.EndpointDeclaration{}
	}
	// The save checks etag against the current revision, so a draft changed
	// since it was read here is refused rather than overwritten.
	caller, _ := CallerOf(ctx)
	saved, err := s.opts.DefinitionsDrafts.SaveDraft(ctx, in.ID, changed, in.Body.ETag, caller.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "patch definitions draft", err)
	}
	return &draftOutput{Body: saved}, nil
}

// patchEntries returns a copy of current with each named entry set, or
// removed when its value is nil.
func patchEntries[T any](current map[string]T, changes map[string]*T) map[string]T {
	if len(changes) == 0 {
		return current
	}
	result := make(map[string]T, len(current)+len(changes))
	for name, value := range current {
		result[name] = value
	}
	for name, value := range changes {
		if value == nil {
			delete(result, name)
			continue
		}
		result[name] = *value
	}
	return result
}
