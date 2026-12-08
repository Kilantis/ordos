package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func (s *Store[J]) SetQueuePolicy(ctx context.Context, policy workflow.QueuePolicy) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error { return s.SetQueuePolicyTx(ctx, tx, policy) })
}

// SetQueuePolicyTx updates queued ordering and the policy read by future
// admissions in the caller's transaction. Started runs retain their order.
func (s *Store[J]) SetQueuePolicyTx(ctx context.Context, tx *sql.Tx, policy workflow.QueuePolicy) error {
	if policy.PriorityInterval < 0 {
		return fmt.Errorf("priority interval must be nonnegative")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.tables.engineState+"(name,value) VALUES('priority-interval',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", strconv.FormatInt(int64(policy.PriorityInterval), 10)); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,created_at,priority FROM "+s.tables.runs+" WHERE started_at IS NULL AND state IN ('queued','paused')")
	if err != nil {
		return err
	}
	type position struct {
		id, created string
		priority    int
	}
	var queued []position
	for rows.Next() {
		var item position
		if err := rows.Scan(&item.id, &item.created, &item.priority); err != nil {
			rows.Close()
			return err
		}
		queued = append(queued, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, item := range queued {
		created, err := parseTime(item.created)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE "+s.tables.runs+" SET effective_arrival=? WHERE id=?", formatTime(policy.Position(created, item.priority)), item.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store[J]) queuePolicy(ctx context.Context, tx *sql.Tx) (workflow.QueuePolicy, error) {
	var interval string
	err := tx.QueryRowContext(ctx, "SELECT value FROM "+s.tables.engineState+" WHERE name='priority-interval'").Scan(&interval)
	if errors.Is(err, sql.ErrNoRows) {
		return s.policy, nil
	}
	if err != nil {
		return workflow.QueuePolicy{}, err
	}
	value, err := strconv.ParseInt(interval, 10, 64)
	return workflow.QueuePolicy{PriorityInterval: time.Duration(value)}, err
}
