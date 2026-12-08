//go:build integration

package store_test

import (
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func TestIndexQueueCoalescingAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	var interrupted corpus.IndexBatch
	t.Run("publish", func(t *testing.T) {
		s := open(t, path)
		ctx := t.Context()
		if _, err := s.ResetIndex(ctx, "test-epoch", "test-model"); err != nil {
			t.Fatal(err)
		}
		d := create(t, s, identity("indexed"), publication("indexed", "first content"))
		work, err := s.IndexWork(ctx, 2)
		if err != nil || len(work) != 1 || work[0].Hash == "" {
			t.Fatalf("queue: %v %v", work, err)
		}
		batch, err := s.PrepareIndex(ctx, []corpus.IndexPlan{{Work: work[0], Chunks: []corpus.Chunk{{Span: corpus.Span{End: int64(len(work[0].Text))}}}}})
		if err != nil {
			t.Fatal(err)
		}
		changed, err := s.Replace(ctx, d.ID, d.Revision, publication("indexed", "replacement"), "job")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteIndex(ctx, batch, nil); err != nil {
			t.Fatal(err)
		}
		work, err = s.IndexWork(ctx, 2)
		if err != nil || len(work) != 1 || work[0].Revision != changed.Entry.Revision || work[0].IndexedHash == work[0].Hash {
			t.Fatalf("stale completion acknowledged newer content: %v %v", work, err)
		}
		next, err := s.PrepareIndex(ctx, []corpus.IndexPlan{{Work: work[0], Chunks: []corpus.Chunk{{Span: corpus.Span{End: int64(len(work[0].Text))}}}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(next.Entries[0].OldIDs) != 1 || next.Entries[0].Points[0].ID <= batch.Entries[0].Points[0].ID {
			t.Fatal("lost old point ID or reused a technical ID")
		}
		metadata := publication("indexed", "replacement")
		metadata.Source.URL = "https://example.test/source"
		changed, err = s.Replace(ctx, d.ID, changed.Entry.Revision, metadata, "job")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteIndex(ctx, next, nil); err != nil {
			t.Fatal(err)
		}
		work, err = s.IndexWork(ctx, 2)
		if err != nil || len(work) != 1 || work[0].Hash != work[0].IndexedHash {
			t.Fatalf("metadata-only change lost reusable vectors: %v %v", work, err)
		}
		reuse, err := s.PrepareIndex(ctx, []corpus.IndexPlan{{Work: work[0], Reuse: true}})
		if err != nil || len(reuse.Entries) != 1 || reuse.Entries[0].Points[0].ID != next.Entries[0].Points[0].ID {
			t.Fatalf("payload update replaced points: %v %v", reuse, err)
		}
		request, err := s.Reindex(ctx, d.ID, changed.Entry.Revision)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteIndex(ctx, reuse, nil); err != nil {
			t.Fatal(err)
		}
		work, err = s.IndexWork(ctx, 1)
		if err != nil || len(work) != 1 || !work[0].Force || work[0].Request != request {
			t.Fatalf("in-flight completion lost explicit reindex: %v %v", work, err)
		}
		forced, err := s.PrepareIndex(ctx, []corpus.IndexPlan{{Work: work[0], Chunks: []corpus.Chunk{{Span: corpus.Span{End: int64(len(work[0].Text))}}}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteIndex(ctx, forced, nil); err != nil {
			t.Fatal(err)
		}

		noChange, err := s.Replace(ctx, d.ID, changed.Entry.Revision, metadata, "job")
		if err != nil || noChange.Changed {
			t.Fatalf("identical publication: %v %v", noChange, err)
		}
		work, err = s.IndexWork(ctx, 2)
		if err != nil || len(work) != 0 {
			t.Fatalf("no-op queued new indexing: %v %v", work, err)
		}
		apply(t, s, changed.Entry, knowledge.Exclude)
		work, err = s.IndexWork(ctx, 2)
		if err != nil || len(work) != 1 || work[0].State != corpus.Excluded || work[0].Text != "" {
			t.Fatalf("excluded cleanup loaded body: %v %v", work, err)
		}
		interrupted, err = s.PrepareIndex(ctx, []corpus.IndexPlan{{Work: work[0]}})
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("reopen", func(t *testing.T) {
		s := open(t, path)
		ctx := t.Context()
		ids, err := s.PendingPoints(ctx, interrupted.ID)
		if err != nil || len(ids) != 1 || ids[0] != interrupted.Entries[0].OldIDs[0] {
			t.Fatalf("lost cleanup IDs after reopen: %v %v", ids, err)
		}
		if err := s.RecoverIndex(ctx, interrupted.ID); err != nil {
			t.Fatal(err)
		}
		state, err := s.IndexSnapshot(ctx)
		if err != nil || state.PendingBatch != "" || state.LastBatch != interrupted.ID {
			t.Fatalf("recovery checkpoint: %v %v", state, err)
		}
		work, err := s.IndexWork(ctx, 1)
		if err != nil || len(work) != 1 || work[0].State != corpus.Excluded || work[0].IndexedRevision != 0 {
			t.Fatalf("recovery changed knowledge entry state or retained deleted vectors: %v %v", work, err)
		}
	})
}
