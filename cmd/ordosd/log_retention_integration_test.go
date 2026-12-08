//go:build integration

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestRunLogs_RetainLatestAcrossAttemptsAndKeepArchiveOffsets(t *testing.T) {
	l, database := recoveryLauncher(t)
	first, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = "other-attempt"
	second.Spec.JobName = "other-job"
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{second}); err != nil {
		t.Fatal(err)
	}
	// Thirty-two valid JSONL records fill the smallest supported 1 MiB policy.
	output := func(text string) protocol.Record {
		record := protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Text: text}
		encoded, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		record.Text = strings.Repeat(text, (1<<15)-len(encoded))
		return record
	}
	s := &server{engine: l.engine, launcher: l, executions: l.executions, log: l.log}
	config := configuration.Defaults()
	config.LogMaxRunMiB = 1
	s.runtimeSettings = &runtimeSettings{server: s}
	s.runtimeSettings.current.Store(&config)
	jobs := &jobsPort{server: s}
	logs := &logsPort{server: s}
	batch := func(text string) protocol.Batch {
		return protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"true"}}, output(text)}}
	}
	send := func(id, text string, firstNumber int) {
		t.Helper()
		for i := range 32 {
			b := protocol.Batch{Attempt: 1, Number: firstNumber + i, Records: []protocol.Record{output(text)}}
			if b.Number == 1 {
				b = batch(text)
			}
			if err := jobs.AcceptRecords(t.Context(), id, b); err != nil {
				t.Fatal(err)
			}
		}
	}
	original := batch("a")
	send(first.ID, "a", 1)
	status := 7
	if err := jobs.RecordOutcome(t.Context(), first.ID, protocol.Outcome{Status: &status}); err != nil {
		t.Fatal(err)
	}
	send(second.ID, "b", 1)
	firstPage, err := logs.ReadLog(t.Context(), first.ID, api.LogQuery{Limit: 20})
	if err != nil || firstPage.First != 33 || firstPage.Next != 33 || len(firstPage.Records) != 0 {
		t.Fatalf("second job did not evict oldest run records: %+v, %v", firstPage, err)
	}
	send(second.ID, "c", 33)
	read := func(after int) api.LogPage {
		t.Helper()
		page, err := logs.ReadLog(t.Context(), second.ID, api.LogQuery{After: after, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := read(0)
	if page.First != 33 || page.Next != 34 || page.Closed || page.Archived || len(page.Records) != 1 || page.Records[0].Text != output("c").Text {
		t.Fatalf("live retained page = %+v", page)
	}
	if err := jobs.AcceptRecords(t.Context(), first.ID, original); err != nil {
		t.Fatalf("replay of pruned batch refused: %v", err)
	}
	if afterReplay := read(0); !reflect.DeepEqual(afterReplay, page) {
		t.Fatalf("pruned replay changed retained log: before=%+v after=%+v", page, afterReplay)
	}
	for _, attempt := range []workflow.JobRun[definitions.Job]{first, second} {
		current, err := l.engine.GetJobRun(t.Context(), attempt.ID)
		if err != nil || current.Status.State != attempt.Status.State || current.Status.Result != attempt.Status.Result {
			t.Fatalf("retention changed job outcome: %+v, %v", current.Status, err)
		}
	}
	progress, err := l.executions.Log(first.ID).Progress(t.Context())
	if err != nil || progress.Outcome == nil || progress.Outcome.Status == nil || *progress.Outcome.Status != 7 {
		t.Fatalf("retention lost worker outcome: %+v, %v", progress, err)
	}
	for _, attempt := range []workflow.JobRun[definitions.Job]{first, second} {
		if err := l.executions.Log(attempt.ID).Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	closed := read(0)
	if !closed.Closed || closed.Archived || closed.First != 33 || closed.Next != 34 {
		t.Fatalf("closed page before archive = %+v", closed)
	}
	for _, attempt := range []workflow.JobRun[definitions.Job]{first, second} {
		if err := execution.Archive(t.Context(), l.executions.Log(attempt.ID), logfiles.NewStore(l.files, attempt.ID)); err != nil {
			t.Fatal(err)
		}
	}
	archived := read(0)
	if !archived.Closed || !archived.Archived || archived.First != 33 || archived.Next != 34 || !reflect.DeepEqual(archived.Records, page.Records) {
		t.Fatalf("archival changed retained cursor/content: %+v", archived)
	}
	afterOffset := archived.Next
	for range 31 {
		page := read(afterOffset)
		if page.First != 33 || page.Next != afterOffset+1 || len(page.Records) != 1 || page.Records[0].Text != output("c").Text {
			t.Fatalf("invalid archive page at offset %d", afterOffset)
		}
		afterOffset = page.Next
	}
	if end := read(afterOffset); end.Next != 65 || len(end.Records) != 0 || !end.Closed {
		t.Fatalf("archive EOF = %+v", end)
	}
}
