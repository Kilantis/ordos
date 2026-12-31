package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/workflow"
)

const lifecyclePage = 100

// applyLifecycle deletes what the project's rules match.
func (s *server) applyLifecycle(ctx context.Context) {
	sweep, cancel, settings := s.runtimeSettings.beginSweep(ctx)
	defer cancel()
	removed := map[lifecycle.Kind]int{}
	for _, rule := range settings.Lifecycle.Rules {
		count, err := s.applyRule(sweep, rule, time.Now())
		removed[rule.Kind] += count
		if sweep.Err() != nil {
			break
		}
		if err != nil {
			s.log.Error("applying a lifecycle rule failed", "kind", rule.Kind, "reason", err)
		}
	}
	for kind, count := range removed {
		if count > 0 {
			s.log.Info("the lifecycle removed items", "kind", kind, "count", count)
		}
	}
	if err := s.items.RemoveUnusedInputs(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("removing the unused inputs of deleted runs failed", "reason", err)
	}
	if err := s.items.CollectLogs(ctx, lifecyclePage, func(ctx context.Context, job string) error {
		return s.removeArchives(ctx, []string{job})
	}); err != nil && ctx.Err() == nil {
		s.log.Error("removing log archives failed", "reason", err)
	}
}

// applyRule returns how many items it removed. An item that cannot be removed
// does not keep the others.
func (s *server) applyRule(ctx context.Context, rule lifecycle.Rule, now time.Time) (int, error) {
	count := 0
	if rule.Kind == lifecycle.Audit {
		for {
			removed, err := s.items.RemoveAudit(ctx, rule, now, lifecyclePage)
			if count += removed; err != nil || removed < lifecyclePage {
				return count, err
			}
		}
	}
	var failures []error
	for after := ""; ; {
		items, err := s.items.Page(ctx, rule, now, after, lifecyclePage)
		if err != nil {
			return count, errors.Join(append(failures, err)...)
		}
		for _, item := range items {
			check := func(ctx context.Context, tx *sql.Tx) error { return s.items.CheckTx(ctx, tx, rule, now, item) }
			switch err := s.removeItem(ctx, rule.Kind, item, check); {
			case ctx.Err() != nil:
				return count, ctx.Err()
			case err == nil:
				count++
			case !errors.Is(err, lifecycle.ErrKept):
				failures = append(failures, fmt.Errorf("%s: %w", item, err))
			}
		}
		if len(items) < lifecyclePage {
			return count, errors.Join(failures...)
		}
		after = items[len(items)-1]
	}
}

// removeItem deletes an item if check, called in the transaction that deletes
// it, still allows it.
func (s *server) removeItem(ctx context.Context, kind lifecycle.Kind, item string, check func(context.Context, *sql.Tx) error) error {
	switch kind {
	case lifecycle.Context:
		return s.removeContext(ctx, item, check)
	case lifecycle.Memory, lifecycle.Knowledge:
		entries := s.corpus.For("ordos", activity.Caller{}, check)
		_, err := entries.Delete(ctx, corpusstore.View{Collection: corpus.Collection(kind)}, item, corpusstore.Condition{})
		return err
	case lifecycle.Files:
		return s.objects.Bind(objectstore.Binding{Guard: check}).Delete(ctx, objects.Address{Namespace: objects.Files, Key: item}, objects.Condition{})
	case lifecycle.Scratch, lifecycle.Logs, lifecycle.Conversations, lifecycle.Unretained:
		return s.database.Write(ctx, func(tx *sql.Tx) error {
			if err := check(ctx, tx); err != nil {
				return err
			}
			switch kind {
			case lifecycle.Logs:
				return s.items.RemoveLogsTx(ctx, tx, item)
			case lifecycle.Conversations:
				return s.conversations.RemoveTx(ctx, tx, item)
			case lifecycle.Unretained:
				return s.activity.RemoveUnretainedTx(ctx, tx, item)
			}
			return s.objects.Remove(ctx, tx, objects.Scratch(item))
		})
	case lifecycle.Runs, lifecycle.Trials:
		return s.removeRun(ctx, item, check)
	}
	return fmt.Errorf("the lifecycle cannot remove %s", kind)
}

