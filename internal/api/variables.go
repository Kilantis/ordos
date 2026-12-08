package api

import (
	"context"
	"errors"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// Variables manages non-secret configuration values. A variable is not a
// credential: readers receive its value, and listing returns metadata only
// because values can be large, not to hide them.
type Variables interface {
	ListVariables(ctx context.Context, query access.CredentialQuery) ([]access.VariableMetadata, error)
	GetVariable(ctx context.Context, name string) (access.Variable, error)
	PutVariable(ctx context.Context, name, value, actor string, allowMissing bool) error
	DeleteVariable(ctx context.Context, name, actor string) error
}

type variableListInput struct {
	Order string `query:"order" default:"asc" enum:"asc,desc"`
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Name  string `query:"name" maxLength:"200" doc:"Keep variables whose name contains this text. The filter is literal; it has no wildcards."`
}
type variableNameInput struct {
	Name string `path:"name" minLength:"1" maxLength:"200"`
}
type putVariableInput struct {
	Name         string `path:"name" minLength:"1" maxLength:"200"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Value string `json:"value" maxLength:"65536" doc:"Variable text, up to 64 KiB. It may be empty but must not contain a NUL byte, because jobs receive it as an environment variable."`
	}
}
type variableListOutput struct{ Body []access.VariableMetadata }
type variableOutput struct{ Body access.Variable }

func (s *Server) mountVariables(group huma.API) {
	mount(group, access.VariablesList, huma.Operation{OperationID: "list-variables", Summary: "List variables", Description: "Return a page of variable names, previews of up to 240 characters, and their last change. Read one variable to obtain its complete value.", Method: http.MethodGet, Path: "/variables", Errors: refusals}, func(ctx context.Context, in *variableListInput) (*variableListOutput, error) {
		items, err := s.opts.Variables.ListVariables(ctx, access.CredentialQuery{After: in.After, Limit: in.Limit, Filter: in.Name, Descending: in.Order == "desc"})
		return &variableListOutput{Body: items}, s.variableError(ctx, err)
	})
	mount(group, access.VariablesGet, huma.Operation{OperationID: "read-variable", Summary: "Read a variable", Description: "Return the variable with its value. Variables hold configuration rather than credentials, so the value is not withheld.", Method: http.MethodGet, Path: "/variables/{name}", Errors: refusals}, func(ctx context.Context, in *variableNameInput) (*variableOutput, error) {
		variable, err := s.opts.Variables.GetVariable(ctx, in.Name)
		return &variableOutput{Body: variable}, s.variableError(ctx, err)
	})
	mount(group, access.VariablesUpdate, huma.Operation{OperationID: "put-variable", Summary: "Create or replace a variable", Description: "Fails with 404 unless the name already exists, or allowMissing=true is given to create it. Later attempts receive the new value; existing attempts keep their captured values.", Method: http.MethodPut, Path: "/variables/{name}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 512 << 10, Errors: refusals}, func(ctx context.Context, in *putVariableInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		caller, _ := CallerOf(ctx)
		return nil, s.variableError(ctx, s.opts.Variables.PutVariable(ctx, in.Name, in.Body.Value, caller.ID, in.AllowMissing))
	})
	mount(group, access.VariablesDelete, huma.Operation{OperationID: "delete-variable", Summary: "Delete a variable", Description: "Remove a variable. Deletion is refused while a published definition or an unfinished run still references it.", Method: http.MethodDelete, Path: "/variables/{name}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *variableNameInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		caller, _ := CallerOf(ctx)
		return nil, s.variableError(ctx, s.opts.Variables.DeleteVariable(ctx, in.Name, caller.ID))
	})
}

func (s *Server) variableError(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, access.ErrInvalidVariable):
		return Refuse(InvalidArgument, "variable name must contain 1 to 200 bytes without surrounding whitespace; value must contain at most 65536 bytes of UTF-8 text without NUL")
	case errors.Is(err, access.ErrNoVariable):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrVariableInUse), errors.Is(err, access.ErrVariableNameTaken):
		return Refuse(Conflict, err.Error())
	default:
		return translateError(ctx, s.opts.Log, "manage variables", err)
	}
}
