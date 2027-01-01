//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/configuration"
	configurationstore "code.kilantis.com/ordos/internal/configuration/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

func TestStore_PatchAtomicAndPersistent(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := configurationstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	store, err := configurationstore.New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(t.Context())
	if err != nil || !reflect.DeepEqual(got, configuration.Defaults()) {
		t.Fatalf("defaults = %+v %v", got, err)
	}
	capacity, limit := 8, int64(128)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, patch := range []configuration.Patch{{MaxConcurrentJobs: &capacity}, {ArtifactMaxMiB: &limit}} {
		wg.Go(func() { _, err := store.Patch(t.Context(), patch); errs <- err })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	reopened, err := configurationstore.New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Get(t.Context())
	if err != nil || got.MaxConcurrentJobs != capacity || got.ArtifactMaxMiB != limit {
		t.Fatalf("lost concurrent patch = %+v %v", got, err)
	}
	rejected := errors.New("related update refused")
	store.SetUpdater(func(context.Context, *sql.Tx, configuration.Settings) error { return rejected })
	capacity = 12
	if _, err = store.Patch(t.Context(), configuration.Patch{MaxConcurrentJobs: &capacity}); !errors.Is(err, rejected) {
		t.Fatalf("updater failure = %v", err)
	}
	after, err := reopened.Get(t.Context())
	if err != nil || !reflect.DeepEqual(after, got) {
		t.Fatalf("failed transaction changed settings: %+v %v", after, err)
	}
}
