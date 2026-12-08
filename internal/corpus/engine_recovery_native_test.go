//go:build integration && native

package corpus_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/edge"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/memories/store"
)

type recoveryModel struct{}

func (recoveryModel) Tokenize(_ context.Context, text string) (corpus.Tokens, error) {
	return corpus.Tokens{Count: utf8.RuneCountInString(text) + 2}, nil
}
func (recoveryModel) Embed(context.Context, string, bool) ([]float32, error) {
	return []float32{1, 0, 0}, nil
}
func (recoveryModel) Close() error { return nil }

type crashStore struct {
	corpus.IndexStore
	stage string
}

func (s crashStore) PrepareIndex(ctx context.Context, plans []corpus.IndexPlan) (corpus.IndexBatch, error) {
	batch, err := s.IndexStore.PrepareIndex(ctx, plans)
	if err == nil && s.stage == "prepare" {
		crashProcess()
	}
	return batch, err
}
func (s crashStore) CompleteIndex(ctx context.Context, batch corpus.IndexBatch, failures []corpus.IndexFailure) error {
	err := s.IndexStore.CompleteIndex(ctx, batch, failures)
	if err == nil && s.stage == "ack" {
		crashProcess()
	}
	return err
}

type crashIndex struct {
	corpus.Index
	stage string
}

func (i crashIndex) Upsert(ctx context.Context, points []corpus.Point) error {
	err := i.Index.Upsert(ctx, points)
	if err == nil && i.stage == "upsert" {
		crashProcess()
	}
	return err
}
func (i crashIndex) Flush() error {
	err := i.Index.Flush()
	if err == nil && i.stage == "flush" {
		crashProcess()
	}
	return err
}
func crashProcess() { _ = syscall.Kill(os.Getpid(), syscall.SIGKILL); panic("SIGKILL returned") }

func recoveryRecords(t *testing.T, directory string) (*store.Store, func()) {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(directory, "corpus.db")})
	if err != nil {
		t.Fatal(err)
	}
	close := func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	}
	name, schema, err := store.Schema("test_")
	if err == nil {
		err = database.Migrate(t.Context(), name, schema)
	}
	if err != nil {
		close()
		t.Fatal(err)
	}
	records, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		close()
		t.Fatal(err)
	}
	return records, close
}

