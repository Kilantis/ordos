//go:build integration

package index_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/memories/store"
)

// topicModel embeds a text by the topics it names, so similarity is known.
type topicModel struct {
	embedded atomic.Int64
	fail     atomic.Bool
}

var topics = []string{"network", "database", "release"}

func (m *topicModel) Tokenize(_ context.Context, text string) (corpus.Tokens, error) {
	return corpus.Tokens{Count: len(strings.Fields(text))}, nil
}

func (m *topicModel) Embed(_ context.Context, text string, query bool) ([]float32, error) {
	if m.fail.Load() {
		return nil, errors.New("inference failed")
	}
	if !query {
		m.embedded.Add(1)
	}
	vector := make([]float32, len(topics)+1)
	vector[len(topics)] = 0.1
	for i, topic := range topics {
		vector[i] = float32(strings.Count(strings.ToLower(text), topic))
	}
	return vector, nil
}

func (m *topicModel) Close() error { return nil }

type fixture struct {
	t       *testing.T
	records *store.Store
	model   *topicModel
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := store.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	records, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, records: records, model: &topicModel{}}
}

func (f *fixture) options(fingerprint string) corpus.EngineOptions {
	return corpus.EngineOptions{
		Model: "topics", Fingerprint: fingerprint, ModelDirectory: f.t.TempDir(),
		Limits:           corpus.ModelLimits{Tokens: 8, InputBytes: 1024},
		SupportsLanguage: func(language string) bool { return language != "tlh" },
		Concurrency:      func() int { return 4 },
		OpenEmbedder:     func() (corpus.Embedder, error) { return f.model, nil },
	}
}

func (f *fixture) start(options corpus.EngineOptions) *corpus.Engine {
	f.t.Helper()
	engine, err := corpus.NewEngine(f.t.Context(), f.records.Index(), options)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { engine.Close() })
	return engine
}

func (f *fixture) create(key, text string) memories.Memory {
	f.t.Helper()
	memory, err := f.records.Create(f.t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: key}, publication(text), "test")
	if err != nil {
		f.t.Fatal(err)
	}
	return memory
}

func publication(text string) memories.Publication {
	return memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain", Language: "en"}, Text: text}
}

func (f *fixture) awaitState(id, state string) corpus.IndexStatus {
	f.t.Helper()
	var status corpus.IndexStatus
	await(f.t, func() (err error) {
		if status, err = f.records.IndexStatus(f.t.Context(), id); err == nil && status.State != state {
			err = errors.New("entry is " + status.State)
		}
		return err
	})
	return status
}

func await(t *testing.T, check func() error) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *fixture) search(engine *corpus.Engine, mode, text string, limit int) (memories.SearchResponse, error) {
	service := memories.NewService(f.records, memories.Access{Operator: &memories.OperatorRights{Read: true, List: true}}, engine)
	return service.Search(f.t.Context(), memories.SearchQuery{Text: text, Mode: mode, Limit: limit})
}

func keys(response memories.SearchResponse) string {
	var found []string
	for _, match := range response.Results {
		found = append(found, match.Key)
	}
	return strings.Join(found, " ")
}

func TestSearchModes(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	similar := f.create("similar", "Network network notes")
	mixed := f.create("mixed", "network and database")
	other := f.create("other", "release schedule")
	for _, memory := range []memories.Memory{similar, mixed, other} {
		f.awaitState(memory.ID, "ready")
	}
	for _, test := range []struct{ mode, text, want string }{
		{memories.TextSearch, "database", "mixed"},
		{memories.VectorSearch, "network", "similar mixed other"},
		{memories.HybridSearch, "network database", "mixed similar other"},
	} {
		response, err := f.search(engine, test.mode, test.text, 5)
		if err != nil || keys(response) != test.want || response.IndexingPending != 0 {
			t.Errorf("%s search for %q = %+v, %v; want %s", test.mode, test.text, response, err, test.want)
		}
	}
	if response, err := f.search(nil, memories.VectorSearch, "network", 5); !errors.Is(err, corpus.ErrIndexUnavailable) {
		t.Errorf("vector search without an engine: %+v %v", response, err)
	}
}

