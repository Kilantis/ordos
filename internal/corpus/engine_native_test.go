//go:build integration && native

package corpus_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/embedding"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/memories/store"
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

	texts := map[string]string{
		"firewall": "# Réseau\nLe pare-feu contrôle les connexions entrantes et sortantes. é 中文",
		"cooking":  "# Cuisine\nLaisser reposer la pâte une heure avant de l'étaler.",
	}
	for key, text := range texts {
		publication := memories.Publication{Metadata: memories.Metadata{MediaType: "text/markdown", Language: "fr"}, Text: text}
		if _, err := records.Create(ctx, memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: key}, publication, "test"); err != nil {
			t.Fatal(err)
		}
	}
	service := memories.NewService(records, memories.Access{Operator: &memories.OperatorRights{Read: true, List: true}}, engine)
	deadline := time.Now().Add(30 * time.Second)
	var response memories.SearchResponse
	for {
		response, err = service.Search(ctx, memories.SearchQuery{Text: "network security", Mode: memories.VectorSearch, Limit: 5})
		if err == nil && len(response.Results) == len(texts) || time.Now().After(deadline) {
			break
		}
		if err != nil && !errors.Is(err, corpus.ErrIndexUnavailable) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || len(response.Results) != 2 || response.Results[0].Key != "firewall" || response.Results[0].Score <= response.Results[1].Score {
		t.Fatalf("results: %+v %v", response, err)
	}
	for _, match := range response.Results {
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
