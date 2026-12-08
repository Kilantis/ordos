package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
	"github.com/go-jose/go-jose/v4"
)

// Workload issues job identity tokens and exposes their public signing keys.
type Workload interface {
	IssueIdentityToken(ctx context.Context, job access.Job, audience string, now time.Time) (token string, expiresAt time.Time, err error)
	JWKS(ctx context.Context) (jose.JSONWebKeySet, error)
}

type identityTokenInput struct {
	JobRunID string `path:"jobRun"`
	Body     struct {
		Audience string `json:"audience" minLength:"1" maxLength:"2048"`
	}
}
type identityTokenOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
		Issuer    string    `json:"issuer"`
	}
}

// Raw JSON preserves the JWK wire format without exposing X.509 internals in the API schema.
type jwksOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Keys []json.RawMessage `json:"keys" doc:"Each entry is one JSON Web Key (RFC 7517): kty, kid, use, alg and the public key material fields for that key type."`
	}
}

// rawJWKS re-marshals a JSONWebKeySet through its own correct MarshalJSON so
// jwksOutput carries the exact bytes go-jose would produce, without exposing
// its Go struct shape to schema reflection.
func rawJWKS(set jose.JSONWebKeySet) (jwksOutput, error) {
	var out jwksOutput
	for _, key := range set.Keys {
		encoded, err := json.Marshal(key)
		if err != nil {
			return jwksOutput{}, err
		}
		out.Body.Keys = append(out.Body.Keys, encoded)
	}
	if out.Body.Keys == nil {
		out.Body.Keys = []json.RawMessage{}
	}
	return out, nil
}

type discoveryOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Issuer                           string   `json:"issuer"`
		JWKSURI                          string   `json:"jwks_uri"`
		ResponseTypesSupported           []string `json:"response_types_supported"`
		SubjectTypesSupported            []string `json:"subject_types_supported"`
		IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
	}
}

// mountIdentityToken registers the worker-scoped identity-token route inside
// the caller's existing workerGuard-protected group.
func (s *Server) mountIdentityToken(group huma.API) {
	huma.Register(group, huma.Operation{
		OperationID: "issue-identity-token",
		Summary:     "Issue a workload identity token",
		Description: "Issue a short-lived identity token for this job run and the requested audience.",
		Method:      http.MethodPost, Path: "/{jobRun}/identityToken", Errors: refusals,
	}, s.issueIdentityToken)
}

func (s *Server) issueIdentityToken(ctx context.Context, in *identityTokenInput) (*identityTokenOutput, error) {
	job, err := s.jobClaims(ctx, in.JobRunID)
	if err != nil {
		return nil, err
	}
	token, expiresAt, err := s.opts.Workload.IssueIdentityToken(ctx, job, in.Body.Audience, s.opts.Now())
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "issue workload identity token", err)
	}
	out := &identityTokenOutput{CacheControl: "no-store"}
	out.Body.Token = token
	out.Body.ExpiresAt = expiresAt
	out.Body.Issuer = s.opts.APIURL
	return out, nil
}

// Discovery uses the configured public API URL as issuer.
func (s *Server) mountWorkload() {
	root := huma.NewGroup(s.api, "")
	mountOpen(root, huma.Operation{
		OperationID: "read-workload-discovery",
		Summary:     "Read workload identity discovery metadata",
		Description: "Publish the issuer and public-key URL for workload identity verification.",
		Method:      http.MethodGet, Path: "/.well-known/openid-configuration",
		Errors: []int{http.StatusNotFound},
	}, s.readWorkloadDiscovery)
	mountOpen(root, huma.Operation{
		OperationID: "read-workload-jwks",
		Summary:     "Read the workload identity signing keys",
		Method:      http.MethodGet, Path: "/.well-known/jwks.json",
		Errors: []int{http.StatusNotFound},
	}, s.readWorkloadJWKS)
}

func (s *Server) readWorkloadDiscovery(ctx context.Context, _ *struct{}) (*discoveryOutput, error) {
	if s.opts.APIURL == "" {
		return nil, Refuse(NotFound, "workload identity discovery requires a configured API URL")
	}
	out := &discoveryOutput{CacheControl: "max-age=300"}
	out.Body.Issuer = s.opts.APIURL
	out.Body.JWKSURI = strings.TrimSuffix(s.opts.APIURL, "/") + "/.well-known/jwks.json"
	out.Body.ResponseTypesSupported = []string{"id_token"}
	out.Body.SubjectTypesSupported = []string{"public"}
	out.Body.IDTokenSigningAlgValuesSupported = []string{"RS256"}
	return out, nil
}

func (s *Server) readWorkloadJWKS(ctx context.Context, _ *struct{}) (*jwksOutput, error) {
	if s.opts.APIURL == "" {
		return nil, Refuse(NotFound, "workload identity discovery requires a configured API URL")
	}
	set, err := s.opts.Workload.JWKS(ctx)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read workload JWKS", err)
	}
	out, err := rawJWKS(set)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "encode workload JWKS", err)
	}
	out.CacheControl = "max-age=300"
	return &out, nil
}