// A long entry must not use up the results other entries should have.
func TestSearchLimitCountsEntries(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	long := f.create("long", strings.Repeat("network ", 400))
	short := f.create("short", "network database")
	f.awaitState(long.ID, "ready")
	f.awaitState(short.ID, "ready")
	response, err := f.search(engine, memories.VectorSearch, "network", 2)
	if err != nil || keys(response) != "long short" {
		t.Fatalf("results: %+v %v", response, err)
	}
	excerpts := response.Results[0].Excerpts
	if len(excerpts) != 3 || excerpts[0].Span == excerpts[1].Span {
		t.Fatalf("a long entry cites its three best passages: %+v", excerpts)
	}
}

func TestEmbeddingsFollowTheText(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	memory := f.create("notes", "network")
	f.awaitState(memory.ID, "ready")
	embedded := f.model.embedded.Load()

	publication := publication("network")
	publication.Refs = []corpus.Reference{{ID: "42"}}
	replaced, err := f.records.Replace(t.Context(), memory.ID, 1, publication, "test")
	if err != nil {
		t.Fatal(err)
	}
	if status, err := f.records.IndexStatus(t.Context(), memory.ID); err != nil || status.State != "ready" {
		t.Fatalf("a change outside the text queued the entry: %+v %v", status, err)
	}
	excluded, err := f.records.Apply(t.Context(), memory.ID, replaced.Memory.Revision, memories.Exclude, "test")
	if err != nil {
		t.Fatal(err)
	}
	if response, err := f.search(engine, memories.VectorSearch, "network", 5); err != nil || len(response.Results) != 0 {
		t.Fatalf("excluded entry found: %+v %v", response, err)
	}
	included, err := f.records.Apply(t.Context(), memory.ID, excluded.Memory.Revision, memories.Include, "test")
	if err != nil {
		t.Fatal(err)
	}
	if response, err := f.search(engine, memories.VectorSearch, "network", 5); err != nil || len(response.Results) != 1 {
		t.Fatalf("included entry not found: %+v %v", response, err)
	}
	if f.model.embedded.Load() != embedded {
		t.Fatal("an unchanged text was embedded again")
	}
	if _, err := f.records.Apply(t.Context(), memory.ID, included.Memory.Revision, memories.Delete, "test"); err != nil {
		t.Fatal(err)
	}
	overview, err := f.records.IndexOverview(t.Context(), "")
	if err != nil || overview.Disk.IndexBytes != 0 || len(overview.Counts) != 1 || overview.Counts[0] != (corpus.IndexCount{State: "deleted", Entries: 1}) {
		t.Fatalf("a deleted entry kept embeddings: %+v %v", overview, err)
	}
}

