// Package api serves ordos's operator and worker HTTP APIs and generates OpenAPI
// from their route and type declarations. Operator credentials and job tokens
// have separate authentication boundaries. Handler, validation and routing errors
// share one response format; internal failures are logged and sanitized.
package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/oidcclient"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// Version identifies the API contract independently of the binary build version.
const Version = "1"

// Operator routes use their own authority. Worker routes are declared separately
// with their token confinement boundary.
const userRoutes = "/api/v1"

// Options supplies dependencies checked by New. Authentication supports an
// external provider; Secrets, SigningKeys and Registries form an optional set.
type Options struct {
	// ProfileRunList logs timings for GET /runs on a diagnostic instance.
	ProfileRunList bool
	// Guard authorizes operators; Signer validates job tokens.
	Guard  *access.Guard
	Signer *access.Signer
	// Authenticator optionally supplies an external identity provider. The server
	// normally uses Authentication for sessions and service-account access.
	Authenticator  Authenticator
	Authentication Authentication
	OIDC           *oidcclient.Client
	CLIAccess      CLIAccess
	// Roles resolves a caller's fresh permissions (builtin union custom role
	// grants) and manages custom roles. Required whenever Authentication is
	// set, since every authenticated request resolves permissions through it.
	Roles Roles
	// IAMBindings is the unified read/write surface over identity roles and
	// federation grants. Optional: nil disables the /iam/bindings routes.
	IAMBindings IAMBindings
	// Federations manages incoming external token issuers. Optional: nil disables
	// the /federations management routes. Authenticator verifies external tokens.
	Federations Federations
	// Workload issues outgoing workload identity tokens for job runs and
	// serves their discovery and JWKS documents. Optional: nil disables
	// those routes.
	Workload Workload
	// WorkloadKeys manages the RSA keys behind Workload. Optional: nil
	// disables the /workloadKeys management routes.
	WorkloadKeys WorkloadKeys
	// APIURL is the audience for service assertions and the browser origin.
	APIURL string

	Objects ObjectStore
	// Cache serves the job-scoped build/tool cache. Optional: nil disables the
	// /cache routes. Unlike Objects, it is never reached by operator routes.
	Cache    ResourceCache
	Corpus   Corpus
	Settings Settings
	Secrets  Secrets
	// Variables manages non-secret configuration values. Optional: nil
	// disables the /variables routes.
	Variables Variables
	// Registries manages image-pull credentials.
	Registries          Registries
	SigningKeys         SigningKeys
	Engine              Engine
	WorkflowDefinitions WorkflowDefinitions
	DefinitionsDrafts   DefinitionsDrafts
	Project             Project
	Logs                Logs
	Usage               Usage
	Reporting           Reporting
	// Elements reads and changes element records and entries. Optional: nil
	// disables the element routes other than the element list.
	Elements     Elements
	ModelPrices  ModelPrices
	Executions   Executions
	TriggerCalls TriggerCalls
	// Schedules serves live workflow schedule controls and history. Optional.
	Schedules           Schedules
	DefinitionsTriggers DefinitionsTriggers
	Health              Health
	// Selftest runs installation checks and reads their report.
	Selftest Selftest
	Jobs     Jobs
	// Workers serves worker binaries through an unauthenticated route.
	Workers Workers
	// CA serves this project's generated root certificate, when it has one.
	// Optional: an installation with https disabled, or one serving an
	// operator-supplied certificate, has no root of its own to distribute.
	CA CA

	// MaxArtifactBytes limits uploads and downloads in bytes and must be positive.
	MaxArtifactBytes int64
	// ArtifactLimit supplies the current positive limit when settings are dynamic.
	ArtifactLimit func() int64

	// ObjectMetadataLimit supplies how many bytes of labels one object may
	// carry. It is optional: left out, the built-in default applies, which is
	// what keeps the contract generator able to build a Server from empty
	// dependencies.
	ObjectMetadataLimit func() int64

	// Log receives panics and internal errors. Nil selects slog.Default.
	Log *slog.Logger
	// Now supplies the clock for token validation and draft presence. Nil
	// selects time.Now.
	Now func() time.Time
}

