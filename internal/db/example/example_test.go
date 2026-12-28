//go:build integration

package example_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/db/example"
)

// Separate connections share entries and return stored timestamps in UTC.
func TestRepository_SharedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	at := time.Date(2026, 8, 30, 14, 5, 6, 123456789, time.FixedZone("elsewhere", 2*60*60))
	want := example.Entry{Name: "entry-1", State: "running", At: at}

	if err := openRepository(t, path).Upsert(t.Context(), want); err != nil {
		t.Fatalf("save entry %s: %v", want.Name, err)
	}

	entry, found, err := openRepository(t, path).GetEntry(t.Context(), want.Name)
	if err != nil {
		t.Fatalf("read entry %s: %v", want.Name, err)
	}
	if !found {
		t.Fatalf("saved entry %s not found", want.Name)
	}
	if entry.State != want.State {
		t.Errorf("entry %s state = %s, want %s", want.Name, entry.State, want.State)
	}
	if !entry.At.Equal(at) {
		t.Errorf("entry %s timestamp = %s, want %s", want.Name, entry.At, at)
	}
	if entry.At.Location() != time.UTC {
		t.Errorf("entry %s timezone = %s, want UTC", want.Name, entry.At.Location())
	}
}

// Missing entries return found=false without a read error.
func TestRepository_MissingEntry(t *testing.T) {
	entry, found, err := openRepository(t, filepath.Join(t.TempDir(), "ordos.db")).GetEntry(t.Context(), "entry-1")

	if err != nil {
		t.Fatalf("reading missing entry: %v", err)
	}
	if found {
		t.Errorf("found unexpected entry %s in empty repository", entry.Name)
	}
}

// Upserts replace the state without creating another row for the same name.
func TestRepository_Upsert(t *testing.T) {
	repository := openRepository(t, filepath.Join(t.TempDir(), "ordos.db"))
	at := time.Date(2026, 8, 30, 14, 5, 6, 0, time.UTC)
	for _, state := range []string{"queued", "running", "succeeded"} {
		if err := repository.Upsert(t.Context(), example.Entry{Name: "entry-1", State: state, At: at}); err != nil {
			t.Fatalf("saving entry with state %s: %v", state, err)
		}
	}

	entries, err := repository.ListEntries(t.Context(), example.Page{Limit: 10})

	if err != nil {
		t.Fatalf("reading entries after upsert: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entry count after upsert = %d, want 1", len(entries))
	}
	if entries[0].State != "succeeded" {
		t.Errorf("entry state after upsert = %s, want succeeded", entries[0].State)
	}
}

// Inserting larger names between descending pages must not duplicate or skip
// the entries present when pagination began.
func TestRepository_PaginationDuringInserts(t *testing.T) {
	repository := openRepository(t, filepath.Join(t.TempDir(), "ordos.db"))
	at := time.Date(2026, 8, 30, 14, 5, 6, 0, time.UTC)
	for number := 1; number <= 5; number++ {
		entry := example.Entry{Name: fmt.Sprintf("entry-%d", number), State: "succeeded", At: at}
		if err := repository.Upsert(t.Context(), entry); err != nil {
			t.Fatalf("saving entry %s: %v", entry.Name, err)
		}
	}

	var read []string
	ended := false
	page := example.Page{Limit: 2}
	// Five entries require three pages plus an empty fourth. Bound the loop
	// so a cursor that does not advance fails instead of hanging.
	for range 4 {
		entries, err := repository.ListEntries(t.Context(), page)
		if err != nil {
			t.Fatalf("reading page after %q: %v", page.After, err)
		}
		if len(entries) == 0 {
			ended = true
			break
		}
		if len(entries) > page.Limit {
			t.Fatalf("page limit = %d, returned %d entries",
				page.Limit, len(entries))
		}
		for _, entry := range entries {
			read = append(read, entry.Name)
		}
		page.After = entries[len(entries)-1].Name
		// The new name sorts above the cursor and belongs to no later page.
		newer := example.Entry{Name: fmt.Sprintf("entry-%d", 5+len(read)), State: "succeeded", At: at}
		if err := repository.Upsert(t.Context(), newer); err != nil {
			t.Fatalf("saving entry %s during paginated read: %v", newer.Name, err)
		}
	}

	if !ended {
		t.Fatalf("pagination did not terminate after four pages: %v", read)
	}
	want := []string{"entry-5", "entry-4", "entry-3", "entry-2", "entry-1"}
	if !slices.Equal(read, want) {
		t.Errorf("paginated names = %v, want %v", read, want)
	}
}