// removeContext forgets what the runs of an element left to it. The runs stay,
// with the list of their outputs.
func (s *server) removeContext(ctx context.Context, element string, check func(context.Context, *sql.Tx) error) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := check(ctx, tx); err != nil {
			return err
		}
		runs, err := s.items.OutputRunsTx(ctx, tx, element)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := s.outputs.RemoveContentTx(ctx, tx, run); err != nil {
				return err
			}
		}
		return s.removeLayers(ctx, tx, element)
	})
}

func (s *server) removeLayers(ctx context.Context, tx *sql.Tx, element string) error {
	if err := s.corpus.RemoveLayerTx(ctx, tx, element); err != nil {
		return err
	}
	return s.objects.Remove(ctx, tx, objects.Layer(element))
}

func (s *server) removeArchives(ctx context.Context, attempts []string) error {
	left, err := logfiles.RemoveAttempts(ctx, s.launcher.files, attempts)
	if err == nil && len(left) > 0 {
		s.log.Warn("log archives could not be deleted", "archives", left)
		err = errArchivesLeft(len(left))
	}
	return err
}

// errArchivesLeft counts the log archives that storage could not delete.
type errArchivesLeft int

func (e errArchivesLeft) Error() string {
	return fmt.Sprintf("%d log archive(s) could not be deleted", int(e))
}

// removeRun deletes a finished run with all that belongs to it: its jobs, logs,
// activity, inputs, outputs and scratch files, and for a trial its element and
// its conversations.
// Installation checks pass a nil guard and remove archives synchronously.
func (s *server) removeRun(ctx context.Context, runID string, check func(context.Context, *sql.Tx) error) error {
	// An archive in progress would outlive the run.
	s.archives.Lock()
	defer s.archives.Unlock()

	run, err := s.engine.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if !run.Status.State.IsTerminal() {
		return fmt.Errorf("the run %s has not ended", runID)
	}
	listed, err := s.attempts(ctx, workflow.JobRunQuery{RunID: runID})
	if err != nil {
		return err
	}
	attempts := make([]string, len(listed))
	for at, attempt := range listed {
		attempts[at] = attempt.ID
	}
	if check == nil {
		for page := range slices.Chunk(attempts, lifecyclePage) {
			if err := s.removeArchives(ctx, page); err != nil {
				return err
			}
		}
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if check != nil {
			if err := check(ctx, tx); err != nil {
				return err
			}
			if err := s.items.RemoveLogsTx(ctx, tx, runID); err != nil {
				return err
			}
		}
		removals := []func() error{
			func() error { return s.activity.ForgetTx(ctx, tx, runID) },
			func() error { return s.executions.DeleteRunTx(ctx, tx, runID, attempts) },
			func() error { return s.vault.DeleteAttemptValuesTx(ctx, tx, attempts) },
			func() error { return s.outputs.RemoveTx(ctx, tx, runID) },
			func() error { return s.objects.Remove(ctx, tx, objects.Scratch(runID)) },
			func() error { return s.workflows.DeleteRunTx(ctx, tx, runID) },
		}
		if run.Spec.Trial != nil {
			removals = append(removals,
				func() error { return s.conversations.RemoveRunTx(ctx, tx, runID) },
				func() error { return s.objects.Remove(ctx, tx, trialAssetsNamespace(runID)) },
				func() error { return s.removeLayers(ctx, tx, run.Spec.Element.String()) },
				func() error { return s.elementRecords.RemoveTx(ctx, tx, run.Spec.Element.Type, run.Spec.Element.ID) })
		}
		for _, remove := range removals {
			if err := remove(); err != nil {
				return err
			}
		}
		return nil
	})
}
