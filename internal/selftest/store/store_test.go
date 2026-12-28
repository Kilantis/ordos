//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/selftest"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
)

var began = time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)

func openReports(t *testing.T) *selfteststore.Store {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, schema, err := selfteststore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	store, err := selfteststore.New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// Two checks would claim the same reserved lane, so the stored report
// arbitrates: a second one is refused until the first settles.
func TestBegin_RefusesASecondRunningCheck(t *testing.T) {
	store := openReports(t)
	first := selftest.NewReport("first", selftest.DefaultImage, began)
	if err := store.Begin(t.Context(), first); err != nil {
		t.Fatalf("begin the first check: %v", err)
	}
	second := selftest.NewReport("second", selftest.DefaultImage, began)
	if err := store.Begin(t.Context(), second); !errors.Is(err, selfteststore.ErrCheckRunning) {
		t.Fatalf("begin a concurrent check: got %v, want ErrCheckRunning", err)
	}

	first.Settle(began.Add(time.Minute))
	if err := store.Save(t.Context(), first); err != nil {
		t.Fatalf("save the settled check: %v", err)
	}
	if err := store.Begin(t.Context(), second); err != nil {
		t.Fatalf("begin a check after the previous settled: %v", err)
	}
	stored, err := store.Get(t.Context())
	if err != nil {
		t.Fatalf("read the latest check: %v", err)
	}
	if stored.ID != "second" {
		t.Errorf("latest check = %s, want the new one to replace the previous report", stored.ID)
	}
}

// A watcher that finishes late must not overwrite the check that replaced it.
func TestSave_IgnoresASupersededReport(t *testing.T) {
	store := openReports(t)
	previous := selftest.NewReport("previous", selftest.DefaultImage, began)
	if err := store.Begin(t.Context(), previous); err != nil {
		t.Fatalf("begin the first check: %v", err)
	}
	previous.Settle(began.Add(time.Minute))
	if err := store.Save(t.Context(), previous); err != nil {
		t.Fatalf("settle the first check: %v", err)
	}
	current := selftest.NewReport("current", selftest.DefaultImage, began.Add(time.Hour))
	if err := store.Begin(t.Context(), current); err != nil {
		t.Fatalf("begin the second check: %v", err)
	}

	previous.RemovalDetail = "late writer"
	if err := store.Save(t.Context(), previous); err != nil {
		t.Fatalf("save the superseded report: %v", err)
	}

	stored, err := store.Get(t.Context())
	if err != nil {
		t.Fatalf("read the latest check: %v", err)
	}
	if stored.ID != "current" || stored.RemovalDetail != "" {
		t.Errorf("latest check = %+v, want the running check untouched", stored)
	}
}

// A restart must not leave a report claiming a check is still in progress,
// which would block every later check.
func TestInterrupt_SettlesACheckLeftRunning(t *testing.T) {
	store := openReports(t)
	if _, err := store.Interrupt(t.Context(), began); !errors.Is(err, selfteststore.ErrNoReport) {
		t.Fatalf("interrupt without a check: got %v, want ErrNoReport", err)
	}
	running := selftest.NewReport("check", selftest.DefaultImage, began)
	running.RunID = "run-one"
	if err := store.Begin(t.Context(), running); err != nil {
		t.Fatalf("begin the check: %v", err)
	}

	interrupted, err := store.Interrupt(t.Context(), began.Add(time.Minute))
	if err != nil {
		t.Fatalf("interrupt the check: %v", err)
	}
	if interrupted.State != selftest.Interrupted || interrupted.RunID != "run-one" {
		t.Errorf("interrupted check = %+v, want an interrupted report naming its run", interrupted)
	}
	for _, stage := range interrupted.Stages {
		if stage.State == selftest.Pending {
			t.Errorf("stage %s is still pending after an interruption", stage.Name)
		}
	}
	if _, err := store.Interrupt(t.Context(), began.Add(time.Minute)); !errors.Is(err, selfteststore.ErrNoReport) {
		t.Errorf("interrupt a settled check: got %v, want ErrNoReport", err)
	}
	if err := store.Begin(t.Context(), selftest.NewReport("next", selftest.DefaultImage, began)); err != nil {
		t.Errorf("begin a check after an interruption: %v", err)
	}
}