// Server contains the routes, authorization middleware and generated contract.
type Server struct {
	router   *chi.Mux
	api      huma.API
	opts     Options
	presence *draftPresence
	// Serializes configuration API writes with conditional syncs.
	configurationMu sync.Mutex
}

// New validates dependencies and constructs the API.
func New(o Options) (*Server, error) {
	if err := o.usable(); err != nil {
		return nil, err
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	installFormat()

	router := chi.NewMux()
	// Router-level recovery also covers mounted hook handlers and unmatched routes.
	router.Use(recovering(o.Log))
	router.Use(newPublicLimits(o.Now).middleware)
	// Replace chi's plain-text defaults with the common failure format.
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeFailure(w, failureOf(http.StatusNotFound,
			fmt.Sprintf("route not found: %s %s", r.Method, cutForMessage(r.URL.Path))))
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeFailure(w, failureOf(http.StatusMethodNotAllowed,
			fmt.Sprintf("method not allowed: %s %s", r.Method, cutForMessage(r.URL.Path))))
	})

	config := apiConfig()

	server := &Server{router: router, api: humachi.New(router, config), opts: o, presence: newDraftPresence()}
	server.mountUserAPI()
	server.mountWorkerAPI()
	if o.Secrets != nil && o.SigningKeys != nil && o.Registries != nil {
		server.mountVault()
	}
	if o.Authentication != nil {
		server.mountAuthentication()
		server.mountCLIAccess()
	}
	if o.IAMBindings != nil {
		server.mountIAMBindings()
	}
	if o.Federations != nil {
		server.mountFederations()
	}
	if o.Workload != nil {
		server.mountWorkload()
	}
	return server, nil
}

// usable catches missing dependencies at startup instead of on the first request.
func (o Options) usable() error {
	if o.Authentication != nil && o.Roles == nil {
		return fmt.Errorf("Roles must be provided with Authentication")
	}
	// The vault routes share one authorization group and are mounted together.
	if (o.Secrets == nil) != (o.SigningKeys == nil) || (o.Secrets == nil) != (o.Registries == nil) {
		return fmt.Errorf("Secrets, SigningKeys and Registries must be provided together")
	}
	for _, dependency := range []struct {
		name string
		set  bool
	}{
		{"Guard", o.Guard != nil},
		{"Signer", o.Signer != nil},
		{"Authenticator or Authentication", o.Authenticator != nil || o.Authentication != nil},
		{"Engine", o.Engine != nil},
		{"Settings", o.Settings != nil},
		{"Corpus", o.Corpus != nil},
		{"WorkflowDefinitions", o.WorkflowDefinitions != nil},
		{"DefinitionsDrafts", o.DefinitionsDrafts != nil},
		{"Project", o.Project != nil},
		{"Logs", o.Logs != nil},
		{"Usage", o.Usage != nil},
		{"TriggerCalls", o.TriggerCalls != nil},
		{"DefinitionsTriggers", o.DefinitionsTriggers != nil},
		{"Health", o.Health != nil},
		{"Selftest", o.Selftest != nil},
		{"Jobs", o.Jobs != nil},
		{"Workers", o.Workers != nil},
	} {
		if !dependency.set {
			return fmt.Errorf("field %s: required dependency is missing", dependency.name)
		}
	}
	if o.ArtifactLimit == nil && o.MaxArtifactBytes <= 0 {
		return fmt.Errorf("field MaxArtifactBytes: want a positive artifact size limit, got %d", o.MaxArtifactBytes)
	}
	return nil
}

func (s *Server) artifactLimit() int64 {
	if s.opts.ArtifactLimit != nil {
		return s.opts.ArtifactLimit()
	}
	return s.opts.MaxArtifactBytes
}

// defaultObjectMetadataBytes is the label budget a Server built without live
// settings applies: the same 8 KiB the configuration defaults to.
const defaultObjectMetadataBytes = 8 << 10

