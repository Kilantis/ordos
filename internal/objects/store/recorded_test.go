//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

func calls(t *testing.T, records *activity.Store) []activity.Call {
	t.Helper()
	page, err := records.List(t.Context(), activity.Filter{RunID: "run", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(page.Calls)
	return page.Calls
}

func recorded(t *testing.T, s *store.Store, run string, version *activity.Version) string {
	t.Helper()
	body, _, err := s.OpenRecorded(t.Context(), run, *version, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	content, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// The activity of a run keeps what its jobs read, wrote and replaced, until it
// is forgotten.
func TestRunKeepsWhatItsJobsSaw(t *testing.T) {
	s, database, files := setupFiles(t)
	records := activity.New(database)
	job := s.Bind(binding("job"))
	plan := objects.Address{Namespace: layer, Key: "plan"}
	put(t, s, objects.Files, "plan", "global")
	read(t, job, layer, "plan")
	put(t, job, layer, "plan", "own")
	if _, err := job.SetLabels(t.Context(), plan, store.ReplaceLabels(map[string]string{"stage": "draft"}), 0, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if _, err := job.List(t.Context(), layer, objects.ListOptions{Prefix: "pl", Text: "la", Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if err := job.Delete(t.Context(), plan, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if err := job.KeepUnretained(t.Context(), plan, objects.Object{}, strings.NewReader("refused"), 7); err != nil {
		t.Fatal(err)
	}
	if err := job.RecordCall(t.Context(), activity.Read, activity.Refused, plan, ""); err != nil {
		t.Fatal(err)
	}
	put(t, s, objects.Files, "plan", "global again")

	type seen struct{ operation, outcome, element, key, query, content, before string }
	got := []seen{}
	for _, call := range calls(t, records) {
		if call.Resource != activity.Files || call.JobRunID != "job" {
			t.Errorf("recorded %+v", call)
		}
		one := seen{operation: call.Operation, outcome: string(call.Outcome), element: call.Element, key: call.Key, query: call.Query}
		if call.Version != nil {
			one.content = recorded(t, s, "run", call.Version)
		}
		if call.Before != nil {
			one.before = recorded(t, s, "run", call.Before)
		}
		got = append(got, one)
	}
	if want := []seen{
		{"read", "retained", "", "plan", "", "global", ""},
		{"write", "retained", "intent/rooms", "plan", "", "own", "global"},
		{"label", "retained", "intent/rooms", "plan", "", "own", "own"},
		{"list", "retained", "intent/rooms", "pl", "la", "", ""},
		{"delete", "retained", "intent/rooms", "plan", "", "", "own"},
		{"write", "unretained", "intent/rooms", "plan", "", "refused", ""},
		{"read", "refused", "intent/rooms", "plan", "", "", ""},
	}; !slices.Equal(got, want) {
		t.Fatalf("recorded\n%+v\nwant\n%+v", got, want)
	}
	deletions, err := records.List(t.Context(), activity.Filter{RunID: "run", Item: calls(t, records)[2].Version.Item, Operation: activity.Delete, Limit: 1})
	if err != nil || len(deletions.Calls) != 1 {
		t.Errorf("filtered deletion: %+v, %v", deletions, err)
	}
	labelled := calls(t, records)[2]
	if object, err := s.Recorded(t.Context(), "run", *labelled.Version); err != nil || object.Labels["stage"] != "draft" || object.Element != "intent/rooms" {
		t.Errorf("the labelled version is %+v, %v", object, err)
	}
	if object, err := s.Recorded(t.Context(), "run", *labelled.Before); err != nil || object.Labels != nil {
		t.Errorf("the version before the labels is %+v, %v", object, err)
	}
	if _, err := s.Recorded(t.Context(), "another", *labelled.Version); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("another run reads the version: %v", err)
	}

	if removed := collect(t, s); removed != 0 {
		t.Errorf("cleanup took %d cited contents", removed)
	}
	if err := records.Forget(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	if removed := collect(t, s); removed != 3 {
		t.Errorf("cleanup took %d contents nothing uses, want 3", removed)
	}
	if stored := blobKeySet(t, files); len(stored) != 1 {
		t.Errorf("%d contents remain, want the global file's", len(stored))
	}
}

// People's changes are recorded nowhere, and keep no replaced revision.
func TestPeopleLeaveNoActivity(t *testing.T) {
	s, database := setup(t)
	put(t, s, objects.Files, "plan", "one")
	put(t, s, objects.Files, "plan", "two")
	read(t, s, objects.Files, "plan")
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		var count int
		err := tx.QueryRow("SELECT (SELECT count(*) FROM ordos_activity)+(SELECT count(*) FROM ordos_resource_revisions)").Scan(&count)
		if err == nil && count != 0 {
			t.Errorf("%d rows recorded", count)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordedReadOfABlobBeingDeleted(t *testing.T) {
	s, database := setup(t)
	job := s.Bind(binding("job"))
	object := put(t, job, layer, "plan", "own")
	version := activity.Version{Item: object.ID, Revision: object.Revision}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO ordos_resource_deletions(blob) VALUES (?)", blobKeyFor(object.ETag))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenRecorded(t.Context(), "run", version, "", objects.Range{Length: -1}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("read of a blob being deleted: %v", err)
	}
}
