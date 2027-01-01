package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"github.com/danielgtaylor/huma/v2"
)

// Federations manages incoming external token issuers. Grants themselves are
// IAM bindings (see IAMBindings); there is no separate /federations/{id}/grants
// route.
type Federations interface {
	ListFederations(ctx context.Context, name, after string, limit int) ([]access.Federation, error)
	GetFederation(ctx context.Context, id string) (access.Federation, error)
	PutFederation(ctx context.Context, federation access.Federation, caller access.Caller) error
	CreateFederation(ctx context.Context, federation access.Federation) error
	DeleteFederation(ctx context.Context, id string) error
}

type federationsListInput struct {
	Name  string `query:"name" maxLength:"200" doc:"Literal case-insensitive match on ID or display name"`
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type federationIDInput struct {
	ID string `path:"id"`
}
type putFederationInput struct {
	IfMatch string `header:"If-Match" doc:"Refuse to replace any other version of the federation."`
	ID      string `path:"id"`
	Body    federationBody
}
type createFederationInput struct {
	Body federationBody
}
type federationBody struct {
	ID           string             `json:"id,omitempty" maxLength:"100"`
	Name         string             `json:"name,omitempty" maxLength:"200"`
	Issuer       string             `json:"issuer" minLength:"1" maxLength:"2048"`
	DiscoveryURL string             `json:"discoveryURL,omitempty" maxLength:"2048"`
	Audiences    []string           `json:"audiences" minItems:"1"`
	CABundle     string             `json:"caBundle,omitempty" maxLength:"65536"`
	Attributes   []access.Attribute `json:"attributes"`
	Subject      access.Subject     `json:"subject"`
	Enabled      bool               `json:"enabled"`
}
type federationListOutput struct{ Body []access.Federation }
type federationOutput struct {
	ETag string `header:"ETag"`
	Body access.Federation
}

func (s *Server) mountFederations() {
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)

	mount(group, access.FederationsList, huma.Operation{OperationID: "list-federations", Method: http.MethodGet, Path: "/federations", Errors: refusals}, func(ctx context.Context, in *federationsListInput) (*federationListOutput, error) {
		items, err := s.opts.Federations.ListFederations(ctx, in.Name, in.After, in.Limit)
		return &federationListOutput{Body: items}, s.federationsError(ctx, err)
	})
	mount(group, access.FederationsCreate, huma.Operation{OperationID: "create-federation", Method: http.MethodPost, Path: "/federations", DefaultStatus: http.StatusCreated, MaxBodyBytes: 128 << 10, Errors: refusals}, func(ctx context.Context, in *createFederationInput) (*federationOutput, error) {
		if in.Body.ID == "" {
			return nil, Refuse(InvalidArgument, "field id: an identifier is required")
		}
		federation := federationOf(in.Body.ID, in.Body)
		if err := s.opts.Federations.CreateFederation(ctx, federation); err != nil {
			return nil, s.federationsError(ctx, err)
		}
		audit.Changed(ctx, "/federations/"+federation.ID)
		stored, err := s.opts.Federations.GetFederation(ctx, federation.ID)
		return &federationOutput{ETag: stored.ETag, Body: stored}, s.federationsError(ctx, err)
	})
	mount(group, access.FederationsGet, huma.Operation{OperationID: "read-federation", Method: http.MethodGet, Path: "/federations/{id}", Errors: refusals}, func(ctx context.Context, in *federationIDInput) (*federationOutput, error) {
		item, err := s.opts.Federations.GetFederation(ctx, in.ID)
		return &federationOutput{ETag: item.ETag, Body: item}, s.federationsError(ctx, err)
	})
	mount(group, access.FederationsUpdate, huma.Operation{OperationID: "update-federation", Method: http.MethodPut, Path: "/federations/{id}", MaxBodyBytes: 128 << 10, Errors: conditionalRefusals}, func(ctx context.Context, in *putFederationInput) (*federationOutput, error) {
		caller, _ := CallerOf(ctx)
		if in.Body.ID != "" && in.Body.ID != in.ID {
			return nil, Refuse(InvalidArgument, "field id: must match the path")
		}
		federation := federationOf(in.ID, in.Body)
		version, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		if version != "" {
			federation.ETag = strconv.Quote(version)
		}
		if err := s.opts.Federations.PutFederation(ctx, federation, caller); err != nil {
			return nil, s.federationsError(ctx, err)
		}
		stored, err := s.opts.Federations.GetFederation(ctx, federation.ID)
		return &federationOutput{ETag: stored.ETag, Body: stored}, s.federationsError(ctx, err)
	})
	mount(group, access.FederationsDelete, huma.Operation{OperationID: "delete-federation", Method: http.MethodDelete, Path: "/federations/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *federationIDInput) (*struct{}, error) {
		return nil, s.federationsError(ctx, s.opts.Federations.DeleteFederation(ctx, in.ID))
	})
}

func federationOf(id string, body federationBody) access.Federation {
	return access.Federation{
		ID:           id,
		Name:         body.Name,
		Issuer:       body.Issuer,
		DiscoveryURL: body.DiscoveryURL,
		Audiences:    body.Audiences,
		CABundle:     body.CABundle,
		Attributes:   body.Attributes,
		Subject:      body.Subject,
		Enabled:      body.Enabled,
	}
}

func (s *Server) federationsError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, access.ErrNoFederation):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrFederationExists):
		return Refuse(AlreadyExists, err.Error())
	case errors.Is(err, access.ErrFederationChanged):
		return refusePrecondition(RevisionConflict, err.Error())
	case errors.Is(err, access.ErrAttributeOrphaned):
		return Refuse(Conflict, err.Error())
	case errors.Is(err, access.ErrInvalidFederation), errors.Is(err, access.ErrInvalidPrincipal):
		return Refuse(InvalidArgument, err.Error())
	default:
		return translateError(ctx, s.opts.Log, "manage federations", err)
	}
}