func TestOvertakenResultIsIgnored(t *testing.T) {
	f := newFixture(t)
	memory := f.create("notes", "network")
	index := f.records.Index()
	if ready, err := index.IndexReady(t.Context(), "one"); ready || err != nil {
		t.Fatalf("index with work left: ready=%v %v", ready, err)
	}
	stale, err := index.IndexWork(t.Context(), "one", 1)
	if err != nil || len(stale) != 1 || stale[0].Text != "network" {
		t.Fatalf("work: %+v %v", stale, err)
	}
	if _, err := f.records.Replace(t.Context(), memory.ID, 1, publication("database"), "test"); err != nil {
		t.Fatal(err)
	}
	save := func(work corpus.IndexWork) {
		t.Helper()
		passage := corpus.EmbeddedPassage{Chunk: corpus.Chunk{Span: corpus.Span{End: int64(len(work.Text))}}, Vector: []float32{1}}
		if err := index.SaveIndex(t.Context(), corpus.IndexResult{Work: work, Passages: []corpus.EmbeddedPassage{passage}}); err != nil {
			t.Fatal(err)
		}
	}
	save(stale[0])
	work, err := index.IndexWork(t.Context(), "one", 1)
	if err != nil || len(work) != 1 || work[0].Text != "database" {
		t.Fatalf("a stale result completed newer work: %+v %v", work, err)
	}
	request, err := f.records.Reindex(t.Context(), memory.ID, 2)
	if err != nil || request == "" {
		t.Fatalf("reindex: %q %v", request, err)
	}
	save(work[0])
	if status, err := f.records.IndexStatus(t.Context(), memory.ID); err != nil || status.State != "pending" {
		t.Fatalf("an earlier result satisfied the reindex request: %+v %v", status, err)
	}
	if work, err = index.IndexWork(t.Context(), "one", 1); err != nil || len(work) != 1 {
		t.Fatalf("work: %+v %v", work, err)
	}
	save(work[0])
	overview, err := f.records.IndexOverview(t.Context(), request)
	if err != nil || overview.Request == nil || overview.Request.State != "ready" || overview.Request.Entry != memory.ID {
		t.Fatalf("request: %+v %v", overview, err)
	}
	if ready, err := index.IndexReady(t.Context(), "one"); !ready || err != nil {
		t.Fatalf("index without work left: ready=%v %v", ready, err)
	}
}

func TestAnotherModelRebuildsTheIndex(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	memory := f.create("notes", "network")
	f.awaitState(memory.ID, "ready")
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	embedded := f.model.embedded.Load()

	options := f.options("two")
	opened, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	options.OpenEmbedder = func() (corpus.Embedder, error) {
		close(opened)
		<-resume
		return f.model, nil
	}
	engine = f.start(options)
	<-opened
	if engine.Status().Ready {
		t.Fatal("the engine is ready before it rebuilt the index")
	}
	vector := &corpus.QueryVector{Values: make([]float32, len(topics)+1), Fingerprint: "one"}
	if _, err := f.records.Search(t.Context(), memories.SearchQuery{Filter: corpus.Filter{{AllScopes: true}}, Text: "network", Mode: memories.VectorSearch, Limit: 5}, vector); !errors.Is(err, corpus.ErrIndexUnavailable) {
		t.Fatalf("search compared embeddings of different models: %v", err)
	}
	release()
	await(t, func() error {
		if !engine.Status().Ready {
			return errors.New("engine is not ready")
		}
		return nil
	})
	if response, err := f.search(engine, memories.VectorSearch, "network", 5); err != nil || len(response.Results) != 1 || f.model.embedded.Load() == embedded {
		t.Fatalf("rebuilt index: %+v %v", response, err)
	}
}

