//go:build integration

package store_test

import (
	"code.kilantis.com/ordos/internal/workflow"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHistory_ProblemsBeforePagination(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	entries := []workflow.HistoryEntry{
		{At: began, Kind: workflow.HistoryRunCreated},
		{At: began, Kind: workflow.HistoryJobRunEnded, Detail: "succeeded"},
		{At: began, Kind: workflow.HistoryJobRunEnded, Detail: "failed"},
		{At: began, Kind: workflow.HistoryJobRunRetried},
		{At: began, Kind: workflow.HistoryRunEnded, Detail: "succeeded"},
		{At: began, Kind: workflow.HistoryRunPaused},
		{At: began, Kind: workflow.HistoryStepStopped, StepEntry: 1},
		{At: began, Kind: workflow.HistoryStepStopped, StepEntry: 1},
		{At: began, Kind: workflow.HistoryStepStopped, StepEntry: 2},
	}
	for _, entry := range entries {
		if err := store.AppendHistory(t.Context(), "one", entry); err != nil {
			t.Fatal(err)
		}
	}
	var got []workflow.HistoryKind
	cursor := ""
	for i := 0; ; i++ {
		if i > len(entries) {
			t.Fatal("pagination did not finish")
		}
		page, err := store.ListHistory(t.Context(), "one", workflow.HistoryQuery{ProblemsOnly: true, Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Items {
			got = append(got, entry.Kind)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	want := []workflow.HistoryKind{workflow.HistoryJobRunEnded, workflow.HistoryJobRunRetried, workflow.HistoryRunPaused, workflow.HistoryStepStopped, workflow.HistoryStepStopped}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %v, want %v", got, want)
	}
}
