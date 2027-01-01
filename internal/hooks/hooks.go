// Package hooks authenticates webhook requests, evaluates trigger expressions,
// submits workflow runs, and records calls. HTTP routing and response status
// mapping belong to the caller; workflow scheduling belongs to the engine.
//
// Authentication uses the original body bytes. Failed authentication is not
// recorded, and authentication headers are excluded from calls and expressions.
// Validated requests are recorded after trigger processing, including failures.
//
// The engine stores a delivery key with each admitted run to prevent duplicates.
// By default the key depends on the request path, retained headers, original
// body, trigger and subscription. A trigger can instead select a sender's key,
// scoped to the endpoint path, trigger name and subscribing workflow.
//
// Expressions propagate missing fields as nil. A nil When result is a nonmatch;
// a nil Identifier result is an error. Other result type errors are also recorded
// as trigger faults so invalid configuration does not silently ignore events.
package hooks

import (
	"context"
	"fmt"
)

// Receiver processes webhooks through run admission and call persistence.
type Receiver struct {
	runs  Runs
	store Store
}

// New creates a receiver using the supplied engine and stores.
func New(runs Runs, store Store) *Receiver {
	return &Receiver{runs: runs, store: store}
}

// ListReceived returns calls newest first. Cursor pagination avoids shifting
// offsets and repeated rows when new calls arrive between requests.
func (r *Receiver) ListReceived(ctx context.Context, q ReceivedQuery) (Page[Received], error) {
	if err := checkLimit(q.Limit); err != nil {
		return Page[Received]{}, err
	}
	page, err := r.store.ListReceived(ctx, q)
	if err != nil {
		return Page[Received]{}, fmt.Errorf("listing webhook calls: %w", err)
	}
	return page, nil
}

// GetReceived returns one call, including its original body and retained headers.
func (r *Receiver) GetReceived(ctx context.Context, id string) (Received, error) {
	return r.store.GetReceived(ctx, id)
}
