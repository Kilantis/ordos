package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"github.com/danielgtaylor/huma/v2"
)

type indexStatusInput struct {
	Request string `query:"request" maxLength:"64"`
}

type indexStatusOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.IndexOverview
}

// knowledgeIndexStatus reports the knowledge index status.
// Memories use a separate index, served by memoryIndexStatus.
func (s *Server) knowledgeIndexStatus(ctx context.Context, in *indexStatusInput) (*indexStatusOutput, error) {
	status, err := knowledgeSession(ctx).Service.IndexOverview(ctx, in.Request)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &indexStatusOutput{CacheControl: "no-store", Body: status}, nil
}

func (s *Server) memoryIndexStatus(ctx context.Context, in *indexStatusInput) (*indexStatusOutput, error) {
	status, err := memorySession(ctx).Service.IndexOverview(ctx, in.Request)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &indexStatusOutput{CacheControl: "no-store", Body: status}, nil
}

// mountKnowledgeMaintenance adds operator routes for index status and the
// mutation journal. Both cover all scopes.
func (s *Server) mountKnowledgeMaintenance(group huma.API) {
	mw := huma.Middlewares{s.knowledgeOperatorRequest}
	mount(group, access.IndexesKnowledgeGet, huma.Operation{
		OperationID: "knowledge-index-status", Summary: "Whole-system indexing status for knowledge entries",
		Method: http.MethodGet, Path: "/indexes/knowledge", Errors: refusals, Middlewares: mw,
	}, s.knowledgeIndexStatus)
	mount(group, access.AuditsKnowledgeGet, huma.Operation{
		OperationID: "audit-knowledge", Summary: "Knowledge entry mutation journal",
		Method: http.MethodGet, Path: "/audits/knowledge", Errors: refusals, Middlewares: mw,
	}, s.auditKnowledge)
}

// mountMemoryMaintenance mounts the memory family's equivalents.
func (s *Server) mountMemoryMaintenance(group huma.API) {
	mw := huma.Middlewares{s.memoryOperatorRequest}
	mount(group, access.IndexesMemoriesGet, huma.Operation{
		OperationID: "memories-index-status", Summary: "Whole-system indexing status for memories",
		Method: http.MethodGet, Path: "/indexes/memories", Errors: refusals, Middlewares: mw,
	}, s.memoryIndexStatus)
	mount(group, access.AuditsMemoriesGet, huma.Operation{
		OperationID: "audit-memories", Summary: "Memory mutation journal",
		Method: http.MethodGet, Path: "/audits/memories", Errors: refusals, Middlewares: mw,
	}, s.auditMemories)
}
