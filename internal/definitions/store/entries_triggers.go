package store

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/definitions"
)

// EntriesSubscription is a published workflow's subscription to a trigger.
type EntriesSubscription struct {
	Workflow, Endpoint, Trigger, Step string
}

// EntriesTriggersTx reads the published trigger definitions of the entries
// source and the published workflows' subscriptions to their triggers.
func (s *Store) EntriesTriggersTx(ctx context.Context, tx *sql.Tx) ([]definitions.HookEndpoint, []EntriesSubscription, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id, revision, definition FROM "+s.prefix+"hook_endpoints WHERE json_extract(definition, '$.source') = ? ORDER BY rowid", definitions.EntriesSource)
	if err != nil {
		return nil, nil, fmt.Errorf("reading entries triggers: %w", err)
	}
	var endpoints []definitions.HookEndpoint
	for rows.Next() {
		endpoint, err := readEndpoint(rows)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(endpoints) == 0 {
		return endpoints, nil, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT w.id, json_extract(t.value, '$.Endpoint'), json_extract(t.value, '$.Trigger'), coalesce(json_extract(t.value, '$.Step'), '') FROM "+
		s.prefix+"workflows w, json_each(coalesce(json_extract(w.spec, '$.Triggers'), '[]')) t WHERE w.reserved = 0 ORDER BY w.id, CAST(t.key AS INTEGER)")
	if err != nil {
		return nil, nil, fmt.Errorf("reading trigger subscriptions: %w", err)
	}
	defer rows.Close()
	var subscriptions []EntriesSubscription
	for rows.Next() {
		var subscription EntriesSubscription
		if err := rows.Scan(&subscription.Workflow, &subscription.Endpoint, &subscription.Trigger, &subscription.Step); err != nil {
			return nil, nil, err
		}
		subscriptions = append(subscriptions, subscription)
	}
	return endpoints, subscriptions, rows.Err()
}