func TestReindexEverything(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	memory := f.create("notes", "network")
	f.awaitState(memory.ID, "ready")
	embedded := f.model.embedded.Load()
	service := memories.NewService(f.records, memories.Access{Operator: &memories.OperatorRights{Read: true, List: true, Reindex: true}}, engine)
	request, err := service.Reindex(t.Context(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	await(t, func() error {
		overview, err := service.IndexOverview(t.Context(), request)
		if err == nil && (overview.Rebuilding || overview.Request.State != "ready" || f.model.embedded.Load() == embedded) {
			err = errors.New("index is still rebuilding")
		}
		return err
	})
}

func TestEmbeddingFailures(t *testing.T) {
	f := newFixture(t)
	f.model.fail.Store(true)
	engine := f.start(f.options("one"))
	memory := f.create("notes", "network")
	await(t, func() error {
		status, err := f.records.IndexStatus(t.Context(), memory.ID)
		if err == nil && (status.State != "pending" || status.Attempts == 0 || status.NextAttempt == nil) {
			err = errors.New("the failed attempt was not recorded")
		}
		return err
	})
	if status := engine.Status(); status.Ready || status.Error == "" {
		t.Fatalf("inference failures are not reported: %+v", status)
	}
	f.model.fail.Store(false)
	f.awaitState(memory.ID, "ready")
	if status := engine.Status(); status.Error != "" {
		t.Fatalf("a recovered model still reports an error: %+v", status)
	}

	unsupported := publication("network")
	unsupported.Language = "tlh"
	replaced, err := f.records.Replace(t.Context(), memory.ID, 1, unsupported, "test")
	if err != nil {
		t.Fatal(err)
	}
	if status := f.awaitState(replaced.Memory.ID, "failed"); status.Error == "" || status.NextAttempt != nil {
		t.Fatalf("permanent failure: %+v", status)
	}
	if response, err := f.search(engine, memories.VectorSearch, "network", 5); err != nil || len(response.Results) != 0 {
		t.Fatalf("an entry without embeddings was found: %+v %v", response, err)
	}
}

func TestModelThatDoesNotLoadKeepsEntriesPending(t *testing.T) {
	f := newFixture(t)
	memory := f.create("notes", "network")
	options := f.options("one")
	var opens atomic.Int32
	options.OpenEmbedder = func() (corpus.Embedder, error) {
		if opens.Add(1) == 1 {
			return nil, errors.New("missing file")
		}
		return f.model, nil
	}
	engine := f.start(options)
	await(t, func() error {
		if engine.Status().Error == "" {
			return errors.New("the loading failure is not reported")
		}
		return nil
	})
	if status, err := f.records.IndexStatus(t.Context(), memory.ID); err != nil || status.State != "pending" || status.Attempts != 0 {
		t.Fatalf("a missing model consumed the entry's attempts: %+v %v", status, err)
	}
	if status := f.awaitState(memory.ID, "ready"); status.Attempts != 0 || opens.Load() != 2 {
		t.Fatalf("recovered entry: %+v after %d model loads", status, opens.Load())
	}
}

func TestRebuildInvalidatesWorkInFlight(t *testing.T) {
	for _, change := range []string{"model", "reindex", "restore", "retry"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			ctx := t.Context()
			idx := f.records.Index()
			if ready, err := idx.IndexReady(ctx, "one"); err != nil || !ready {
				t.Fatalf("empty index: %v %v", ready, err)
			}
			m := f.create("notes", "network")
			work, err := idx.IndexWork(ctx, "one", 1)
			if err != nil || len(work) != 1 {
				t.Fatalf("work: %+v %v", work, err)
			}
			switch change {
			case "model":
				_, err = idx.IndexReady(ctx, "two")
			case "reindex":
				_, err = f.records.Reindex(ctx, "", 0)
			case "restore":
				if _, err := f.records.Apply(ctx, m.ID, 1, memories.Delete, "test"); err != nil {
					t.Fatal(err)
				}
				_, err = f.records.Replace(ctx, m.ID, 2, publication("network"), "test")
			case "retry":
				err = idx.SaveIndex(ctx, corpus.IndexResult{Work: work[0], Failure: "retry"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := idx.SaveIndex(ctx, corpus.IndexResult{Work: work[0], Failure: "stale", Permanent: true}); err != nil {
				t.Fatal(err)
			}
			if status, err := f.records.IndexStatus(ctx, m.ID); err != nil || status.State != "pending" || status.Error == "stale" {
				t.Fatalf("obsolete result recorded: %+v %v", status, err)
			}
		})
	}
}

func TestSearchRestrictsRankingAndPendingCount(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	allowed := f.create("allowed", "network database")
	hidden := f.create("hidden", "network network")
	f.awaitState(allowed.ID, "ready")
	f.awaitState(hidden.ID, "ready")
	service := memories.NewService(f.records, memories.Access{Read: corpus.Filter{{Scope: allowed.Scope, Keys: []string{allowed.Key}}}}, engine)
	for _, mode := range []string{memories.TextSearch, memories.HybridSearch, memories.VectorSearch} {
		got, err := service.Search(t.Context(), memories.SearchQuery{Mode: mode, Text: "network", Limit: 1})
		if err != nil || keys(got) != "allowed" {
			t.Fatalf("%s: %+v %v", mode, got, err)
		}
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	f.create("pending", "network")
	got, err := service.Search(t.Context(), memories.SearchQuery{Mode: memories.TextSearch, Text: "network"})
	if err != nil || keys(got) != "allowed" || got.IndexingPending != 0 {
		t.Fatalf("hidden pending entry: %+v %v", got, err)
	}
}

func TestPassagesRollBackTogether(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	m := f.create("notes", "network")
	idx := f.records.Index()
	if _, err := idx.IndexReady(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	work, err := idx.IndexWork(ctx, "one", 1)
	if err != nil || len(work) != 1 {
		t.Fatalf("work: %+v %v", work, err)
	}
	valid := corpus.EmbeddedPassage{Chunk: corpus.Chunk{Span: corpus.Span{End: 7}}, Vector: []float32{1}}
	invalid := valid
	invalid.End++
	if err := idx.SaveIndex(ctx, corpus.IndexResult{Work: work[0], Passages: []corpus.EmbeddedPassage{valid, invalid}}); err == nil {
		t.Fatal("accepted a passage beyond the end of the entry")
	}
	overview, err := f.records.IndexOverview(ctx, "")
	if err != nil || overview.Disk.IndexBytes != 0 || !overview.Rebuilding {
		t.Fatalf("partial commit: %+v %v", overview, err)
	}
	if err := idx.SaveIndex(ctx, corpus.IndexResult{Work: work[0], Passages: []corpus.EmbeddedPassage{valid}}); err != nil {
		t.Fatal(err)
	}
	f.awaitState(m.ID, "ready")
}

type failingCloseModel struct{ *topicModel }

var closeFailure = errors.New("model close failed")

func (failingCloseModel) Close() error { return closeFailure }

func TestCloseDuringModelLoad(t *testing.T) {
	f := newFixture(t)
	options := f.options("one")
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	options.OpenEmbedder = func() (corpus.Embedder, error) {
		close(started)
		<-resume
		return failingCloseModel{f.model}, nil
	}
	engine := f.start(options)
	await(t, func() error {
		if !engine.Status().Ready {
			return errors.New("empty index is not ready")
		}
		return nil
	})
	query := make(chan error, 1)
	go func() {
		_, err := engine.Query(t.Context(), "network")
		query <- err
	}()
	<-started
	if engine.Status().Ready {
		t.Error("engine reports ready during model loading")
	}
	closed := make(chan error, 1)
	go func() { closed <- engine.Close() }()
	if err := <-query; !errors.Is(err, corpus.ErrIndexUnavailable) {
		t.Fatalf("query during shutdown: %v", err)
	}
	release()
	if err := <-closed; !errors.Is(err, closeFailure) {
		t.Fatalf("lost close error: %v", err)
	}
}

type failedAccessStore struct{ *store.Store }

func (failedAccessStore) RecordAccess(context.Context, string, string, string, []memories.Memory) error {
	return corpus.ErrConflict
}

func TestFailedAccessRecordDiscardsResults(t *testing.T) {
	f := newFixture(t)
	m := f.create("notes", "network")
	service := memories.NewService(failedAccessStore{f.records}, memories.Access{Job: "job", Read: corpus.Filter{{Scope: m.Scope}}}, nil)
	got, err := service.Search(t.Context(), memories.SearchQuery{Mode: memories.TextSearch, Text: "network"})
	if !errors.Is(err, corpus.ErrConflict) || len(got.Results) != 0 || got.IndexingPending != 0 {
		t.Fatalf("failed access: %+v %v", got, err)
	}
}
