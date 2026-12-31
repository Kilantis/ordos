//go:build integration

package outputs_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/outputs"
)

type fixture struct {
	*testing.T
	database *db.Database
	files    *objectstore.Store
	calls    *activity.Store
	items    *outputs.Store
}

func setup(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, objectstore.Schema, outputs.Schema} {
		name, files, err := schema()
		if err == nil {
			err = database.Migrate(t.Context(), name, files)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	blobs, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })
	calls := activity.New(database)
	files := objectstore.New(database, blobs.Files(), calls)
	return &fixture{T: t, database: database, files: files, calls: calls, items: outputs.New(database, files, calls)}
}

func id(n int) string { return fmt.Sprintf("%032x", n) }

func caller(attempt string) activity.Caller {
	return activity.Caller{RunID: "run", JobRunID: attempt, API: activity.Context}
}

func running(context.Context, *sql.Tx) error { return nil }

func (f *fixture) attach(attempt, item, key string) error {
	_, err := f.files.Put(f.Context(), objects.Address{Namespace: outputs.Namespace(attempt, item), Key: key}, objects.Object{Kind: objects.File}, strings.NewReader(key), int64(len(key)), objectstore.PutOptions{})
	return err
}

func (f *fixture) held(attempt, item string) []string {
	f.Helper()
	page, err := f.files.List(f.Context(), outputs.Namespace(attempt, item), objects.ListOptions{Limit: 10})
	if err != nil {
		f.Fatal(err)
	}
	keys := []string{}
	for _, file := range page.Items {
		keys = append(keys, file.Key)
	}
	return keys
}

func TestAddOutput(t *testing.T) {
	f := setup(t)
	if err := f.attach("attempt", id(1), "report.json"); err != nil {
		t.Fatal(err)
	}
	item := outputs.Item{ID: id(1), Name: "findings", Data: json.RawMessage(`{"count":3}`)}
	added, err := f.items.Add(t.Context(), caller("attempt"), running, item)
	if err != nil || added.Outcome != activity.Retained || added.RunID != "run" || added.JobRunID != "attempt" || added.At.IsZero() {
		t.Fatalf("added %+v, %v", added, err)
	}
	// A later step reads what the item held when it was added.
	if err := f.attach("attempt", id(1), "late.json"); !errors.Is(err, objects.ErrReadOnly) {
		t.Errorf("a file joined a closed item: %v", err)
	}
	if again, err := f.items.Add(t.Context(), caller("attempt"), running, item); err != nil || !again.At.Equal(added.At) {
		t.Errorf("repeated: %+v, %v", again, err)
	}
	for name, other := range map[string]struct {
		attempt string
		item    outputs.Item
	}{
		"another name":    {"attempt", outputs.Item{ID: id(1), Name: "other", Data: item.Data}},
		"other data":      {"attempt", outputs.Item{ID: id(1), Name: "findings"}},
		"another attempt": {"attempt-2", item},
	} {
		if _, err := f.items.Add(t.Context(), caller(other.attempt), running, other.item); !errors.Is(err, outputs.ErrTaken) {
			t.Errorf("%s took the ID: %v", name, err)
		}
	}
	if _, err := f.items.Add(t.Context(), caller("attempt"), running, outputs.Item{ID: id(2), Name: "note", Outcome: activity.Unretained}); err != nil {
		t.Fatal(err)
	}
	list, err := f.items.List(t.Context(), "run")
	if err != nil || len(list) != 2 || list[0].Name != "findings" || string(list[0].Data) != `{"count":3}` || list[1].Outcome != activity.Unretained || list[1].Data != nil {
		t.Errorf("listed %+v, %v", list, err)
	}
	if other, err := f.items.List(t.Context(), "other"); err != nil || len(other) != 0 {
		t.Errorf("another run lists %+v, %v", other, err)
	}

	page, err := f.calls.List(t.Context(), activity.Filter{RunID: "run", Resource: activity.Output, Limit: 10})
	var recorded []string
	for _, call := range page.Calls {
		recorded = append(recorded, fmt.Sprint(call.Key, " ", call.Outcome))
	}
	if want := []string{"note unretained", "findings retained", "findings retained"}; err != nil || !slices.Equal(recorded, want) {
		t.Errorf("recorded %q, %v; want %q", recorded, err, want)
	}
}

func TestInvalidOutputs(t *testing.T) {
	f := setup(t)
	for name, item := range map[string]outputs.Item{
		"short ID":      {ID: "ab", Name: "a"},
		"uppercase ID":  {ID: strings.ToUpper(id(255)), Name: "a"},
		"no name":       {ID: id(1)},
		"long name":     {ID: id(1), Name: strings.Repeat("a", 201)},
		"control":       {ID: id(1), Name: "a\nb"},
		"not JSON":      {ID: id(1), Name: "a", Data: json.RawMessage("{")},
		"invalid UTF-8": {ID: id(1), Name: "a", Data: json.RawMessage{34, 255, 34}},
		"large data":    {ID: id(1), Name: "a", Data: json.RawMessage(`"` + strings.Repeat("a", outputs.MaxDataBytes) + `"`)},
	} {
		if _, err := f.items.Add(t.Context(), caller("attempt"), running, item); !errors.Is(err, outputs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ended := errors.New("the job has ended")
	if _, err := f.items.Add(t.Context(), caller("attempt"), func(context.Context, *sql.Tx) error { return ended }, outputs.Item{ID: id(1), Name: "a"}); !errors.Is(err, ended) {
		t.Errorf("an ended job: %v", err)
	}
	for n := range outputs.MaxItems {
		if _, err := f.items.Add(t.Context(), caller("attempt"), running, outputs.Item{ID: id(n), Name: "a"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.items.Add(t.Context(), caller("attempt"), running, outputs.Item{ID: id(outputs.MaxItems), Name: "a"}); !errors.Is(err, outputs.ErrTooMany) {
		t.Errorf("one more output: %v", err)
	}
	if _, err := f.items.Add(t.Context(), caller("attempt-2"), running, outputs.Item{ID: id(outputs.MaxItems), Name: "a"}); err != nil {
		t.Errorf("another attempt: %v", err)
	}
}

func TestCollectAbandonedFiles(t *testing.T) {
	f := setup(t)
	for attempt, item := range map[string]string{"ended": id(1), "running": id(2), "kept": id(3)} {
		if err := f.attach(attempt, item, "file"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.items.Add(t.Context(), caller("kept"), running, outputs.Item{ID: id(3), Name: "a"}); err != nil {
		t.Fatal(err)
	}

	if err := f.database.Write(t.Context(), func(tx *sql.Tx) error {
		for _, attempt := range []string{"ended", "kept"} {
			if err := f.items.Finish(t.Context(), tx, attempt, true); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for attempt, want := range map[string]struct {
		item  string
		files []string
	}{"ended": {id(1), []string{}}, "running": {id(2), []string{"file"}}, "kept": {id(3), []string{"file"}}} {
		if got := f.held(attempt, want.item); !slices.Equal(got, want.files) {
			t.Errorf("%s holds %v, want %v", attempt, got, want.files)
		}
	}
}