func recoveryEngine(t *testing.T, directory string, records *store.Store, stage string) *corpus.Engine {
	t.Helper()
	engine, err := corpus.NewEngine(t.Context(), crashStore{IndexStore: records, stage: stage}, corpus.EngineOptions{
		Path: filepath.Join(directory, "index"), Fingerprint: "recovery-test-v1", Model: "test",
		Limits:           corpus.ModelLimits{Tokens: 512, InputBytes: 16384, PassagePrefix: "passage: "},
		SupportsLanguage: func(string) bool { return true }, Concurrency: func() int { return 1 },
		OpenEmbedder: func() (corpus.Embedder, error) { return recoveryModel{}, nil },
		OpenIndex: func(path string) (corpus.Index, error) {
			index, err := edge.Open(path, 3, 1)
			if err != nil {
				return nil, err
			}
			return crashIndex{Index: index, stage: stage}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestIndexCrashChild(t *testing.T) {
	directory := os.Getenv("ORDOS_TEST_INDEX_CRASH_DIRECTORY")
	if directory == "" {
		t.Skip("subprocess only")
	}
	records, close := recoveryRecords(t, directory)
	defer close()
	doc, err := records.Lookup(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "recovery"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = records.Replace(t.Context(), doc.ID, doc.Revision, memories.Publication{Metadata: doc.Metadata, Text: "replacement content"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	engine := recoveryEngine(t, directory, records, os.Getenv("ORDOS_TEST_INDEX_CRASH_STAGE"))
	defer engine.Close()
	await(t, func() bool {
		status, err := records.IndexStatus(t.Context(), doc.ID)
		return err == nil && status.State == "ready"
	})
	t.Fatal("expected indexing crash did not happen")
}

func TestIndexCrashAndSQLiteRestore(t *testing.T) {
	for _, stage := range []string{"prepare", "upsert", "flush", "ack", "restore"} {
		t.Run(stage, func(t *testing.T) {
			directory := t.TempDir()
			records, close := recoveryRecords(t, directory)
			doc, err := records.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "recovery"}, memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain", Language: "en"}, Text: "original content"}, "test")
			if err != nil {
				close()
				t.Fatal(err)
			}
			engine := recoveryEngine(t, directory, records, "")
			await(t, func() bool { return engine.Status().Ready })
			baseline, err := records.IndexSnapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.Close(); err != nil {
				t.Fatal(err)
			}
			close()
			backup, err := os.ReadFile(filepath.Join(directory, "corpus.db"))
			if err != nil {
				t.Fatal(err)
			}
			childStage := stage
			if stage == "restore" {
				childStage = "upsert"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIndexCrashChild$")
			child.Env = append(os.Environ(), "ORDOS_TEST_INDEX_CRASH_DIRECTORY="+directory, "ORDOS_TEST_INDEX_CRASH_STAGE="+childStage)
			output, err := child.CombinedOutput()
			var exit *exec.ExitError
			if ctx.Err() != nil || !errors.As(err, &exit) || exit.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("crash child: %v\n%s", err, output)
			}
			if stage == "restore" {
				for _, suffix := range []string{"-wal", "-shm"} {
					if err := os.Remove(filepath.Join(directory, "corpus.db") + suffix); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(directory, "corpus.db"), backup, 0600); err != nil {
					t.Fatal(err)
				}
			}
			records, close = recoveryRecords(t, directory)
			defer close()
			engine = recoveryEngine(t, directory, records, "")
			defer engine.Close()
			await(t, func() bool {
				status, err := records.IndexStatus(t.Context(), doc.ID)
				return err == nil && status.State == "ready" && engine.Status().Ready
			})
			recovered, err := records.IndexSnapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if (recovered.Epoch != baseline.Epoch) != (stage == "restore") {
				t.Fatalf("wrong rebuild decision: before=%+v after=%+v", baseline, recovered)
			}
			content, err := records.ReadContent(t.Context(), doc.ID, 0, 0, 1024, true)
			expected := "replacement content"
			if stage == "restore" {
				expected = "original content"
			}
			if err != nil || content.Content != expected {
				t.Fatalf("SQLite authority: %v %v", content, err)
			}
			if err := engine.Close(); err != nil {
				t.Fatal(err)
			}
			index, err := edge.Open(filepath.Join(directory, "index", "edge"), 3, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			hits, err := index.Search(t.Context(), []float32{1, 0, 0}, corpus.Filter{{AllScopes: true}}, nil, nil, 20)
			if err != nil || len(hits) != 1 {
				t.Fatalf("orphan points after %s: %v %v", stage, hits, err)
			}
		})
	}
}

func TestModelLoadingFailureKeepsKnowledgePending(t *testing.T) {
	directory := t.TempDir()
	records, closeRecords := recoveryRecords(t, directory)
	defer closeRecords()
	doc, err := records.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "outage"}, memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain", Language: "en"}, Text: "content waiting for the model"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var indexOpens atomic.Int32
	retry := make(chan struct{})
	resume := make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(resume) }) }
	engine, err := corpus.NewEngine(t.Context(), records, corpus.EngineOptions{
		Path: filepath.Join(directory, "index"), Fingerprint: "outage-test", Model: "test",
		Limits:           corpus.ModelLimits{Tokens: 512, InputBytes: 16384, PassagePrefix: "passage: "},
		SupportsLanguage: func(string) bool { return true }, Concurrency: func() int { return 1 },
		OpenEmbedder: func() (corpus.Embedder, error) {
			if calls.Add(1) == 1 {
				return nil, errors.New("model temporarily unavailable")
			}
			close(retry)
			<-resume
			return recoveryModel{}, nil
		},
		OpenIndex: func(path string) (corpus.Index, error) {
			indexOpens.Add(1)
			return edge.Open(path, 3, 1)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	defer unblock()
	select {
	case <-retry:
	case <-time.After(10 * time.Second):
		t.Fatal("model loading was not retried")
	}
	status, err := records.IndexStatus(t.Context(), doc.ID)
	if err != nil || status.State != "pending" || status.Attempts != 0 || status.NextAttempt != nil {
		t.Fatalf("model outage consumed entry attempts: %+v, %v", status, err)
	}
	if indexOpens.Load() != 1 || engine.Status().Error != "embedding model unavailable" {
		t.Fatalf("model outage reopened the healthy index or hid its cause: opens=%d status=%+v", indexOpens.Load(), engine.Status())
	}
	unblock()
	await(t, func() bool {
		status, err := records.IndexStatus(t.Context(), doc.ID)
		return err == nil && status.State == "ready" && engine.Status().Ready
	})
}
