//go:build integration

package example

import (
	"database/sql"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

// Fixed-width fractions preserve chronological text order. Without them,
// "…:06Z" sorts after the later "…:06.5Z" because '.' sorts before 'Z'.
func TestTimeLayout_ChronologicalOrder(t *testing.T) {
	repository := newMemoryRepository(t)
	whole := time.Date(2026, 8, 30, 14, 5, 6, 0, time.UTC)
	if err := repository.Upsert(t.Context(),
		Entry{Name: "entry-2", State: "succeeded", At: whole.Add(500 * time.Millisecond)},
		Entry{Name: "entry-1", State: "succeeded", At: whole},
	); err != nil {
		t.Fatalf("saving two entries: %v", err)
	}

	var read []string
	err := repository.database.Read(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(t.Context(), "SELECT name FROM "+entries+" ORDER BY at")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			read = append(read, name)
		}
		return rows.Err()
	})

	if err != nil {
		t.Fatalf("reading entries in timestamp order: %v", err)
	}
	want := []string{"entry-1", "entry-2"}
	if len(read) != len(want) || read[0] != want[0] || read[1] != want[1] {
		t.Errorf("entries in timestamp order = %v, want %v", read, want)
	}
}

// newMemoryRepository opens an isolated in-memory repository with its schema applied.
func newMemoryRepository(t *testing.T) *Repository {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatalf("opening in-memory database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database: %v", err)
		}
	})
	name, schema, err := Schema()
	if err != nil {
		t.Fatalf("reading example schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("applying example schema: %v", err)
	}
	return NewRepository(database)
}
