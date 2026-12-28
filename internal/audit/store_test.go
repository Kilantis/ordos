//go:build integration

package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

func open(t *testing.T, settings *Settings, output io.Writer) *Store {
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
	return New(database, func() Settings { return *settings }, output)
}

func TestRecorderKeepsTheChosenClasses(t *testing.T) {
	settings, output := Settings{Classes: []Class{Writes, Refusals}}, &bytes.Buffer{}
	store := open(t, &settings, output)
	at := time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)
	for _, class := range Classes() {
		if err := store.Recorder()(t.Context(), Record{At: at, Class: class, Principal: "alice", Operation: "op-" + string(class), Status: 200}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.List(t.Context(), Filter{Limit: 10})
	if err != nil || len(page.Records) != 2 || page.Records[0].Class != Refusals || page.Records[1].Class != Writes {
		t.Fatalf("records = %+v, %v", page.Records, err)
	}
	if output.Len() != 0 {
		t.Fatalf("output without stdout: %s", output)
	}

	settings.Stdout = true
	written := Record{At: at, Class: Writes, Principal: "wf:nightly:import", Proof: "job-token", Operation: "put-parameter", Method: "PUT", Path: "/parameters/a\nb", Status: 204, RunID: "r1", JobRunID: "j1", Objects: []string{"/parameters/a"}}
	for _, record := range []Record{written, {At: at, Class: Reads}} {
		if err := store.Recorder()(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	line, found := strings.CutPrefix(output.String(), LinePrefix)
	var read Record
	if !found || strings.Count(line, "\n") != 1 || json.Unmarshal([]byte(line), &read) != nil {
		t.Fatalf("output = %q", output)
	}
	page, err = store.List(t.Context(), Filter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	written.ID = page.Records[0].ID
	for name, got := range map[string]Record{"line": read, "list": page.Records[0]} {
		if got.ID != written.ID || !got.At.Equal(at) || got.Path != written.Path || got.RunID != "r1" || !slices.Equal(got.Objects, written.Objects) || got.Status != 204 {
			t.Errorf("%s = %+v, want %+v", name, got, written)
		}
	}
}

func TestListFilters(t *testing.T) {
	store := open(t, &Settings{Classes: Classes()}, &bytes.Buffer{})
	start := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	for at, record := range []Record{
		{Class: Writes, Principal: "alice", Operation: "put-secret", Path: "/secrets/Deploy"},
		{Class: Writes, Principal: "bob", Operation: "apply-configuration", Path: "/configuration:apply", Objects: []string{"/secrets/deploy", "/settings"}},
		{Class: Reads, Principal: "alice", Operation: "list-runs", Path: "/runs"},
		{Class: Refusals, Principal: "wf:nightly:import", Operation: "job-write-memory", Path: "/j1/memories/notes", RunID: "r1", JobRunID: "j1"},
		{Class: Reads, Principal: "wf:nightly:import", Operation: "read-secret", Path: "/j2/secret", RunID: "r1", JobRunID: "j2"},
	} {
		record.At = start.Add(time.Duration(at) * time.Hour)
		if err := store.Recorder()(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		filter Filter
		want   []string // operations, newest first
	}{
		"all":       {Filter{}, []string{"read-secret", "job-write-memory", "list-runs", "apply-configuration", "put-secret"}},
		"class":     {Filter{Class: Writes}, []string{"apply-configuration", "put-secret"}},
		"principal": {Filter{Principal: "alice"}, []string{"list-runs", "put-secret"}},
		"operation": {Filter{Operation: "list-runs"}, []string{"list-runs"}},
		"run":       {Filter{RunID: "r1"}, []string{"read-secret", "job-write-memory"}},
		"job":       {Filter{JobRunID: "j2"}, []string{"read-secret"}},
		"text":      {Filter{Text: "SECRETS/dep"}, []string{"apply-configuration", "put-secret"}},
		"literal":   {Filter{Text: "%"}, nil},
		"dates":     {Filter{From: start.Add(time.Hour), To: start.Add(3 * time.Hour)}, []string{"list-runs", "apply-configuration"}},
	} {
		var got []string
		filter := test.filter
		filter.Limit = 2
		for {
			page, err := store.List(t.Context(), filter)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, record := range page.Records {
				got = append(got, record.Operation)
			}
			if page.Next == 0 {
				break
			}
			filter.Before = page.Next
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s = %q, want %q", name, got, test.want)
		}
	}
}

func TestOutputFailureKeepsCommittedRecord(t *testing.T) {
	store := open(t, &Settings{Classes: Classes(), Stdout: true}, brokenPipe{})
	if err := store.Recorder()(t.Context(), Record{At: time.Now(), Class: Writes, Operation: "update-settings"}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("output error = %v", err)
	}
	page, err := store.List(t.Context(), Filter{Limit: 1})
	if err != nil || len(page.Records) != 1 || page.Records[0].Operation != "update-settings" {
		t.Fatalf("page %+v, %v", page, err)
	}
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
