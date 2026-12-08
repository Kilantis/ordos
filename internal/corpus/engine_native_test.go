//go:build integration && native

package corpus_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/edge"
	"code.kilantis.com/ordos/internal/corpus/embedding"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/memories/store"
)

type countedEmbedder struct {
	corpus.Embedder
	calls *atomic.Int64
}

func (m countedEmbedder) Embed(ctx context.Context, text string, query bool) ([]float32, error) {
	if !query {
		m.calls.Add(1)
	}
	return m.Embedder.Embed(ctx, text, query)
}

func TestNativeKnowledgeEngine(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	database, err := db.Open(ctx, db.Settings{Path: filepath.Join(directory, "corpus.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := store.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, schema); err != nil {
		t.Fatal(err)
	}
	records, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := embedding.BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	var loads, calls atomic.Int64
	options := corpus.EngineOptions{
		Path: filepath.Join(directory, "index"), Model: manifest.Model, Fingerprint: manifest.Fingerprint,
		Limits:           corpus.ModelLimits{Tokens: embedding.MaxTokens, InputBytes: embedding.MaxInputBytes, Overlap: 32, PassagePrefix: "passage: "},
		SupportsLanguage: manifest.Supports, Concurrency: func() int { return 2 }, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		OpenIndex: func(path string) (corpus.Index, error) { return edge.Open(path, embedding.Dimensions, 2) },
		OpenEmbedder: func() (corpus.Embedder, error) {
			loads.Add(1)
			paths, _, err := embedding.Prepare(directory)
			if err != nil {
				return nil, err
			}
			model, err := embedding.Open(paths, 1, 256)
			if err != nil {
				return nil, err
			}
			return countedEmbedder{Embedder: model, calls: &calls}, nil
		},
	}
	engine, err := corpus.NewEngine(ctx, records, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	await(t, func() bool { return engine.Status().Ready })
	if loads.Load() != 0 {
		t.Fatal("empty project loaded the model")
	}
	own := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "own"}
	publication := memories.Publication{Metadata: memories.Metadata{Title: "Firewall", MediaType: "text/markdown", Language: "en"}, Text: "# Network\nThe firewall controls incoming and outgoing connections. é 中文"}
	doc, err := records.Create(ctx, memories.Identity{Scope: own, Key: "network"}, publication, "operator")
	if err != nil {
		t.Fatal(err)
	}
	_, err = records.Create(ctx, memories.Identity{Scope: corpus.Scope{Kind: corpus.RunScope, ID: "private"}, Key: "network"}, publication, "operator")
	if err != nil {
		t.Fatal(err)
	}
	await(t, func() bool {
		work, err := records.IndexWork(ctx, 2)
		return err == nil && len(work) == 0 && loads.Load() == 1
	})
	indexed, err := records.IndexStatus(ctx, doc.ID)
	if err != nil || indexed.State != "ready" {
		t.Fatalf("index status: %v %v", indexed, err)
	}
	before := calls.Load()
	// Language selects the analyzer and is a search facet; it is not part of
	// the embedded text, which is the title and the passage (engine.go's
	// EmbeddingText). Changing it must not cost an inference pass.
	publication.Language = "fr"
	changed, err := records.Replace(ctx, doc.ID, doc.Revision, publication, "operator")
	if err != nil {
		t.Fatal(err)
	}
	await(t, func() bool {
		status, err := records.IndexStatus(ctx, doc.ID)
		return err == nil && status.State == "ready" && status.IndexedRevision == changed.Memory.Revision
	})
	if calls.Load() != before {
		t.Fatal("metadata update recomputed embeddings")
	}
	service := memories.NewService(records, memories.Access{Actor: "job", Job: "attempt", RunID: "own-run", Element: own, Read: corpus.Filter{{Scope: own}}}, engine)
	for _, mode := range []string{"vector", "text", "hybrid"} {
		response, err := service.Search(ctx, memories.SearchQuery{Text: "firewall", Languages: []string{"FR"}, Limit: 5}, mode)
		if err != nil || len(response.Results) != 1 || response.Results[0].ID != doc.ID || response.IndexingPending != 0 {
			t.Fatalf("%s: %+v %v", mode, response, err)
		}
		match := response.Results[0]
		for _, excerpt := range match.Excerpts {
			if publication.Text[excerpt.Start:excerpt.End] != excerpt.Text {
				t.Fatal("excerpt offsets differ from original content")
			}
			page, err := service.ReadPassage(ctx, doc.ID, excerpt.Passage, match.Revision, 64<<10)
			if err != nil || page.Content != excerpt.Text {
				t.Fatalf("passage: %v %v", page, err)
			}
			if _, err := service.ReadPassage(ctx, doc.ID, excerpt.Passage, doc.Revision, 64<<10); !errors.Is(err, corpus.ErrConflict) {
				t.Fatalf("stale citation: %v", err)
			}
		}
	}
	operator := memories.NewService(records, memories.Access{Operator: &memories.OperatorRights{Read: true, List: true, Reindex: true}}, engine)
	request, err := operator.Reindex(ctx, doc.ID, changed.Memory.Revision)
	if err != nil || request == "" {
		t.Fatalf("reindex request: %q %v", request, err)
	}
	await(t, func() bool {
		status, err := records.IndexStatus(ctx, doc.ID)
		return err == nil && status.State == "ready" && calls.Load() > before
	})
	excluded, err := records.Apply(ctx, doc.ID, changed.Memory.Revision, memories.Exclude, "operator")
	if err != nil {
		t.Fatal(err)
	}
	response, err := service.Search(ctx, memories.SearchQuery{Text: "firewall", Limit: 5}, "hybrid")
	if err != nil || len(response.Results) != 0 {
		t.Fatalf("excluded entry returned: %+v %v", response, err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	options.Fingerprint += "-new-chunk-format"
	engine, err = corpus.NewEngine(ctx, records, options)
	if err != nil {
		t.Fatal(err)
	}
	await(t, func() bool { return engine.Status().Ready })
	retained, err := records.Get(ctx, doc.ID)
	if err != nil || retained.State != corpus.Excluded || retained.Revision != excluded.Memory.Revision {
		t.Fatalf("rebuild lost exclusion: %v %v", retained, err)
	}
	if loads.Load() != 2 {
		t.Fatalf("rebuild did not reopen the model once: %d", loads.Load())
	}
}

func await(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("entry engine did not reach expected state")
}
