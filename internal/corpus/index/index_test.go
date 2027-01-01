//go:build integration

package index_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/index"
	"code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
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
	db      *db.Database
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
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, store.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	limits := store.Limits{EntryBytes: map[corpus.Collection]int{corpus.Memory: 1 << 16}, Language: "en"}
	records := store.New(store.Options{Database: database, Activity: activity.New(database), Limits: func() store.Limits { return limits }})
	return &fixture{t: t, db: database, records: records, model: &topicModel{}}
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
	f.records.UseEngine(engine)
	return engine
}

var memory = store.View{Collection: corpus.Memory}

func document(text string) corpus.Document {
	return corpus.Document{Metadata: corpus.Metadata{Summary: "Notes", MediaType: "text/plain"}, Text: text}
}

func (f *fixture) put(key string, document corpus.Document) corpus.Entry {
	f.t.Helper()
	result, err := f.records.Put(f.t.Context(), memory, key, document, store.PutOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	return result.Entry
}

func (f *fixture) create(key, text string) corpus.Entry {
	f.t.Helper()
	return f.put(key, document(text))
}

func (f *fixture) remove(key string) {
	f.t.Helper()
	if _, err := f.records.Delete(f.t.Context(), memory, key, store.Condition{}); err != nil {
		f.t.Fatal(err)
	}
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

func (f *fixture) search(mode store.Mode, text string, limit int) (store.SearchResult, error) {
	return f.records.Search(f.t.Context(), store.SearchQuery{Views: []store.View{memory}, Text: text, Mode: mode, Limit: limit})
}

func keys(result store.SearchResult) string {
	var found []string
	for _, match := range result.Matches {
		found = append(found, match.Key)
	}
	return strings.Join(found, " ")
}

func TestSearchModes(t *testing.T) {
	f := newFixture(t)
	f.start(f.options("one"))
	similar := f.create("similar", "Network network notes")
	mixed := f.create("mixed", "network and database")
	other := f.create("other", "release schedule")
	for _, entry := range []corpus.Entry{similar, mixed, other} {
		f.awaitState(entry.ID, "ready")
	}
	for _, test := range []struct {
		mode       store.Mode
		text, want string
	}{
		{store.Text, "database", "mixed"},
		{store.Vector, "network", "similar mixed other"},
		{store.Hybrid, "network database", "mixed similar other"},
	} {
		response, err := f.search(test.mode, test.text, 5)
		if err != nil || keys(response) != test.want || response.IndexingPending != 0 {
			t.Errorf("%s search for %q = %+v, %v; want %s", test.mode, test.text, response, err, test.want)
		}
	}
	f.records.UseEngine(nil)
	if response, err := f.search(store.Vector, "network", 5); !errors.Is(err, corpus.ErrIndexUnavailable) {
		t.Errorf("vector search without an engine: %+v %v", response, err)
	}
}

// A long entry must not use up the results other entries should have.
func TestSearchLimitCountsEntries(t *testing.T) {
	f := newFixture(t)
	f.start(f.options("one"))
	long := f.create("long", strings.Repeat("network ", 400))
	short := f.create("short", "network database")
	f.awaitState(long.ID, "ready")
	f.awaitState(short.ID, "ready")
	response, err := f.search(store.Vector, "network", 2)
	if err != nil || keys(response) != "long short" {
		t.Fatalf("results: %+v %v", response, err)
	}
	excerpts := response.Matches[0].Excerpts
	if len(excerpts) != 3 || excerpts[0].Span == excerpts[1].Span {
		t.Fatalf("a long entry cites its three best passages: %+v", excerpts)
	}
}

func TestEmbeddingsFollowTheText(t *testing.T) {
	f := newFixture(t)
	f.start(f.options("one"))
	entry := f.create("notes", "network")
	f.awaitState(entry.ID, "ready")
	embedded := f.model.embedded.Load()

	linked := document("network")
	linked.Refs = []corpus.Reference{{ID: "42"}}
	f.put("notes", linked)
	if status, err := f.records.IndexStatus(t.Context(), entry.ID); err != nil || status.State != "ready" {
		t.Fatalf("a change outside the text queued the entry: %+v %v", status, err)
	}
	if _, err := f.records.SetExcluded(t.Context(), memory, "notes", store.Condition{}, true); err != nil {
		t.Fatal(err)
	}
	if response, err := f.search(store.Vector, "network", 5); err != nil || len(response.Matches) != 0 {
		t.Fatalf("excluded entry found: %+v %v", response, err)
	}
	if _, err := f.records.SetExcluded(t.Context(), memory, "notes", store.Condition{}, false); err != nil {
		t.Fatal(err)
	}
	if response, err := f.search(store.Vector, "network", 5); err != nil || len(response.Matches) != 1 {
		t.Fatalf("included entry not found: %+v %v", response, err)
	}
	if f.model.embedded.Load() != embedded {
		t.Fatal("an unchanged text was embedded again")
	}
	f.remove("notes")
	overview, err := f.records.IndexOverview(t.Context(), "")
	if err != nil || overview.Disk.IndexBytes != 0 || len(overview.Counts) != 1 || overview.Counts[0] != (corpus.IndexCount{State: "deleted", Entries: 1}) {
		t.Fatalf("a deleted entry kept embeddings: %+v %v", overview, err)
	}
}

func TestOvertakenResultIsIgnored(t *testing.T) {
	f := newFixture(t)
	entry := f.create("notes", "network")
	index := f.records.Index()
	if ready, err := index.IndexReady(t.Context(), "one"); ready || err != nil {
		t.Fatalf("index with work left: ready=%v %v", ready, err)
	}
	stale, err := index.IndexWork(t.Context(), "one", 1)
	if err != nil || len(stale) != 1 || stale[0].Text != "network" {
		t.Fatalf("work: %+v %v", stale, err)
	}
	f.create("notes", "database")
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
	request, err := f.records.Reindex(t.Context(), memory, "notes")
	if err != nil || request == "" {
		t.Fatalf("reindex: %q %v", request, err)
	}
	save(work[0])
	if status, err := f.records.IndexStatus(t.Context(), entry.ID); err != nil || status.State != "pending" {
		t.Fatalf("an earlier result satisfied the reindex request: %+v %v", status, err)
	}
	if work, err = index.IndexWork(t.Context(), "one", 1); err != nil || len(work) != 1 {
		t.Fatalf("work: %+v %v", work, err)
	}
	save(work[0])
	overview, err := f.records.IndexOverview(t.Context(), request)
	if err != nil || overview.Request == nil || overview.Request.State != "ready" || overview.Request.Entry != entry.ID {
		t.Fatalf("request: %+v %v", overview, err)
	}
	if ready, err := index.IndexReady(t.Context(), "one"); !ready || err != nil {
		t.Fatalf("index without work left: ready=%v %v", ready, err)
	}
}

func TestAnotherModelRebuildsTheIndex(t *testing.T) {
	f := newFixture(t)
	engine := f.start(f.options("one"))
	entry := f.create("notes", "network")
	f.awaitState(entry.ID, "ready")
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
	if err := f.db.Read(t.Context(), func(tx *sql.Tx) error {
		_, err := f.records.Index().Search(t.Context(), tx, index.Query{Where: "1", Vector: vector, Limit: 5})
		return err
	}); !errors.Is(err, corpus.ErrIndexUnavailable) {
		t.Fatalf("search compared embeddings of different models: %v", err)
	}
	release()
	await(t, func() error {
		if !engine.Status().Ready {
			return errors.New("engine is not ready")
		}
		return nil
	})
	if response, err := f.search(store.Vector, "network", 5); err != nil || len(response.Matches) != 1 || f.model.embedded.Load() == embedded {
		t.Fatalf("rebuilt index: %+v %v", response, err)
	}
}

func TestReindexEverything(t *testing.T) {
	f := newFixture(t)
	f.start(f.options("one"))
	entry := f.create("notes", "network")
	f.awaitState(entry.ID, "ready")
	embedded := f.model.embedded.Load()
	request, err := f.records.ReindexAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	await(t, func() error {
		overview, err := f.records.IndexOverview(t.Context(), request)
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
	entry := f.create("notes", "network")
	await(t, func() error {
		status, err := f.records.IndexStatus(t.Context(), entry.ID)
		if err == nil && (status.State != "pending" || status.Attempts == 0 || status.NextAttempt == nil) {
			err = errors.New("the failed attempt was not recorded")
		}
		return err
	})
	if status := engine.Status(); status.Ready || status.Error == "" {
		t.Fatalf("inference failures are not reported: %+v", status)
	}
	f.model.fail.Store(false)
	f.awaitState(entry.ID, "ready")
	if status := engine.Status(); status.Error != "" {
		t.Fatalf("a recovered model still reports an error: %+v", status)
	}

	unsupported := document("network")
	unsupported.Language = "tlh"
	f.put("notes", unsupported)
	if status := f.awaitState(entry.ID, "failed"); status.Error == "" || status.NextAttempt != nil {
		t.Fatalf("permanent failure: %+v", status)
	}
	if response, err := f.search(store.Vector, "network", 5); err != nil || len(response.Matches) != 0 {
		t.Fatalf("an entry without embeddings was found: %+v %v", response, err)
	}
}

func TestModelThatDoesNotLoadKeepsEntriesPending(t *testing.T) {
	f := newFixture(t)
	entry := f.create("notes", "network")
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
	if status, err := f.records.IndexStatus(t.Context(), entry.ID); err != nil || status.State != "pending" || status.Attempts != 0 {
		t.Fatalf("a missing model consumed the entry's attempts: %+v %v", status, err)
	}
	if status := f.awaitState(entry.ID, "ready"); status.Attempts != 0 || opens.Load() != 2 {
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
				_, err = f.records.ReindexAll(ctx)
			case "restore":
				f.remove("notes")
				f.create("notes", "network")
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
	allowed := f.create("allowed/notes", "network database")
	other := f.create("other/notes", "network network")
	f.awaitState(allowed.ID, "ready")
	f.awaitState(other.ID, "ready")
	view := store.View{Collection: corpus.Memory, Prefixes: []string{"allowed/"}}
	for _, mode := range []store.Mode{store.Text, store.Hybrid, store.Vector} {
		got, err := f.records.Search(t.Context(), store.SearchQuery{Views: []store.View{view}, Mode: mode, Text: "network", Limit: 1})
		if err != nil || keys(got) != "allowed/notes" {
			t.Fatalf("%s: %+v %v", mode, got, err)
		}
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	f.create("other/pending", "network")
	got, err := f.records.Search(t.Context(), store.SearchQuery{Views: []store.View{view}, Mode: store.Text, Text: "network"})
	if err != nil || keys(got) != "allowed/notes" || got.IndexingPending != 0 {
		t.Fatalf("a pending entry outside the view is counted: %+v %v", got, err)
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