// Filtering returns only the requested state in descending name order.
func TestRepository_StateFilter(t *testing.T) {
	repository := openRepository(t, filepath.Join(t.TempDir(), "ordos.db"))
	at := time.Date(2026, 8, 30, 14, 5, 6, 0, time.UTC)
	for number, state := range []string{"succeeded", "failed", "succeeded", "failed"} {
		entry := example.Entry{Name: fmt.Sprintf("entry-%d", number+1), State: state, At: at}
		if err := repository.Upsert(t.Context(), entry); err != nil {
			t.Fatalf("saving entry %s: %v", entry.Name, err)
		}
	}

	entries, err := repository.ListEntries(t.Context(), example.Page{State: "failed", Limit: 10})

	if err != nil {
		t.Fatalf("reading failed entries: %v", err)
	}
	var read []string
	for _, entry := range entries {
		read = append(read, entry.Name)
	}
	want := []string{"entry-4", "entry-2"}
	if !slices.Equal(read, want) {
		t.Errorf("entries filtered by failed state = %v, want %v", read, want)
	}
}

// openRepository opens a file database with the example schema applied.
func openRepository(t *testing.T, path string) *example.Repository {
	t.Helper()
	db, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("opening database %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the database %s: %v", path, err)
		}
	})
	name, schema, err := example.Schema()
	if err != nil {
		t.Fatalf("reading example schema: %v", err)
	}
	if err := db.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("applying schema to %s: %v", path, err)
	}
	return example.NewRepository(db)
}

// An empty batch avoids acquiring the sole writer. Closing the database proves
// no transaction is opened: any real write would fail.
func TestRepository_EmptyBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("opening database %s: %v", path, err)
	}
	name, schema, err := example.Schema()
	if err != nil {
		t.Fatalf("reading example schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("applying schema to %s: %v", path, err)
	}
	repository := example.NewRepository(database)
	if err := database.Close(); err != nil {
		t.Fatalf("closing the database %s: %v", path, err)
	}

	if err := repository.Upsert(t.Context()); err != nil {
		t.Errorf("empty batch on closed database = %v, want success without a transaction", err)
	}
	if err := repository.Upsert(t.Context(), example.Entry{Name: "entry-1"}); err == nil {
		t.Error("nonempty batch succeeded on a closed database")
	}
}

// Invalid names reject the entire batch before any write.
func TestRepository_EmptyName(t *testing.T) {
	repository := openRepository(t, filepath.Join(t.TempDir(), "ordos.db"))
	at := time.Date(2026, 8, 30, 14, 5, 6, 0, time.UTC)

	err := repository.Upsert(t.Context(),
		example.Entry{Name: "entry-1", State: "succeeded", At: at},
		example.Entry{State: "succeeded", At: at})

	if err == nil {
		t.Fatal("Upsert accepted an entry with an empty name")
	}
	if !strings.Contains(err.Error(), "field entries[1].name") {
		t.Errorf("empty entry name error = %v, want field entries[1].name included", err)
	}
	entries, err := repository.ListEntries(t.Context(), example.Page{Limit: 10})
	if err != nil {
		t.Fatalf("reading entries after rejected batch: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("entries after rejected batch = %d, want none", len(entries))
	}
}
