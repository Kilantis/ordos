//go:build integration

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/selftest"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestRunArchive_WaitsForRunCompletionAndAllLogClosures(t *testing.T) {
	l, database := recoveryLauncher(t)
	if err := l.executions.BindRun(t.Context(), "attempt", "run", l.maxRunLogBytes); err != nil {
		t.Fatal(err)
	}
	batch := protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{{Type: protocol.OutputRecord, Text: "retained output"}}}
	if _, err := l.executions.Log("attempt").Add(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	// Model the interval after attempt completion but before run completion.
	recoverySQL(t, database, `UPDATE ordos_job_runs SET state='succeeded' WHERE id='attempt'`)
	l.closeLog("attempt")
	s := &server{launcher: l, engine: l.engine, log: l.log}
	s.archiveRunLogs(t.Context())
	progress, err := l.executions.Log("attempt").Progress(t.Context())
	if err != nil || progress.LogArchived {
		t.Fatalf("running run archived: %+v, %v", progress, err)
	}
	closed, err := l.executions.Log("attempt").IsClosed(t.Context())
	if err != nil || !closed {
		t.Fatalf("finished attempt not closed: %t, %v", closed, err)
	}
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = "second"
	second.Spec.Attempt = 2
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{second}); err != nil {
		t.Fatal(err)
	}
	if err := runs.EndRun(t.Context(), "run", workflow.RunSucceeded, workflow.Result{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.archiveRunLogs(t.Context())
	progress, err = l.executions.Log("attempt").Progress(t.Context())
	if err != nil || progress.LogArchived {
		t.Fatalf("another open log did not block archive: %+v, %v", progress, err)
	}
	l.closeLog("second")
	// Already closed logs can archive after restart even if the runtime is down.
	s.archiveRunLogs(t.Context())
	for _, id := range []string{"attempt", "second"} {
		progress, err := l.executions.Log(id).Progress(t.Context())
		if err != nil || !progress.LogArchived {
			t.Fatalf("completed run log %s not archived: %+v, %v", id, progress, err)
		}
	}
}

func TestRunArchive_RetriesStorageFailureWithoutRuntime(t *testing.T) {
	l, database := recoveryLauncher(t)
	if !l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
		t.Fatal("settle")
	}
	l.closeLog("attempt")
	recoverySQL(t, database, `UPDATE ordos_workflow_runs SET state='succeeded' WHERE id='run'`)
	working := l.files
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	l.files = disk.Files()
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	s := &server{launcher: l, engine: l.engine, log: l.log}
	s.archiveRunLogs(t.Context())
	progress, err := l.executions.Log("attempt").Progress(t.Context())
	if err != nil || progress.LogArchived {
		t.Fatalf("failed archive marked complete: %+v, %v", progress, err)
	}
	l.files = working
	s.archiveRunLogs(t.Context())
	progress, err = l.executions.Log("attempt").Progress(t.Context())
	if err != nil || !progress.LogArchived {
		t.Fatalf("archive retry failed: %+v, %v", progress, err)
	}
}

func TestRunArchive_RetriesCleanupAfterPublication(t *testing.T) {
	l, database := recoveryLauncher(t)
	if err := l.executions.BindRun(t.Context(), "attempt", "run", l.maxRunLogBytes); err != nil {
		t.Fatal(err)
	}
	batch := protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{{Type: protocol.OutputRecord, Text: "preserved"}}}
	if _, err := l.executions.Log("attempt").Add(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if !l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
		t.Fatal("settle")
	}
	l.closeLog("attempt")
	recoverySQL(t, database, `CREATE TRIGGER refuse_log_cleanup BEFORE DELETE ON ordos_job_log BEGIN SELECT RAISE(ABORT, 'cleanup unavailable'); END`)
	s := &server{launcher: l, engine: l.engine, log: l.log}
	s.archiveRunLogs(t.Context())
	progress, err := l.executions.Log("attempt").Progress(t.Context())
	if err != nil || !progress.LogArchived {
		t.Fatalf("archive not published before cleanup failure: %+v, %v", progress, err)
	}
	pending, err := l.executions.PendingArchiveRuns(t.Context(), "", maxPage)
	if err != nil || len(pending) != 1 {
		t.Fatalf("cleanup failure lost from retry queue: %v, %v", pending, err)
	}
	recoverySQL(t, database, `DROP TRIGGER refuse_log_cleanup`)
	s.archiveRunLogs(t.Context())
	pending, err = l.executions.PendingArchiveRuns(t.Context(), "", maxPage)
	if err != nil || len(pending) != 0 {
		t.Fatalf("published archive cleanup not retried: %v, %v", pending, err)
	}
}

// pauseArchiveStore holds the archive after it has read the attempt IDs but
// before it opens their logs, while cleanup tries to delete the same run.
type pauseArchiveStore struct {
	workflow.Store[definitions.Job]
	lists   int
	ready   chan struct{}
	release chan struct{}
}

func (s *pauseArchiveStore) ListJobRuns(ctx context.Context, query workflow.JobRunQuery) (workflow.Page[workflow.JobRun[definitions.Job]], error) {
	page, err := s.Store.ListJobRuns(ctx, query)
	s.lists++
	if s.lists == 2 {
		close(s.ready)
		select {
		case <-s.release:
		case <-ctx.Done():
			return page, ctx.Err()
		}
	}
	return page, err
}

func TestRunArchive_SelftestCleanupWaitsForArchive(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.workflows.PutReservedWorkflow(t.Context(), selftest.WorkflowID, selftest.Definition("")); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{
		WorkflowID: selftest.WorkflowID, Element: workflow.Element{Type: selftest.ElementType, ID: "archive-cleanup"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.engine.RunScheduler(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	attempts, err := s.checker.attempts(t.Context(), run.ID)
	if err != nil || len(attempts) == 0 {
		t.Fatalf("attempts = %v, %v", attempts, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	paused := &pauseArchiveStore{Store: s.workflows, ready: make(chan struct{}), release: make(chan struct{})}
	s.launcher.engine = workflow.New[definitions.Job](nil, paused, workflow.Config{})
	archived := make(chan struct{})
	go func() { defer close(archived); s.archiveRunLogs(ctx) }()
	select {
	case <-paused.ready:
	case <-ctx.Done():
		t.Fatal("archive did not reach its publication step")
	}
	removed := make(chan selftest.Report, 1)
	go func() {
		report := selftest.Report{RunID: run.ID}
		s.checker.remove(ctx, &report)
		removed <- report
	}()
	select {
	case report := <-removed:
		t.Errorf("cleanup completed while archive could still publish: %+v", report)
		removed <- report
	case <-time.After(50 * time.Millisecond):
	}
	close(paused.release)
	select {
	case <-archived:
	case <-ctx.Done():
		t.Fatal("archive did not finish")
	}
	select {
	case report := <-removed:
		if !report.Removed {
			t.Fatalf("cleanup failed: %+v", report)
		}
	case <-ctx.Done():
		t.Fatal("cleanup did not finish")
	}
	for _, attempt := range attempts {
		reader, _, err := s.launcher.files.Read(t.Context(), "log/"+attempt.ID)
		if reader != nil {
			reader.Close()
		}
		if !errors.Is(err, blobstore.ErrNotFound) {
			t.Errorf("archive republished deleted log %s: %v", attempt.ID, err)
		}
		closed, err := s.executions.Log(attempt.ID).IsClosed(t.Context())
		if err != nil || closed {
			t.Errorf("archive recreated deleted progress %s: closed=%t, %v", attempt.ID, closed, err)
		}
	}
}
