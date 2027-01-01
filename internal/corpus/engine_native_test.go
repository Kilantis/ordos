//go:build integration && native

package corpus_test

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/embedding"
	"code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

// The bundled model must rank by meaning: the query shares no word with the
// entry it should find first.
func TestBundledModelSearch(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	database, err := db.Open(ctx, db.Settings{Path: filepath.Join(directory, "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, store.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(ctx, name, files); err != nil {
			t.Fatal(err)
		}
	}
	limits := store.Limits{EntryBytes: map[corpus.Collection]int{corpus.Memory: 1 << 16}, Language: "fr"}
	records := store.New(store.Options{Database: database, Activity: activity.New(database), Limits: func() store.Limits { return limits }})
	manifest, err := embedding.BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	engine, err := corpus.NewEngine(ctx, records.Index(), corpus.EngineOptions{
		Model: manifest.Model, Fingerprint: manifest.Fingerprint, ModelDirectory: filepath.Join(directory, "models"),
		Limits:           corpus.ModelLimits{Tokens: manifest.MaxTokens, InputBytes: manifest.MaxInputBytes, Overlap: manifest.OverlapTokens, PassagePrefix: manifest.DocumentPrefix},
		SupportsLanguage: manifest.Supports, Concurrency: func() int { return 2 },
		OpenEmbedder: func() (corpus.Embedder, error) {
			paths, _, err := embedding.Prepare(directory)
			if err != nil {
				return nil, err
			}
			return embedding.Open(paths, 1, 256)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })

	memory := store.View{Collection: corpus.Memory}
	texts := map[string]string{
		"firewall": "# Réseau\nLe pare-feu contrôle les connexions entrantes et sortantes. é 中文",
		"cooking":  "# Cuisine\nLaisser reposer la pâte une heure avant de l'étaler.",
	}
	for key, text := range texts {
		document := corpus.Document{Metadata: corpus.Metadata{Summary: "Notes"}, Text: text}
		if _, err := records.Put(ctx, memory, key, document, store.PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	records.UseEngine(engine)
	deadline := time.Now().Add(30 * time.Second)
	var response store.SearchResult
	for {
		response, err = records.Search(ctx, store.SearchQuery{Views: []store.View{memory}, Text: "network security", Mode: store.Vector, Limit: 5})
		if err == nil && len(response.Matches) == len(texts) || time.Now().After(deadline) {
			break
		}
		if err != nil && !errors.Is(err, corpus.ErrIndexUnavailable) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || len(response.Matches) != 2 || response.Matches[0].Key != "firewall" || response.Matches[0].Score <= response.Matches[1].Score {
		t.Fatalf("results: %+v %v", response, err)
	}
	for _, match := range response.Matches {
		for _, excerpt := range match.Excerpts {
			if texts[match.Key][excerpt.Start:excerpt.End] != excerpt.Text {
				t.Fatalf("excerpt offsets differ from the original content: %+v", excerpt)
			}
		}
	}
	if bytes, err := engine.ModelBytes(); err != nil || bytes == 0 {
		t.Fatalf("model size: %d %v", bytes, err)
	}
}
