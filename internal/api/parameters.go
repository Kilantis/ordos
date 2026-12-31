package api

import (
	"context"
	"errors"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// Parameters manages non-secret configuration values. A parameter is not a
// credential: readers receive its value, and listing returns metadata only
// because values can be large, not to hide them.
type Parameters interface {
	ListParameters(ctx context.Context, query access.CredentialQuery) ([]access.ParameterMetadata, error)
	GetParameter(ctx context.Context, name string) (access.Parameter, error)
	PutParameter(ctx context.Context, name, value, actor string, allowMissing bool) error
	DeleteParameter(ctx context.Context, name string) error
}

type parameterListInput struct {
	Order  string `query:"order" default:"asc" enum:"asc,desc"`
	After  string `query:"after"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Name   string `query:"name" maxLength:"200" doc:"Keep parameters whose name contains this text. The filter is literal; it has no wildcards."`
	Prefix string `query:"prefix" maxLength:"200" doc:"Keep parameters whose name starts with this text. A role limited to a prefix needs it."`
}

func (in *parameterListInput) reach() (access.Condition, error) {
	return access.Condition{Prefix: in.Prefix}, nil
}

type parameterNameInput struct {
	Name string `path:"name" minLength:"1" maxLength:"200"`
}

func (in *parameterNameInput) reach() (access.Condition, error) {
	return access.Condition{Prefix: in.Name}, nil
}

func (in *deleteParameterInput) reach() (access.Condition, error) {
	return access.Condition{Prefix: in.Name}, nil
}

type deleteParameterInput struct {
	Name    string `path:"name" minLength:"1" maxLength:"200"`
	IfMatch string `header:"If-Match"`
}
type putParameterInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Name         string `path:"name" minLength:"1" maxLength:"200"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Value string `json:"value" maxLength:"65536" doc:"Parameter text, up to 64 KiB. It may be empty but must not contain a NUL byte, because jobs receive it as an environment variable."`
	}
}

func (in *putParameterInput) reach() (access.Condition, error) {
	return access.Condition{Prefix: in.Name}, nil
}

type parameterListOutput struct{ Body []access.ParameterMetadata }
type parameterOutput struct {
	ETag string `header:"ETag"`
	Body access.Parameter
}

func (s *Server) mountParameters(group huma.API) {
	mountReaching(group, access.ParametersList, (*parameterListInput).reach, huma.Operation{OperationID: "list-parameters", Summary: "List parameters", Description: "Return a page of parameter names, previews of up to 240 characters, and their last change. Read one parameter to obtain its complete value.", Method: http.MethodGet, Path: "/parameters", Errors: refusals}, func(ctx context.Context, in *parameterListInput) (*parameterListOutput, error) {
		items, err := s.opts.Parameters.ListParameters(ctx, access.CredentialQuery{After: in.After, Limit: in.Limit, Filter: in.Name, Prefix: in.Prefix, Descending: in.Order == "desc"})
		return &parameterListOutput{Body: items}, s.parameterError(ctx, err)
	})
	mountReaching(group, access.ParametersGet, (*parameterNameInput).reach, huma.Operation{OperationID: "read-parameter", Summary: "Read a parameter", Description: "Return the parameter with its value. Parameters hold configuration rather than credentials, so the value is not withheld.", Method: http.MethodGet, Path: "/parameters/{name}", Errors: refusals}, func(ctx context.Context, in *parameterNameInput) (*parameterOutput, error) {
		parameter, err := s.opts.Parameters.GetParameter(ctx, in.Name)
		return &parameterOutput{ETag: parameter.ETag, Body: parameter}, s.parameterError(ctx, err)
	})
	mountReaching(group, access.ParametersUpdate, (*putParameterInput).reach, huma.Operation{OperationID: "put-parameter", Summary: "Create or replace a parameter", Description: "Fails with 404 unless the name already exists, or allowMissing=true is given to create it. Later attempts receive the new value; existing attempts keep their captured values. " + conditionalWrite, Method: http.MethodPut, Path: "/parameters/{name}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 512 << 10, Errors: conditionalRefusals}, func(ctx context.Context, in *putParameterInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		caller, _ := CallerOf(ctx)
		create, version, err := optionalPrecondition(in.IfMatch, in.IfNoneMatch, in.AllowMissing)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "parameters", in.Name, create, version); err != nil {
			return nil, err
		}
		return nil, s.parameterError(ctx, s.opts.Parameters.PutParameter(ctx, in.Name, in.Body.Value, caller.ID, in.AllowMissing))
	})
	mountReaching(group, access.ParametersDelete, (*deleteParameterInput).reach, huma.Operation{OperationID: "delete-parameter", Summary: "Delete a parameter", Description: "Remove a parameter. Deletion is refused while a published definition or an unfinished run still references it.", Method: http.MethodDelete, Path: "/parameters/{name}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *deleteParameterInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		version, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "parameters", in.Name, false, version); err != nil {
			return nil, err
		}
		return nil, s.parameterError(ctx, s.opts.Parameters.DeleteParameter(ctx, in.Name))
	})
}

func (s *Server) parameterError(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, access.ErrInvalidParameter):
		return Refuse(InvalidArgument, "parameter name must contain 1 to 200 bytes without surrounding whitespace; value must contain at most 65536 bytes of UTF-8 text without NUL")
	case errors.Is(err, access.ErrNoParameter):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrParameterInUse):
		return refuseUsed(ctx, err)
	default:
		return translateError(ctx, s.opts.Log, "manage parameters", err)
	}
}
