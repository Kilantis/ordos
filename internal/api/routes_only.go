package api

import (
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// routesOnlyServer registers every route group without opening backends.
// Non-nil ports enable optional route groups; no handler is executed.
func routesOnlyServer() *Server {
	installFormat()
	router := chi.NewMux()
	server := &Server{router: router, api: humachi.New(router, apiConfig())}
	access := &struct {
		Authentication
		CLIAccess
	}{}
	server.opts.Authentication = access
	server.opts.CLIAccess = access
	server.opts.Roles = &struct{ Roles }{}
	server.opts.IAMBindings = &struct{ IAMBindings }{}
	server.opts.Federations = &struct{ Federations }{}
	server.opts.Workload = &struct{ Workload }{}
	server.opts.WorkloadKeys = &struct{ WorkloadKeys }{}
	server.opts.Trials = &struct{ Trials }{}
	server.opts.Files = &struct{ Files }{}
	server.opts.Cache = &struct{ ResourceCache }{}
	server.opts.Corpus = &struct{ Corpus }{}
	server.opts.Reporting = &struct{ Reporting }{}
	server.opts.Elements = &struct{ Elements }{}
	server.opts.ModelPrices = &struct{ ModelPrices }{}
	server.opts.Executions = &struct{ Executions }{}
	server.opts.Conversations = &struct{ Conversations }{}
	server.opts.Audit = &struct{ Audit }{}
	server.opts.Lifecycle = &struct{ Lifecycle }{}
	server.opts.Parameters = &struct{ Parameters }{}
	server.mountUserAPI()
	server.mountWorkerAPI()
	server.mountVault()
	server.mountAuthentication()
	server.mountCLIAccess()
	server.mountIAMBindings()
	server.mountFederations()
	server.mountWorkload()
	return server
}