func (s *Server) objectMetadataLimit() int64 {
	if s.opts.ObjectMetadataLimit != nil {
		return s.opts.ObjectMetadataLimit()
	}
	return defaultObjectMetadataBytes
}

// ServeHTTP answers one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.opts.ProfileRunList && r.Method == http.MethodGet && r.URL.Path == userRoutes+"/runs" {
		s.serveProfiledRunList(w, r)
		return
	}
	s.router.ServeHTTP(w, r)
}

// Mount adds an external handler, such as project-defined hooks, under router
// recovery but outside API authorization guards. The handler must apply its own
// authentication; hook proofs authenticate request bytes rather than API credentials.
func (s *Server) Mount(pattern string, handler http.Handler) {
	s.router.Mount(pattern, handler)
}

// OpenAPI returns the route declarations as JSON for local development tools.
func (s *Server) OpenAPI() ([]byte, error) {
	return s.api.OpenAPI().MarshalJSON()
}

// permissionKey stores the permission on operation metadata so authorization is
// declared alongside the route and read by shared middleware.
const permissionKey = "ordos.permission"

// mount registers a protected operator route with its required permission.
func mount[I, O any](to huma.API, want access.Permission, op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[permissionKey] = want
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	op.Extensions["x-ordos-permission"] = want
	op.Errors = append(op.Errors, http.StatusForbidden)
	huma.Register(to, op, handle)
}

// mountAuthenticated requires operator authentication without a specific permission.
func mountAuthenticated[I, O any](to huma.API, op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	op.Errors = append(op.Errors, http.StatusForbidden)
	huma.Register(to, op, handle)
}

// mountOpen registers unauthenticated health and worker-download routes outside
// domain guards. Monitors need no role, and containers fetch the public worker
// binary before they can use it to make authenticated requests.
func mountOpen[I, O any](to huma.API, op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	op.Security = []map[string][]string{}
	huma.Register(to, op, handle)
}

// schemaName adds Knowledge, Memory or Compute to schema names to avoid
// collisions and ambiguous names such as Resources or Policy. The type string
// identifies generic arguments, including knowledge.ListItem in corpus.Page.
func schemaName(t reflect.Type, hint string) string {
	name := huma.DefaultSchemaNamer(t, hint)
	identity := t.PkgPath() + " " + t.String()
	for _, family := range []struct{ path, prefix string }{
		{"internal/knowledge", "Knowledge"},
		{"internal/memories", "Memory"},
		{"internal/compute", "Compute"},
	} {
		if strings.Contains(identity, family.path) && !strings.HasPrefix(name, family.prefix) {
			return family.prefix + name
		}
	}
	return name
}

func apiConfig() huma.Config {
	config := huma.DefaultConfig("ordos", Version)
	config.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", schemaName)
	config.Components.Schemas.RegisterTypeAlias(reflect.TypeFor[definitions.Prompt](), reflect.TypeFor[Prompt]())
	config.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"operatorToken": {
			Type: "http", Scheme: "bearer",
			Description: "CLI or service-account access token, or a token from a configured federation. Roles must grant x-ordos-permission. Job tokens are not accepted.",
		},
		"sessionCookie": {Type: "apiKey", In: "cookie", Name: sessionCookie, Description: "Host-only Secure HttpOnly browser session cookie."},
		"csrfToken":     {Type: "apiKey", In: "header", Name: "X-CSRF-Token", Description: "Session CSRF token returned by login or auth/me. Session mutations also require the configured Origin."},
		"jobToken": {
			Type: "http", Scheme: "bearer",
			Description: "Job token issued for one execution. The jobRun path parameter must match that execution; resource access also requires the captured job definition's grants and an eligible attempt state. Operator tokens are not accepted.",
		},
	}
	// OpenAPI and schema documents are not served over HTTP.
	config.OpenAPIPath = ""
	config.SchemasPath = ""
	config.DocsPath = ""
	// Disable automatic $schema injection to keep Huma-generated errors and
	// explicitly written failures in the same declared format.
	config.CreateHooks = nil
	// Reject unknown filters rather than returning unexpectedly broad results.
	config.RejectUnknownQueryParameters = true

	return config
}
