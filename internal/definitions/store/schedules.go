package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/schedule"
)

// ScheduleDefinitionsAt reads schedules and subscriptions from the last
// publication before at. A publication during the scheduling window applies
// to future occurrences.
func (s *Store) ScheduleDefinitionsAt(ctx context.Context, at time.Time) ([]definitions.HookEndpoint, map[schedule.Trigger][]schedule.Subscriber, error) {
	var endpoints []definitions.HookEndpoint
	var subscribers map[schedule.Trigger][]schedule.Subscriber
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var version int64
		// Compare against the start of the minute without an RFC3339 suffix.
		// Every timestamp within that minute, with or without fractional seconds,
		// sorts after this prefix.
		err := tx.QueryRowContext(ctx, "SELECT number FROM "+s.prefix+"definitions_versions WHERE published_at < ? ORDER BY number DESC LIMIT 1",
			at.UTC().Format("2006-01-02T15:04:05")).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		endpoints, err = s.scheduleEndpoints(ctx, tx, version)
		if err != nil || len(endpoints) == 0 {
			return err
		}
		subscribers, err = s.scheduleSubscribers(ctx, tx, version, nil)
		return err
	})
	return endpoints, subscribers, err
}

func (s *Store) scheduleSubscribers(ctx context.Context, tx *sql.Tx, version int64, key *schedule.Trigger) (map[schedule.Trigger][]schedule.Subscriber, error) {
	query := "SELECT w.workflow_id, json_extract(t.value, '$.Endpoint'), json_extract(t.value, '$.Trigger')," +
		" coalesce(json_extract(t.value, '$.Step'), '') FROM " + s.prefix + "definitions_version_workflows w," +
		" json_each(json_extract(w.spec, '$.Triggers')) t WHERE w.version = ?"
	args := []any{version}
	if key != nil {
		query += " AND json_extract(t.value, '$.Endpoint') = ? AND json_extract(t.value, '$.Trigger') = ?"
		args = append(args, key.Endpoint, key.Name)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY w.workflow_id, CAST(t.key AS INTEGER)", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subscribers := make(map[schedule.Trigger][]schedule.Subscriber)
	for rows.Next() {
		var trigger schedule.Trigger
		var subscriber schedule.Subscriber
		if err := rows.Scan(&subscriber.Workflow, &trigger.Endpoint, &trigger.Name, &subscriber.Step); err != nil {
			return nil, err
		}
		subscribers[trigger] = append(subscribers[trigger], subscriber)
	}
	return subscribers, rows.Err()
}

func (s *Store) scheduleEndpoints(ctx context.Context, tx *sql.Tx, version int64) ([]definitions.HookEndpoint, error) {
	rows, err := tx.QueryContext(ctx, "SELECT trigger_id, revision, definition FROM "+s.prefix+"definitions_version_triggers"+
		" WHERE version = ? AND json_extract(definition, '$.source') = ? ORDER BY trigger_id", version, definitions.ScheduleSource)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var endpoints []definitions.HookEndpoint
	for rows.Next() {
		endpoint, err := readEndpoint(rows)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, rows.Err()
}

// RecordScheduleOccurrences atomically records each occurrence with its entire
// subscriber list. The write checks the live pause state before adding any
// occurrence. A repeated observation keeps the existing delivery rows.
func (s *Store) RecordScheduleOccurrences(ctx context.Context, occurrences []schedule.Occurrence) error {
	if len(occurrences) == 0 {
		return nil
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		for _, occurrence := range occurrences {
			var id int64
			err := tx.QueryRowContext(ctx, "INSERT INTO "+s.prefix+"schedule_occurrences"+
				" (endpoint, trigger_name, scheduled_at, timezone, element_type, element_id) SELECT ?, ?, ?, ?, ?, ?"+
				" WHERE NOT EXISTS (SELECT 1 FROM "+s.prefix+"schedule_state WHERE endpoint = ? AND trigger_name = ? AND (paused = 1 OR changed_at >= ?))"+
				" ON CONFLICT (endpoint, trigger_name, scheduled_at) DO NOTHING RETURNING id",
				occurrence.Endpoint, occurrence.Name, occurrence.At.Unix(), occurrence.Timezone, occurrence.Element.Type, occurrence.Element.ID,
				occurrence.Endpoint, occurrence.Name, occurrence.At.Unix()).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			for _, subscriber := range occurrence.Subscribers {
				if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"schedule_deliveries"+
					" (occurrence, workflow, start_step, next_attempt_at) VALUES (?, ?, ?, ?)",
					id, subscriber.Workflow, subscriber.Step, occurrence.At.Unix()); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// DueScheduleDeliveries reads a bounded batch of pending run requests.
func (s *Store) DueScheduleDeliveries(ctx context.Context, at time.Time, limit int) ([]schedule.Delivery, error) {
	var deliveries []schedule.Delivery
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT o.id, o.endpoint, o.trigger_name, o.scheduled_at, o.timezone, o.element_type, o.element_id,"+
			" d.workflow, d.start_step, d.attempts FROM "+s.prefix+"schedule_deliveries d"+
			" JOIN "+s.prefix+"schedule_occurrences o ON o.id = d.occurrence"+
			" WHERE d.run_id IS NULL AND d.refusal IS NULL AND d.next_attempt_at <= ?"+
			" ORDER BY d.next_attempt_at, d.occurrence, d.workflow LIMIT ?", at.Unix(), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var delivery schedule.Delivery
			var at int64
			if err := rows.Scan(&delivery.OccurrenceID, &delivery.Endpoint, &delivery.Name, &at, &delivery.Timezone,
				&delivery.Element.Type, &delivery.Element.ID, &delivery.Workflow, &delivery.Step, &delivery.Attempts); err != nil {
				return err
			}
			delivery.At = time.Unix(at, 0).UTC()
			deliveries = append(deliveries, delivery)
		}
		return rows.Err()
	})
	return deliveries, err
}

// RetryScheduleDelivery defers a transient admission failure.
func (s *Store) RetryScheduleDelivery(ctx context.Context, delivery schedule.Delivery, at time.Time) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE "+s.prefix+"schedule_deliveries SET attempts = attempts + 1, next_attempt_at = ?"+
			" WHERE occurrence = ? AND workflow = ? AND run_id IS NULL AND refusal IS NULL AND attempts = ?",
			at.Unix(), delivery.OccurrenceID, delivery.Workflow, delivery.Attempts)
		return err
	})
}

// FinishScheduleDelivery persists a run ID or a final refusal.
func (s *Store) FinishScheduleDelivery(ctx context.Context, delivery schedule.Delivery, runID, refusal string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE "+s.prefix+"schedule_deliveries SET run_id = NULLIF(?, ''), refusal = NULLIF(?, '')"+
			" WHERE occurrence = ? AND workflow = ? AND run_id IS NULL AND refusal IS NULL",
			runID, refusal, delivery.OccurrenceID, delivery.Workflow)
		return err
	})
}
