package hooks

import (
	"context"
	"errors"
	"time"
)

// Runs submits work to the workflow engine. The engine decides whether to
// create a run or aggregate the event into an existing queued run.
type Runs interface {
	// CreateRun returns the ID of the run handling the request, including an
	// existing run that aggregated the event. Validation errors are returned
	// for recording as trigger faults.
	// Delivery.Key is the idempotency key. The implementation prepares input
	// before atomically recording this key and creating or aggregating the run.
	CreateRun(ctx context.Context, request RunRequest, delivery Delivery) (string, error)
}

// Delivery identifies the authenticated event independently of run selection.
type Delivery struct {
	Key    string
	CallID string
	Path   string
	At     time.Time
	Body   []byte
}

// Store persists webhook calls and reads them using cursor pagination.
// KeepReceived must preserve the complete request, including exact body bytes,
// so operators can diagnose the request that was actually received.
type Store interface {
	KeepReceived(ctx context.Context, received Received) error
	ListReceived(ctx context.Context, q ReceivedQuery) (Page[Received], error)
	GetReceived(ctx context.Context, id string) (Received, error)
}

// RunRequest selects work for a trigger. Delivery.Key decides whether admission
// reuses an existing run; the first admitted request keeps its original input.
type RunRequest struct {
	Workflow string
	Element  Element
	// Step overrides the starting step; empty selects the workflow's first step.
	Step string
	// Event is empty when the request does not submit a named event.
	Event string
	// Endpoint and Trigger name the trigger definition and the trigger.
	Endpoint, Trigger string
	// Entries marks a run an entry change starts rather than a webhook call.
	Entries bool
}

var (
	ErrNotFound = errors.New("received hook not found")
	// ErrNoEndpoint indicates a request outside the configured endpoints.
	// Such requests are not recorded.
	ErrNoEndpoint = errors.New("no endpoint covers the path")
	// ErrUnproved indicates failed authentication. The request is not recorded;
	// the transport must not expose the wrapped verification detail to senders.
	ErrUnproved = errors.New("webhook authentication failed")
	// ErrCallNotStored means the authenticated call could not be saved.
	// A generated ID alone does not acknowledge successful storage.
	ErrCallNotStored = errors.New("webhook call not stored")
	// ErrAdmissionFailed asks the sender to retry. Successfully admitted triggers
	// keep their identity, so partial delivery can be retried without duplicate work.
	ErrAdmissionFailed = errors.New("webhook run admission failed")
)
