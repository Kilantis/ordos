package api

import (
	"context"
	"testing"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
)

type changingKnowledgeStore struct{ knowledge.Store }

func (changingKnowledgeStore) Lookup(context.Context, knowledge.Identity) (knowledge.Entry, error) {
	return knowledge.Entry{ID: "entry", Revision: 1, State: corpus.Active}, nil
}
func (changingKnowledgeStore) Get(context.Context, string) (knowledge.Entry, error) {
	return knowledge.Entry{ID: "entry", Revision: 2, State: corpus.Active}, nil
}
func (changingKnowledgeStore) ReadContent(_ context.Context, _ string, revision, _ int64, _ int, _ bool) (knowledge.ContentPage, error) {
	if revision != 0 && revision != 2 {
		return knowledge.ContentPage{}, corpus.ErrConflict
	}
	return knowledge.ContentPage{ID: "entry", Revision: 2, Content: "new text"}, nil
}

func TestKnowledgeGetRejectsConcurrentReplacement(t *testing.T) {
	service := knowledge.NewService(changingKnowledgeStore{}, knowledge.Access{Operator: &knowledge.OperatorRights{Read: true}}, nil)
	ctx := context.WithValue(t.Context(), knowledgeSessionKey{}, KnowledgeSession{Service: service, Limits: configuration.TextLimits{ContentPageKiB: 1}})
	for _, revision := range []int64{0, 2} {
		_, err := (&Server{}).knowledgeGet(ctx, knowledge.Identity{}, revision, 0, 1024)
		failure, ok := err.(*Failure)
		if !ok || failure.ErrorCode != RevisionConflict {
			t.Fatalf("revision %d: %v; want revision conflict", revision, err)
		}
	}
}

type changingMemoryStore struct{ memories.Store }

func (changingMemoryStore) Lookup(context.Context, memories.Identity) (memories.Memory, error) {
	return memories.Memory{ID: "entry", Revision: 1, State: corpus.Active}, nil
}
func (changingMemoryStore) Get(context.Context, string) (memories.Memory, error) {
	return memories.Memory{ID: "entry", Revision: 2, State: corpus.Active}, nil
}
func (changingMemoryStore) ReadContent(_ context.Context, _ string, revision, _ int64, _ int, _ bool) (memories.ContentPage, error) {
	if revision != 0 && revision != 2 {
		return memories.ContentPage{}, corpus.ErrConflict
	}
	return memories.ContentPage{ID: "entry", Revision: 2, Content: "new text"}, nil
}

func TestMemoryGetRejectsConcurrentReplacement(t *testing.T) {
	service := memories.NewService(changingMemoryStore{}, memories.Access{Operator: &memories.OperatorRights{Read: true}}, nil)
	ctx := context.WithValue(t.Context(), memorySessionKey{}, MemorySession{Service: service, Limits: configuration.TextLimits{ContentPageKiB: 1}})
	for _, revision := range []int64{0, 2} {
		_, err := (&Server{}).memoryGet(ctx, memories.Identity{}, revision, 0, 1024)
		failure, ok := err.(*Failure)
		if !ok || failure.ErrorCode != RevisionConflict {
			t.Fatalf("revision %d: %v; want revision conflict", revision, err)
		}
	}
}
