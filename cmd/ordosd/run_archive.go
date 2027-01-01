package main

import (
	"context"
	"database/sql"
	"time"

	"code.kilantis.com/ordos/internal/execution"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/workflow"
)

// runArchiver serializes object transfers outside scheduling and runtime
// reconciliation. Its caller cancels ctx and waits for done before closing stores.
func (s *server) runArchiver(ctx context.Context, wake <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(reconcileBeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-ticker.C:
			}
			s.archiveRunLogs(ctx)
			s.archiveConversations(ctx)
		}
	}()
	return done
}

// closeLog follows confirmed container completion. Rows remain available for
// the run's retention budget until every attempt has stopped sending logs. The
// conversations the attempt left open end with it.
func (l *launcher) closeLog(executionID string) {
	attempt, err := l.engine.GetJobRun(l.lifetime, executionID)
	if err == nil {
		limit := l.maxRunLogBytes
		if l.logLimit != nil {
			limit = l.logLimit()
		}
		err = l.executions.BindRun(l.lifetime, executionID, attempt.Spec.RunID, limit)
	}
	if err == nil {
		err = l.executions.Log(executionID).CloseWith(l.lifetime, l.conversations.CloseTx)
	}
	if err != nil {
		l.log.Error("closing attempt log failed", "attempt", executionID, "reason", err)
		return
	}
	l.wake()
}

// archiveRunLogs retries completed runs independently of runtime availability.
// Advancing the run cursor also skips active runs without revisiting them.
func (s *server) archiveRunLogs(ctx context.Context) {
	after := ""
	for {
		runs, err := s.launcher.executions.PendingArchiveRuns(ctx, after, maxPage)
		if err != nil {
			s.log.Error("listing pending run archives failed", "reason", err)
			return
		}
		for _, runID := range runs {
			if err := s.archiveRun(ctx, runID); err != nil {
				s.log.Error("archiving run logs failed", "run", runID, "reason", err)
			}
		}
		if len(runs) < maxPage {
			return
		}
		after = runs[len(runs)-1]
	}
}

// archiveRun excludes the removal of runs while an archive can still publish log
// objects or progress rows. Removal retains the same lock until it ends.
func (s *server) archiveRun(ctx context.Context, runID string) error {
	s.archives.Lock()
	defer s.archives.Unlock()
	return s.launcher.archiveRun(ctx, runID)
}

func (l *launcher) archiveRun(ctx context.Context, runID string) error {
	run, err := l.engine.GetRun(ctx, runID)
	if err != nil || !run.Status.State.IsTerminal() {
		return err
	}
	// Check all attempts before publishing any archive: closing one attempt
	// does not stop another from causing eviction within the run's budget.
	query := workflow.JobRunQuery{RunID: runID, Limit: maxPage}
	for {
		page, err := l.engine.ListJobRuns(ctx, query)
		if err != nil {
			return err
		}
		for _, attempt := range page.Items {
			closed, err := l.executions.Log(attempt.ID).IsClosed(ctx)
			if err != nil {
				return err
			}
			if !closed {
				return nil
			}
		}
		if page.Next == "" {
			break
		}
		query.Cursor = page.Next
	}
	query.Cursor = ""
	for {
		page, err := l.engine.ListJobRuns(ctx, query)
		if err != nil {
			return err
		}
		for _, attempt := range page.Items {
			if err := execution.Archive(ctx, l.executions.Log(attempt.ID), logfiles.NewStore(l.files, attempt.ID)); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		query.Cursor = page.Next
	}
}

// closeRecoveredLogs uses a successful runtime inventory before closing logs
// left open by a crash. A terminal job record alone does not prove container exit.
func (s *server) closeRecoveredLogs(ctx context.Context, present map[string]bool) {
	after := ""
	for {
		var pending []string
		err := s.database.Read(ctx, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, `SELECT j.id FROM `+workflowTablePrefix+`job_runs j
                LEFT JOIN `+executionTablePrefix+`job_progress p ON p.job_run=j.id
                WHERE j.id>? AND j.state IN ('succeeded','failed','cancelled','interrupted')
                AND (p.job_run IS NULL OR p.log_closed=0) ORDER BY j.id LIMIT ?`, after, maxPage)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					return err
				}
				pending = append(pending, id)
			}
			return rows.Err()
		})
		if err != nil {
			s.log.Error("listing logs to close failed", "reason", err)
			return
		}
		for _, id := range pending {
			if !present[id] && !s.launcher.hasWatch(id) {
				s.launcher.closeLog(id)
			}
		}
		if len(pending) < maxPage {
			return
		}
		after = pending[len(pending)-1]
	}
}
