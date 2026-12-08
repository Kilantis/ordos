//go:build integration && native

package edge

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestNativeIndexFiltersAndPersistence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	index, err := Open(dir, 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = index.Close() }()
	own := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "own"}
	other := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "other"}
	points := []corpus.Point{
		// 2 is the only point the filter below admits, and it is deliberately
		// the worst vector match: returning it proves that payload filters apply.
		{ID: 1, Vector: []float32{1, 0, 0}, Payload: corpus.Payload{Scope: other.String(), Key: "summary", Language: "en", SourceName: "ordos-board"}},
		{ID: 2, Vector: []float32{0.9, 0.1, 0}, Payload: corpus.Payload{Scope: own.String(), Key: "summary", Language: "fr", SourceName: "ordos-board"}},
		{ID: 3, Vector: []float32{1, 0, 0}, Payload: corpus.Payload{Scope: own.String(), Key: "private", Language: "fr", SourceName: "ordos-board"}},
		{ID: 4, Vector: []float32{1, 0, 0}, Payload: corpus.Payload{Scope: own.String(), Key: "summary", Language: "en", SourceName: "gitlab"}},
	}
	if err := index.Upsert(ctx, points); err != nil {
		t.Fatal(err)
	}
	filter := corpus.Filter{{Scope: own, Keys: []string{"summary"}}}
	currentLanguage := "fr"
	assertOwn := func() {
		t.Helper()
		hits, err := index.Search(ctx, []float32{1, 0, 0}, filter, []string{"ordos-board"}, []string{currentLanguage}, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || hits[0].ID != 2 {
			t.Fatalf("filtered top-1: %+v", hits)
		}
	}
	assertOwn()
	hits, err := index.Search(ctx, []float32{1, 0, 0}, corpus.Filter{{AllScopes: true}}, nil, nil, 10)
	if err != nil || len(hits) != 4 {
		t.Fatalf("all-scopes search: %v %v", hits, err)
	}
	hits, err = index.Search(ctx, []float32{1, 0, 0}, filter, []string{"ordos-board"}, []string{"FR"}, 1)
	if err != nil || len(hits) != 1 || hits[0].ID != 2 {
		t.Fatalf("canonical language: %v %v", hits, err)
	}
	if err := index.handle.Call(map[string]any{"operation": "search", "vector": []float32{1, 0, 0}, "limit": 1, "filter": map[string]any{"alternatives": []any{}}}, nil); err == nil {
		t.Fatal("native empty filter was accepted")
	}
	updated := points[1].Payload
	updated.Language = "en"
	if err := index.SetPayload(ctx, []uint64{2}, updated); err != nil {
		t.Fatal(err)
	}
	currentLanguage = "en"
	assertOwn()
	hits, err = index.Search(ctx, []float32{1, 0, 0}, filter, []string{"ordos-board"}, []string{"fr"}, 1)
	if err != nil || len(hits) != 0 {
		t.Fatalf("payload update left old language searchable: %v %v", hits, err)
	}
	if err := index.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	index, err = Open(dir, 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertOwn()
	for _, denied := range []corpus.Filter{nil, {{Scope: own, Keys: []string{}}}} {
		hits, err := index.Search(ctx, []float32{1, 0, 0}, denied, nil, nil, 10)
		if err != nil || len(hits) != 0 {
			t.Fatalf("deny-all: %+v %v", hits, err)
		}
	}
	if _, err := index.Search(ctx, []float32{float32(math.NaN()), 0, 0}, filter, nil, nil, 1); err == nil {
		t.Fatal("accepted NaN")
	}
	if err := index.Delete(ctx, []uint64{2}); err != nil {
		t.Fatal(err)
	}
	if err := index.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Optimize(); err != nil {
		t.Fatal(err)
	}
	hits, err = index.Search(ctx, []float32{1, 0, 0}, filter, []string{"ordos-board"}, []string{currentLanguage}, 1)
	if err != nil || len(hits) != 0 {
		t.Fatalf("deleted point: %+v %v", hits, err)
	}
}

func TestNativeIndexConcurrentClose(t *testing.T) {
	index, err := Open(t.TempDir(), 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	scope := corpus.Scope{Kind: corpus.ProjectScope}
	filter := corpus.Filter{{Scope: scope}}
	point := corpus.Point{ID: 1, Vector: []float32{1, 0, 0}, Payload: corpus.Payload{Scope: scope.String(), Key: "shared"}}
	if err := index.Upsert(ctx, []corpus.Point{point}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		workers.Go(func() {
			<-start
			for n := 0; n < 10; n++ {
				_, err := index.Search(ctx, point.Vector, filter, nil, nil, 1)
				if err != nil && !strings.Contains(err.Error(), "closed") {
					t.Error(err)
					return
				}
				if err := index.Upsert(ctx, []corpus.Point{point}); err != nil && !strings.Contains(err.Error(), "closed") {
					t.Error(err)
					return
				}
			}
		})
	}
	close(start)
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	workers.Wait()
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Search(ctx, point.Vector, filter, nil, nil, 1); err == nil {
		t.Fatal("search after close succeeded")
	}
}
