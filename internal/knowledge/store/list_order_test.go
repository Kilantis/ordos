//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/knowledge/store"
)

func TestKnowledgeListOrderPagesTiesAndFractionalTimestamps(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, schema, err := store.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	var docs []knowledge.Entry
	for i, title := range []string{"Bravo", "alpha", "Alpha", "Charlie"} {
		key := strings.ToLower(title) + string(rune('a'+i))
		p := publication(key, "body")
		p.Title = title
		d := create(t, s, identity(key), p)
		d.UpdatedAt = time.Date(2026, 9, 18, 12, 0, 0, []int{0, 1, 100000000, 1}[i], time.UTC)
		if err := database.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), "UPDATE test_entries SET updated_at=? WHERE id=?", d.UpdatedAt.Format("2006-01-02T15:04:05.000000000Z"), d.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, d)
	}
	filter := corpus.Filter{{Scope: corpus.Scope{Kind: corpus.ProjectScope}}}
	for _, field := range []string{"updated", "title"} {
		for _, direction := range []string{"asc", "desc"} {
			t.Run(field+"/"+direction, func(t *testing.T) {
				want := slices.Clone(docs)
				sort.Slice(want, func(i, j int) bool {
					left, right := strings.ToLower(want[i].Title), strings.ToLower(want[j].Title)
					less, equal := left < right, left == right
					if field == "updated" {
						less, equal = want[i].UpdatedAt.Before(want[j].UpdatedAt), want[i].UpdatedAt.Equal(want[j].UpdatedAt)
					}
					if equal {
						less = want[i].ID < want[j].ID
					}
					if direction == "desc" {
						return !less
					}
					return less
				})
				query := knowledge.ListQuery{Filter: filter, Limit: 1, Sort: field, Order: direction}
				var gotIDs, wantIDs []string
				for _, d := range want {
					wantIDs = append(wantIDs, d.ID)
				}
				for page := 0; page < 6; page++ {
					result, err := s.List(t.Context(), query)
					if err != nil {
						t.Fatal(err)
					}
					if len(result.Items) != 1 {
						t.Fatalf("page %d has %d items", page, len(result.Items))
					}
					gotIDs = append(gotIDs, result.Items[0].ID)
					if result.Next == "" {
						break
					}
					if page == 0 {
						wrong := query
						wrong.Cursor = result.Next
						if field == "title" {
							wrong.Sort = "updated"
						} else {
							wrong.Sort = "title"
						}
						if _, err := s.List(t.Context(), wrong); !errors.Is(err, corpus.ErrInvalid) {
							t.Fatalf("accepted foreign sort cursor: %v", err)
						}
						wrong = query
						wrong.Cursor = result.Next
						if direction == "asc" {
							wrong.Order = "desc"
						} else {
							wrong.Order = "asc"
						}
						if _, err := s.List(t.Context(), wrong); !errors.Is(err, corpus.ErrInvalid) {
							t.Fatalf("accepted foreign order cursor: %v", err)
						}
					}
					query.Cursor = result.Next
				}
				if !reflect.DeepEqual(gotIDs, wantIDs) {
					t.Fatalf("pages=%v, want %v", gotIDs, wantIDs)
				}
			})
		}
	}
	for _, query := range []knowledge.ListQuery{{Sort: "title; DROP TABLE test_entries"}, {Sort: "updated", Order: "sideways"}, {Order: "desc"}} {
		query.Filter = filter
		query.Limit = 1
		if _, err := s.List(t.Context(), query); !errors.Is(err, corpus.ErrInvalid) {
			t.Fatalf("accepted invalid order %+v: %v", query, err)
		}
	}
}
