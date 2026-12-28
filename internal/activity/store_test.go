//go:build integration

package activity

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

func open(t *testing.T) (*db.Database, *Store) {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, files, err := Schema()
	if err == nil {
		err = database.Migrate(t.Context(), name, files)
	}
	if err != nil {
		t.Fatal(err)
	}
	return database, New(database)
}

func TestListFilters(t *testing.T) {
	_, store := open(t)
	first := Caller{RunID: "r1", JobRunID: "j1", API: Context}
	second := Caller{RunID: "r1", JobRunID: "j2", API: Standard}
	replaced, written := Version{Item: "e1", Revision: 1}, Version{Item: "e1", Revision: 2}
	for _, recorded := range []struct {
		caller Caller
		call   Call
	}{
		{first, Call{Resource: Memory, Operation: Read, Key: "notes", Version: &replaced}},
		{first, Call{Resource: Memory, Operation: Write, Key: "notes", Element: "intent/rooms-1", Version: &written, Before: &replaced}},
		{second, Call{Resource: Knowledge, Operation: Search, Query: "Booking rules"}},
		{second, Call{Resource: Knowledge, Operation: Write, Key: "docs/setup", Outcome: Unretained}},
		{second, Call{Resource: Knowledge, Operation: Read, Key: "secrets", Outcome: Refused}},
		{Caller{RunID: "r2", JobRunID: "j3", API: Context}, Call{Resource: Memory, Operation: List}},
		{Caller{}, Call{Resource: Memory, Operation: Read, Key: "by-a-person"}},
	} {
		if err := store.Add(t.Context(), recorded.caller, recorded.call); err != nil {
			t.Fatal(err)
		}
	}
	yes, no := true, false
	for name, test := range map[string]struct {
		filter Filter
		want   []string // operation and key, newest first
	}{
		"run":       {Filter{}, []string{"read secrets", "write docs/setup", "search ", "write notes", "read notes"}},
		"jobs":      {Filter{JobRunIDs: []string{"j1", "j3"}}, []string{"write notes", "read notes"}},
		"no job":    {Filter{JobRunIDs: []string{}}, []string{}},
		"api":       {Filter{API: Context}, []string{"write notes", "read notes"}},
		"resource":  {Filter{Resource: Knowledge}, []string{"read secrets", "write docs/setup", "search "}},
		"outcome":   {Filter{Outcome: Unretained}, []string{"write docs/setup"}},
		"operation": {Filter{Operation: Search}, []string{"search "}},
		"changes":   {Filter{Changes: &yes}, []string{"write docs/setup", "write notes"}},
		"reads":     {Filter{Changes: &no}, []string{"read secrets", "search ", "read notes"}},
		"item":      {Filter{Item: "e1"}, []string{"write notes", "read notes"}},
		"key":       {Filter{Key: "notes"}, []string{"write notes", "read notes"}},
		"words":     {Filter{Text: "BOOKING"}, []string{"search "}},
		"part":      {Filter{Text: "setup"}, []string{"write docs/setup"}},
	} {
		t.Run(name, func(t *testing.T) {
			test.filter.RunID, test.filter.Limit = "r1", 10
			if got := listed(t, store, test.filter); !slices.Equal(got, test.want) {
				t.Errorf("listed %q, want %q", got, test.want)
			}
		})
	}
	page, err := store.List(t.Context(), Filter{RunID: "r1", Operation: Write, Key: "notes", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	call := page.Calls[0]
	if call.Outcome != Retained || call.JobRunID != "j1" || call.Element != "intent/rooms-1" || *call.Version != written || *call.Before != replaced || call.At.IsZero() {
		t.Errorf("the write reads back as %+v", call)
	}
}

func listed(t *testing.T, store *Store, filter Filter) []string {
	t.Helper()
	calls := []string{}
	for {
		page, err := store.List(t.Context(), filter)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range page.Calls {
			calls = append(calls, call.Operation+" "+call.Key)
		}
		if page.Next == 0 {
			return calls
		}
		filter.Before = page.Next
	}
}

func TestListPages(t *testing.T) {
	_, store := open(t)
	caller := Caller{RunID: "r1", JobRunID: "j1", API: Context}
	for _, key := range []string{"a", "b", "c", "d"} {
		if err := store.Add(t.Context(), caller, Call{Resource: Memory, Operation: Read, Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"read d", "read c", "read b", "read a"}
	for limit := 1; limit <= 5; limit++ {
		if got := listed(t, store, Filter{RunID: "r1", Limit: limit}); !slices.Equal(got, want) {
			t.Errorf("pages of %d list %q, want %q", limit, got, want)
		}
	}
	for _, filter := range []Filter{{Limit: 1}, {RunID: "r1"}, {RunID: "r1", Limit: 1001}, {RunID: "r1", Limit: 1, Before: -1}} {
		if _, err := store.List(t.Context(), filter); !errors.Is(err, ErrInvalid) {
			t.Errorf("listing %+v returned %v, want ErrInvalid", filter, err)
		}
	}
}

// A run cites the versions its calls read, wrote and replaced, until its
// activity is forgotten.
func TestCitations(t *testing.T) {
	database, store := open(t)
	replaced, written := Version{Item: "e1", Revision: 1}, Version{Item: "e1", Revision: 2}
	if err := store.Add(t.Context(), Caller{RunID: "r1", JobRunID: "j1", API: Context}, Call{Resource: Memory, Operation: Write, Key: "notes", Version: &written, Before: &replaced}); err != nil {
		t.Fatal(err)
	}
	cited := func(run string, version Version) (byRun, byAny bool) {
		t.Helper()
		err := database.Read(t.Context(), func(tx *sql.Tx) (err error) {
			if byRun, err = store.Cites(context.Background(), tx, run, version); err != nil {
				return err
			}
			return tx.QueryRow("SELECT "+Cited("v.item", "v.revision")+" FROM (SELECT ? AS item, ? AS revision) v", version.Item, version.Revision).Scan(&byAny)
		})
		if err != nil {
			t.Fatal(err)
		}
		return byRun, byAny
	}
	for _, version := range []Version{replaced, written} {
		if byRun, byAny := cited("r1", version); !byRun || !byAny {
			t.Errorf("%+v is cited by the run: %t, by any run: %t", version, byRun, byAny)
		}
		if byRun, byAny := cited("r2", version); byRun || !byAny {
			t.Errorf("%+v is cited by another run: %t, by any run: %t", version, byRun, byAny)
		}
	}
	if byRun, byAny := cited("r1", Version{Item: "e1", Revision: 3}); byRun || byAny {
		t.Error("a revision no call names is cited")
	}
	if err := store.Forget(t.Context(), "r1"); err != nil {
		t.Fatal(err)
	}
	if byRun, byAny := cited("r1", written); byRun || byAny {
		t.Error("a forgotten run still cites what it wrote")
	}
}
