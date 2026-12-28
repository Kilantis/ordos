// Package api serves ordos's operator and worker HTTP APIs and generates OpenAPI
// from their route and type declarations. The standard API and the context of a job
// have separate guards. Handler, validation and routing errors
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
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/layers"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// Version identifies the API contract independently of the binary build version.
const Version = "1"

// The standard API is under userRoutes, where each route has a permission. The
// context of a job is under workerRoutes, where its token gives the access the
// job declares.
const (
	userRoutes   = "/api/v1"
	workerRoutes = "/api/v1/jobRuns"
)

// Options supplies dependencies checked by New. Authentication supports an
// external provider; Secrets, SigningKeys and Registries form an optional set.
type Options struct {
	// Guard authorizes operators; Signer validates job tokens.
	Guard  *access.Guard
	Signer *access.Signer
	// Authenticator optionally supplies an external identity provider. The server
	// normally uses Authentication for sessions and service-account access.
	Authenticator  Authenticator
	Authentication Authentication
	CLIAccess      CLIAccess
	// Roles manages custom roles and resolves assignments for authenticators
	// that do not return grants. Required with Authentication.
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

	// Files opens the sets of files. Optional: nil disables their routes, and
	// those of the runs' inputs and outputs.
	Files Files
	// Cache serves the job-scoped build/tool cache. Optional: nil disables the
	// /cache routes, which only jobs reach.
	Cache  ResourceCache
	Corpus Corpus
	// Layers lists the elements that changed memory or files.
	Layers *layers.Store
	// Audit keeps the requests of authenticated callers. Optional: nil records
	// nothing and disables the /audit route.
	Audit Audit
	// Conversations keeps what the agents of the jobs said. Optional: nil
	// disables the /conversations routes and refuses those workers send.
	Conversations Conversations
	// Activity is the journal of the calls the runs' jobs make.
	Activity *activity.Store
	Settings Settings
	// Lifecycle previews rules. Optional: nil does not mount the preview.
	Lifecycle Lifecycle
	Secrets   Secrets
	// Parameters manages non-secret configuration values. Optional: nil
	// disables the /parameters routes.
	Parameters Parameters
	// CredentialUses tells which parameters and secrets the definitions and the
	// unfinished runs use. Optional.
	CredentialUses configfiles.Uses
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
	Elements            Elements
	ModelPrices         ModelPrices
	Executions          Executions
	TriggerCalls        TriggerCalls
	DefinitionsTriggers DefinitionsTriggers
	Health              Health
	// Selftest runs installation checks and reads their report.
	Selftest Selftest
	Jobs     Jobs
	// Trials runs drafts. Without it, the API has no trial routes.
	Trials Trials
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

	// FileLabelsLimit supplies how many bytes the labels of one file may take.
	// Nil selects 8 KiB, the default of the setting.
	FileLabelsLimit func() int64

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
		{"Layers", o.Layers != nil},
		{"Activity", o.Activity != nil},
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

func (s *Server) fileLabelsLimit() int64 {
	if s.opts.FileLabelsLimit != nil {
		return s.opts.FileLabelsLimit()
	}
	return 8 << 10
}

// ServeHTTP answers one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

// mount registers an operator route whose permission must be held without a
// condition.
func mount[I, O any](to huma.API, want access.Permission, op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	mountReaching(to, want, func(*I) (access.Condition, error) { return access.Condition{}, nil }, op, handle)
}

// mountReaching registers an operator route whose permission may be held under
// a condition. reach describes what a request touches, which one of the caller's
// roles must cover.
func mountReaching[I, O any](to huma.API, want access.Permission, reach func(*I) (access.Condition, error), op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	mountHolding(to, want, op, func(ctx context.Context, in *I) (*O, error) {
		touched, err := reach(in)
		if err != nil {
			return nil, err
		}
		if err := allow(ctx, want, touched); err != nil {
			return nil, err
		}
		return handle(ctx, in)
	})
}

// mountHolding registers an operator route the guard opens to callers holding
// the permission on some resource. handle must refuse those whose roles do not
// cover what the request reaches.
func mountHolding[I, O any](to huma.API, want access.Permission, op huma.Operation, handle func(ctx context.Context, in *I) (*O, error)) {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[permissionKey] = want
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	op.Extensions["x-ordos-permission"] = want
	if trial := want.ForTrial(); trial != want && strings.Contains(op.Path, "{run}") {
		op.Extensions["x-ordos-trial-permission"] = trial
	}
	op.Errors = append(op.Errors, http.StatusForbidden)
	huma.Register(to, op, handle)
}

// allow refuses a request that reaches more than its caller's roles grant.
func allow(ctx context.Context, want access.Permission, reach access.Condition) error {
	caller, _ := CallerOf(ctx)
	if ctx.Value(trialKey) != nil {
		want = want.ForTrial()
	}
	if err := caller.Allow(want, reach); err != nil {
		return translateAccessError(err)
	}
	return nil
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

// schemaName adds a family to schema names that would collide or be ambiguous,
// such as Resources or Entry.
func schemaName(t reflect.Type, hint string) string {
	named := t
	if named.Kind() == reflect.Pointer {
		named = named.Elem()
	}
	if name, ok := entrySchemaNames[named]; ok {
		return name
	}
	name := huma.DefaultSchemaNamer(t, hint)
	identity := t.PkgPath() + " " + t.String()
	for _, family := range []struct{ path, prefix string }{
		{"internal/compute", "Compute"},
		{"internal/audit", "Audit"},
		{"internal/lifecycle", "Lifecycle"},
		{"internal/conversations", "Conversation"},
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
	config.Components.Schemas.RegisterTypeAlias(reflect.TypeFor[definitions.Variable](), reflect.TypeFor[VersionVariable]())
	config.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"operatorToken": {
			Type: "http", Scheme: "bearer",
			Description: "CLI or service-account access token, or a token from a configured federation. Roles must grant x-ordos-permission, or x-ordos-trial-permission when the run is a trial. A running job sends its job token: it holds the roles its definition declares, and its run's activity records its requests.",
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
