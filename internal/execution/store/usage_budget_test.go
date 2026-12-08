//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestUsageBudget_AtomicLimitRetainsPricesAndAllowsReplay(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db"))
	store, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	price := execution.ModelPrice{Model: "model", Currency: "EUR", Prices: map[string]string{"input": "2.5"}}
	if err = store.PutModelPrice(t.Context(), price, true); err != nil {
		t.Fatal(err)
	}
	report := func(i int) protocol.UsageReport {
		return protocol.UsageReport{ID: fmt.Sprintf("%032x", i), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "model", Counts: map[string]int64{"input": 10}}}}
	}
	encoded, _ := json.Marshal(report(0))
	tariff, _ := json.Marshal(price)
	size := int64(len(encoded) + len(tariff))
	var accepted atomic.Int32
	var tasks sync.WaitGroup
	for i := range 20 {
		tasks.Go(func() {
			err := store.RecordUsage(t.Context(), "attempt", report(i), true, 2*size)
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, executionstore.ErrUsageFull) {
				t.Errorf("record: %v", err)
			}
		})
	}
	tasks.Wait()
	if accepted.Load() != 2 {
		t.Fatalf("accepted %d reports, want exactly two including tariff bytes", accepted.Load())
	}
	rows, _, err := store.ListUsage(t.Context(), "attempt", 0, 200)
	if err != nil || len(rows) != 2 {
		t.Fatalf("stored: %v %v", rows, err)
	}
	// A fresh store retains the counter; reducing the limit never deletes history.
	store, err = executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RecordUsage(t.Context(), "attempt", report(30), true, 1); !errors.Is(err, executionstore.ErrUsageFull) {
		t.Fatalf("reopened limit: %v", err)
	}
	if err = store.RecordUsage(t.Context(), "attempt", rows[0], false, 1); err != nil {
		t.Fatalf("accepted replay refused: %v", err)
	}
	if err = store.RecordUsage(t.Context(), "attempt", report(30), true, 3*size); err != nil {
		t.Fatalf("raised limit: %v", err)
	}
	if err = store.RecordUsage(t.Context(), "another", report(0), true, size); err != nil {
		t.Fatalf("independent attempt: %v", err)
	}
	if err = store.Log("attempt").Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = store.RecordUsage(t.Context(), "attempt", rows[0], false, 1); err != nil {
		t.Fatalf("replay after closure: %v", err)
	}
	if err = store.RecordUsage(t.Context(), "attempt", report(31), true, 4*size); !errors.Is(err, executionstore.ErrUsageClosed) {
		t.Fatalf("closed usage: %v", err)
	}
}
