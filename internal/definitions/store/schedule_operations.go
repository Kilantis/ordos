package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/schedule"
)

// ScheduleStatus reads the published schedule and its live state together.
func (s *Store) ScheduleStatus(ctx context.Context, key schedule.Trigger) (schedule.Status, error) {
	var status schedule.Status
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		status, err = s.scheduleStatusTx(ctx, tx, key)
		return err
	})
	return status, err
}

// SetSchedulePaused changes only the live state. Repeating an action leaves
// the last transition time intact, so a retried resume cannot skip a new slot.
func (s *Store) SetSchedulePaused(ctx context.Context, key schedule.Trigger, paused bool, now func() time.Time) (schedule.Status, error) {
	var status schedule.Status
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		status, err = s.scheduleStatusTx(ctx, tx, key)
		if err != nil || status.Paused == paused {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"schedule_state (endpoint, trigger_name, paused, changed_at) VALUES (?, ?, ?, ?)"+
			" ON CONFLICT (endpoint, trigger_name) DO UPDATE SET paused = excluded.paused, changed_at = excluded.changed_at",
			key.Endpoint, key.Name, paused, now().Unix())
		status.Paused = paused
		return err
	})
	return status, err
}

func (s *Store) scheduleStatusTx(ctx context.Context, tx *sql.Tx, key schedule.Trigger) (schedule.Status, error) {
	trigger, err := s.scheduleDeclarationTx(ctx, tx, key)
	if err != nil {
		return schedule.Status{}, err
	}
	status := schedule.Status{Cron: trigger.Cron, Timezone: trigger.Timezone, Element: trigger.Element}
	err = tx.QueryRowContext(ctx, "SELECT paused FROM "+s.prefix+"schedule_state WHERE endpoint = ? AND trigger_name = ?",
		key.Endpoint, key.Name).Scan(&status.Paused)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return schedule.Status{}, err
	}
	version, err := s.CurrentVersionTx(ctx, tx)
	if err != nil {
		return schedule.Status{}, err
	}
	subscribers, err := s.scheduleSubscribers(ctx, tx, version, &key)
	status.Subscribers = subscribers[key]
	return status, err
}

func (s *Store) scheduleDeclarationTx(ctx context.Context, tx *sql.Tx, key schedule.Trigger) (hooks.Trigger, error) {
	endpoint, err := readEndpoint(tx.QueryRowContext(ctx, "SELECT id, revision, definition FROM "+s.prefix+"hook_endpoints WHERE id = ?", key.Endpoint))
	if errors.Is(err, definitions.ErrNoHookEndpoint) {
		return hooks.Trigger{}, schedule.ErrNotFound
	}
	if err != nil {
		return hooks.Trigger{}, err
	}
	trigger, ok := endpoint.Definition.Triggers[key.Name]
	if !ok || endpoint.Definition.Source != definitions.ScheduleSource {
		return hooks.Trigger{}, schedule.ErrNotFound
	}
	return trigger, nil
}

// ScheduleHistory pages occurrences in reverse scheduled order. An occurrence
// and all its delivery results stay together when the page limit is reached.
func (s *Store) ScheduleHistory(ctx context.Context, key schedule.Trigger, before *int64, limit int) (schedule.HistoryPage, error) {
	if limit < 1 {
		return schedule.HistoryPage{}, &definitions.Refusal{Faults: []definitions.Fault{{Field: "limit", Want: "a positive history page limit", Got: "a nonpositive limit"}}}
	}
	cursor := int64(math.MaxInt64)
	if before != nil {
		cursor = *before
	}
	var page schedule.HistoryPage
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		page.Items, err = s.scheduleHistoryTx(ctx, tx, key, cursor, limit+1)
		if err != nil {
			return err
		}
		if len(page.Items) == 0 {
			return s.scheduleHistoryExistsTx(ctx, tx, key)
		}
		if len(page.Items) > limit {
			next := page.Items[limit-1].At.Unix()
			page.Next = &next
			page.Items = page.Items[:limit]
		}
		return nil
	})
	return page, err
}

func (s *Store) scheduleHistoryTx(ctx context.Context, tx *sql.Tx, key schedule.Trigger, before int64, limit int) ([]schedule.HistoryItem, error) {
	rows, err := tx.QueryContext(ctx, "WITH page AS (SELECT id, scheduled_at, timezone, element_type, element_id FROM "+s.prefix+"schedule_occurrences"+
		" WHERE endpoint = ? AND trigger_name = ? AND scheduled_at < ? ORDER BY scheduled_at DESC LIMIT ?)"+
		" SELECT o.id, o.scheduled_at, o.timezone, o.element_type, o.element_id, d.workflow, d.start_step, d.attempts, d.run_id, d.refusal"+
		" FROM page o LEFT JOIN "+s.prefix+"schedule_deliveries d ON d.occurrence = o.id ORDER BY o.scheduled_at DESC, d.workflow",
		key.Endpoint, key.Name, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []schedule.HistoryItem
	for rows.Next() {
		var item schedule.HistoryItem
		var instant int64
		var workflow, step, run, refusal sql.NullString
		var attempts sql.NullInt64
		if err := rows.Scan(&item.ID, &instant, &item.Timezone, &item.Element.Type, &item.Element.ID, &workflow, &step, &attempts, &run, &refusal); err != nil {
			return nil, err
		}
		if len(items) == 0 || items[len(items)-1].ID != item.ID {
			item.Trigger = key
			item.At = time.Unix(instant, 0).UTC()
			items = append(items, item)
		}
		if workflow.Valid {
			last := &items[len(items)-1]
			last.Outcomes = append(last.Outcomes, schedule.Outcome{
				Subscriber: schedule.Subscriber{Workflow: workflow.String, Step: step.String},
				Attempts:   int(attempts.Int64), RunID: run.String, Refusal: refusal.String,
			})
		}
	}
	return items, rows.Err()
}

func (s *Store) scheduleHistoryExistsTx(ctx context.Context, tx *sql.Tx, key schedule.Trigger) error {
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.prefix+"schedule_occurrences WHERE endpoint = ? AND trigger_name = ?)",
		key.Endpoint, key.Name).Scan(&exists)
	if err != nil || exists {
		return err
	}
	_, err = s.scheduleDeclarationTx(ctx, tx, key)
	return err
}
