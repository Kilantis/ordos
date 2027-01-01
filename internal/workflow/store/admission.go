package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/workflow"
)

func (s *Store[J]) GetAdmission(ctx context.Context, identity workflow.Admission) (workflow.Run, error) {
	var run workflow.Run
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		run, err = s.readAdmission(ctx, tx, identity)
		return err
	})
	return run, err
}

func (s *Store[J]) readAdmission(ctx context.Context, tx *sql.Tx, identity workflow.Admission) (workflow.Run, error) {
	var fingerprint, runID string
	err := tx.QueryRowContext(ctx, "SELECT fingerprint, run FROM "+s.tables.admissions+" WHERE key = ?", identity.Key).Scan(&fingerprint, &runID)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.Run{}, workflow.ErrNoAdmission
	}
	if err != nil {
		return workflow.Run{}, err
	}
	if fingerprint != identity.Fingerprint {
		return workflow.Run{}, workflow.ErrAdmissionConflict
	}
	return scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+" FROM "+s.tables.runs+" WHERE id = ?", runID))
}

type admissionInput struct{}

// WithAdmissionInput attaches the publication of a staged input to this
// admission. Replayed deliveries never publish a second input.
func WithAdmissionInput(ctx context.Context, publish func(context.Context, *sql.Tx) error) context.Context {
	return context.WithValue(ctx, admissionInput{}, publish)
}

// AdmitRun serializes candidate selection with queue departure and other inputs.
// The engine has already decided whether this request is eligible to aggregate.
func (s *Store[J]) AdmitRun(ctx context.Context, admission workflow.RunAdmission[J]) (workflow.Run, error) {
	var accepted workflow.Run
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if admission.Identity != nil {
			existing, err := s.readAdmission(ctx, tx, *admission.Identity)
			if err == nil {
				accepted = existing
				return nil
			}
			if !errors.Is(err, workflow.ErrNoAdmission) {
				return err
			}
		}
		var err error
		accepted, err = s.acceptRun(ctx, tx, admission)
		if err != nil {
			return err
		}
		if publish, ok := ctx.Value(admissionInput{}).(func(context.Context, *sql.Tx) error); ok {
			if err := publish(ctx, tx); err != nil {
				return err
			}
		}
		if admission.Identity != nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO "+s.tables.admissions+" (key, fingerprint, run) VALUES (?, ?, ?)",
				admission.Identity.Key, admission.Identity.Fingerprint, accepted.ID)
		}
		return err
	})
	if err != nil {
		return workflow.Run{}, err
	}
	return accepted, nil
}

func (s *Store[J]) acceptRun(ctx context.Context, tx *sql.Tx, admission workflow.RunAdmission[J]) (workflow.Run, error) {
	run := admission.Run
	if admission.Aggregate {
		if len(run.Spec.Events) != 1 || run.Spec.Events[0].Name == "" {
			return workflow.Run{}, fmt.Errorf("aggregating a run requires one named event")
		}
		row := tx.QueryRowContext(ctx,
			"SELECT "+runColumns+" FROM "+s.tables.runs+" r WHERE workflow = ? AND workflow_revision = ?"+
				" AND element_type = ? AND element_id = ? AND state = ?"+
				" AND start_step = '' AND handover_run IS NULL AND pending_end IS NULL"+
				" AND EXISTS (SELECT 1 FROM json_each(r.events) e WHERE json_extract(e.value, '$.Name') = ?) ORDER BY rowid LIMIT 1",
			run.Spec.WorkflowID, run.Spec.WorkflowRevision, run.Spec.Element.Type, run.Spec.Element.ID,
			string(workflow.RunQueued), run.Spec.Events[0].Name)
		waiting, err := scanRun(row)
		if err == nil {
			events := append(waiting.Spec.Events, run.Spec.Events[0])
			content := 0
			for _, event := range events {
				content += len(event.Content)
			}
			if content > admission.MaxContent {
				return workflow.Run{}, workflow.ErrRunFull
			}
			encoded, err := writeJSON(events)
			if err != nil {
				return workflow.Run{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.tables.runs+" SET events = ? WHERE id = ?", encoded, waiting.ID); err != nil {
				return workflow.Run{}, err
			}
			waiting.Spec.Events = events
			return waiting, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return workflow.Run{}, err
		}
	}
	if err := s.insertRun(ctx, tx, &run, admission.Definition); err != nil {
		return workflow.Run{}, err
	}
	return run, nil
}
