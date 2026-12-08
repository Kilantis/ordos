//go:build integration

package reporting_test

import (
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestUsage_ThreeAgentPassesAccumulateWithinOneJob(t *testing.T) {
	f := setup(t)
	f.attempt(t, "development", "development", "ACME-123", time.Now().UTC())
	reports := []protocol.UsageReport{
		tokens('a', "sonnet", 100, 20, 10),
		tokens('b', "astra", 200, 30, 20),
		tokens('c', "sonnet", 300, 40, 30),
	}
	for _, report := range reports {
		if err := f.usage.RecordUsage(t.Context(), "development-job", report, true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	// A network retry of the same report must not add the third pass twice.
	if err := f.usage.RecordUsage(t.Context(), "development-job", reports[2], true, 16<<20); err != nil {
		t.Fatal(err)
	}
	summary, err := f.reports.Summary(t.Context(), "development", "development-job")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Tokens != "660" {
		t.Fatalf("all three input/output totals must be retained: %+v", summary)
	}
	got := map[string]string{}
	for _, line := range summary.Lines {
		got[line.Model+"/"+line.Category] = line.Quantity
	}
	want := map[string]string{
		"sonnet/input": "340", "sonnet/cached-input": "60", "sonnet/output": "40",
		"astra/input": "170", "astra/cached-input": "30", "astra/output": "20",
	}
	for key, quantity := range want {
		if got[key] != quantity {
			t.Fatalf("%s: got %s, want %s", key, got[key], quantity)
		}
	}
	stored, _, err := f.reports.UsageRecords(t.Context(), "development-job", 0, 10)
	if err != nil || len(stored) != 3 {
		t.Fatalf("expected three distinct reports: %d, %v", len(stored), err)
	}
}
