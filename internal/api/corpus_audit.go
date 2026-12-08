package api

import (
	"context"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
)

type knowledgeAuditInput struct {
	Entry  string `query:"entry"`
	Limit  int    `query:"limit" minimum:"1"`
	Cursor string `query:"cursor"`
}

type knowledgeAuditOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.Page[knowledge.Mutation]
}

// auditKnowledge reads the knowledge entry mutation journal (audits.knowledge.get).
// Memories keep their own journal, read by auditMemories.
func (s *Server) auditKnowledge(ctx context.Context, in *knowledgeAuditInput) (*knowledgeAuditOutput, error) {
	session := knowledgeSession(ctx)
	if in.Limit == 0 {
		in.Limit = min(50, session.Limits.ListItems)
	}
	query := knowledge.JournalQuery{Entry: in.Entry, Limit: in.Limit}
	binding := corpusCursor(query)
	var err error
	query.Cursor, err = decodeCursor(in.Cursor, binding)
	if err != nil {
		return nil, err
	}
	page, err := session.Service.Journal(ctx, query)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	if page.Items == nil {
		page.Items = []knowledge.Mutation{}
	}
	page.Next = encodeCursor(binding, page.Next)
	return &knowledgeAuditOutput{CacheControl: "no-store", Body: page}, nil
}

type memoryAuditInput struct {
	Memory string `query:"memory"`
	Limit  int    `query:"limit" minimum:"1"`
	Cursor string `query:"cursor"`
}

type memoryAuditOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.Page[memories.Mutation]
}

// auditMemories reads the memory mutation journal (audits.memories.get).
func (s *Server) auditMemories(ctx context.Context, in *memoryAuditInput) (*memoryAuditOutput, error) {
	session := memorySession(ctx)
	if in.Limit == 0 {
		in.Limit = min(50, session.Limits.ListItems)
	}
	query := memories.JournalQuery{Memory: in.Memory, Limit: in.Limit}
	binding := corpusCursor(query)
	var err error
	query.Cursor, err = decodeCursor(in.Cursor, binding)
	if err != nil {
		return nil, err
	}
	page, err := session.Service.Journal(ctx, query)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	if page.Items == nil {
		page.Items = []memories.Mutation{}
	}
	page.Next = encodeCursor(binding, page.Next)
	return &memoryAuditOutput{CacheControl: "no-store", Body: page}, nil
}
