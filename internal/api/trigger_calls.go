package api

import (
	"context"
	"encoding/json"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// TriggerCallList pages received calls by cursor so new arrivals do not shift
// offsets or repeat rows. History is unbounded and must not be loaded whole.
type TriggerCallList struct {
	Calls []TriggerCall `json:"calls" doc:"Received trigger calls in reverse insertion order."`
	Next  string        `json:"next,omitempty" doc:"Continuation cursor, omitted on the final page."`
}

type triggerCallListInput struct {
	Search string `query:"search" maxLength:"200" doc:"Literal case-insensitive match on endpoint, path, faults and trigger identities before pagination"`
	Result string `query:"result" enum:"started,none,fault" doc:"Filter calls with a run, without a run, or with any parsing/trigger error. Applied before pagination."`
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum received calls per page."`
	Cursor string `query:"cursor" doc:"Continuation cursor from the previous page."`
}

type triggerCallListOutput struct {
	Body TriggerCallList
}

type triggerCallInput struct {
	ID string `path:"id"`
}
type triggerCallOutput struct{ Body TriggerCall }

func (s *Server) mountTriggerCalls(group huma.API) {
	mount(group, access.TriggersCallsList, huma.Operation{
		OperationID: "list-trigger-calls",
		Summary:     "List received trigger calls",
		Description: "Page received call metadata, request paths and trigger results. Read one call to retrieve its original payload and retained headers.",
		Method:      http.MethodGet,
		Path:        "/triggers/calls",
		Errors:      refusals,
	}, s.listTriggerCalls)
	mount(group, access.TriggersCallsGet, huma.Operation{
		OperationID: "read-trigger-call", Summary: "Read a received trigger call",
		Method: http.MethodGet, Path: "/triggers/calls/{id}", Errors: refusals,
	}, s.readTriggerCall)
}

func (s *Server) readTriggerCall(ctx context.Context, in *triggerCallInput) (*triggerCallOutput, error) {
	call, err := s.opts.TriggerCalls.GetTriggerCall(ctx, in.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the received trigger call", err)
	}
	return &triggerCallOutput{Body: call}, nil
}

// listTriggerCalls binds the continuation cursor to the selected result filter.
func (s *Server) listTriggerCalls(ctx context.Context, in *triggerCallListInput) (*triggerCallListOutput, error) {
	filter, _ := json.Marshal([]string{in.Result, in.Search})
	queryKey := "triggers.calls:" + string(filter)
	position, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.TriggerCalls.ListTriggerCalls(ctx, TriggerCallQuery{Limit: in.Limit, Cursor: position, Result: in.Result, Search: in.Search})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the received trigger calls", err)
	}
	shown := TriggerCallList{Calls: append([]TriggerCall(nil), page.Items...), Next: encodeCursor(queryKey, page.Next)}
	for i := range shown.Calls {
		shown.Calls[i].Body = nil
		shown.Calls[i].Headers = nil
	}
	if shown.Calls == nil {
		shown.Calls = []TriggerCall{}
	}
	return &triggerCallListOutput{Body: shown}, nil
}
