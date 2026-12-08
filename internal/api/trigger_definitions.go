package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"github.com/danielgtaylor/huma/v2"
)

// DefinitionsTriggers reads published trigger declarations independently of
// received calls. A trigger's definition is not a separate CRUD resource; it
// goes through the same draft/publish lifecycle as workflows.
type DefinitionsTriggers interface {
	GetTrigger(context.Context, string) (definitions.HookEndpoint, error)
	ListTriggers(context.Context, definitions.HookEndpointQuery) (definitions.HookEndpointPage, error)
	// TriggerChanges returns the published version that last created or
	// changed each trigger revision, keyed by trigger ID. Revisions no
	// version records are absent.
	TriggerChanges(ctx context.Context, revisions map[string]int64) (map[string]definitions.Version, error)
}

// HookEndpoint is a published trigger definition, its revision and the
// version that last changed it.
type HookEndpoint struct {
	ID         string                          `json:"id"`
	Revision   int64                           `json:"revision"`
	Definition definitions.EndpointDeclaration `json:"definition"`
	LastChange *DefinitionsVersionSummary      `json:"lastChange,omitempty" doc:"Published definitions version that last created or changed this trigger."`
}

// showTriggers attaches to each trigger the version that last changed it.
func (s *Server) showTriggers(ctx context.Context, triggers []definitions.HookEndpoint) ([]HookEndpoint, error) {
	revisions := make(map[string]int64, len(triggers))
	for _, trigger := range triggers {
		revisions[trigger.ID] = trigger.Revision
	}
	changes, err := s.opts.DefinitionsTriggers.TriggerChanges(ctx, revisions)
	if err != nil {
		return nil, err
	}
	shown := make([]HookEndpoint, 0, len(triggers))
	for _, trigger := range triggers {
		shown = append(shown, HookEndpoint{ID: trigger.ID, Revision: trigger.Revision, Definition: trigger.Definition, LastChange: lastChange(changes, trigger.ID)})
	}
	return shown, nil
}

func (s *Server) mountDefinitionsTriggers(group huma.API) {
	mount(group, access.DefinitionsTriggersList, huma.Operation{OperationID: "list-definitions-triggers", Summary: "List published trigger definitions", Method: http.MethodGet, Path: "/definitions/triggers", Errors: refusals}, s.listDefinitionsTriggers)
	mount(group, access.DefinitionsTriggersGet, huma.Operation{OperationID: "read-definitions-trigger", Summary: "Read a published trigger definition", Method: http.MethodGet, Path: "/definitions/triggers/{id}", Errors: refusals}, s.readDefinitionsTrigger)
}

type definitionsTriggerInput struct {
	ID string `path:"id" doc:"Trigger ID, distinct from its delivery path."`
}
type definitionsTriggerOutput struct{ Body HookEndpoint }
type definitionsTriggersListInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Cursor string `query:"cursor"`
}
type definitionsTriggersListOutput struct {
	Body struct {
		Items []HookEndpoint `json:"items"`
		Next  string         `json:"next,omitempty"`
	}
}

func (s *Server) readDefinitionsTrigger(ctx context.Context, in *definitionsTriggerInput) (*definitionsTriggerOutput, error) {
	trigger, err := s.opts.DefinitionsTriggers.GetTrigger(ctx, in.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the trigger definition", err)
	}
	shown, err := s.showTriggers(ctx, []definitions.HookEndpoint{trigger})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the trigger definition changes", err)
	}
	return &definitionsTriggerOutput{Body: shown[0]}, nil
}

func (s *Server) listDefinitionsTriggers(ctx context.Context, in *definitionsTriggersListInput) (*definitionsTriggersListOutput, error) {
	const queryKey = "definitions-triggers"
	cursor, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.DefinitionsTriggers.ListTriggers(ctx, definitions.HookEndpointQuery{Limit: in.Limit, Cursor: cursor})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list trigger definitions", err)
	}
	out := &definitionsTriggersListOutput{}
	if out.Body.Items, err = s.showTriggers(ctx, page.Items); err != nil {
		return nil, translateError(ctx, s.opts.Log, "list trigger definition changes", err)
	}
	out.Body.Next = encodeCursor(queryKey, page.Next)
	return out, nil
}
