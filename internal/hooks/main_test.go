package hooks_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

// memory records receiver calls without reproducing the admission store.
type memory struct {
	calls []hooks.Received
	query *hooks.ReceivedQuery
	// requests records engine requests in call order.
	requests   []hooks.RunRequest
	deliveries []hooks.Delivery
	// Non-nil errors inject failures into the corresponding operations.
	refuseRun      error
	refuseWorkflow string
	refuseKeep     error
}

func newMemory() *memory {
	return &memory{}
}

func (m *memory) CreateRun(_ context.Context, request hooks.RunRequest, delivery hooks.Delivery) (string, error) {
	m.requests = append(m.requests, request)
	m.deliveries = append(m.deliveries, delivery)
	if m.refuseRun != nil && (m.refuseWorkflow == "" || m.refuseWorkflow == request.Workflow) {
		return "", m.refuseRun
	}
	return "run-" + strconv.Itoa(len(m.requests)), nil
}

func (m *memory) KeepReceived(_ context.Context, received hooks.Received) error {
	if m.refuseKeep != nil {
		return m.refuseKeep
	}
	m.calls = append(m.calls, received)
	return nil
}

func (m *memory) ListReceived(_ context.Context, q hooks.ReceivedQuery) (hooks.Page[hooks.Received], error) {
	m.query = &q
	return hooks.Page[hooks.Received]{}, nil
}

func (m *memory) GetReceived(_ context.Context, id string) (hooks.Received, error) {
	for _, call := range m.calls {
		if call.ID == id {
			return call, nil
		}
	}
	return hooks.Received{}, hooks.ErrNotFound
}

// receiver uses the same in-memory implementation for all dependencies.
func receiver(m *memory) *hooks.Receiver { return hooks.New(m, m) }

// oneSubscriber subscribes workflow to every trigger of every endpoint,
// mirroring the single always-firing workflow most tests exercise.
func oneSubscriber(workflow string) func(endpointID, trigger string) []hooks.Subscription {
	return func(string, string) []hooks.Subscription { return []hooks.Subscription{{Workflow: workflow}} }
}

// noSubscribers declares that no workflow subscribes to any trigger.
func noSubscribers(string, string) []hooks.Subscription { return nil }

// compiled fails the test if the endpoint definitions are invalid.
func compiled(t *testing.T, declared []hooks.Endpoint, subscribers func(endpointID, trigger string) []hooks.Subscription) *hooks.Endpoints {
	t.Helper()
	endpoints, err := hooks.Compile(declared, subscribers)
	if err != nil {
		t.Fatalf("Compile endpoint declarations: %v", err)
	}
	return endpoints
}

// mutateTrigger edits the named trigger in place; map values cannot be
// addressed directly.
func mutateTrigger(endpoint hooks.Endpoint, name string, edit func(*hooks.Trigger)) {
	trigger := endpoint.Triggers[name]
	edit(&trigger)
	endpoint.Triggers[name] = trigger
}

// oneEndpoint defines an unauthenticated push trigger for issue/<body.ref>.
func oneEndpoint() hooks.Endpoint {
	return hooks.Endpoint{
		ID:    "gitlab",
		Path:  "/api/v1/hooks/gitlab",
		Proof: hooks.Proof{Type: hooks.ProofNone},
		Triggers: map[string]hooks.Trigger{
			"push": {
				When:       `body.event == "push"`,
				Identifier: `"issue/" + body.ref`,
				Event:      "push",
			},
		},
	}
}

// anEndpoint returns the standard test endpoint at a different path.
func anEndpoint(path string) hooks.Endpoint {
	endpoint := oneEndpoint()
	endpoint.Path = path
	return endpoint
}

// faults requires a Refusal and returns its field errors.
func faults(t *testing.T, err error) []hooks.Fault {
	t.Helper()
	var refusal *hooks.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a refusal, got %v", err)
	}
	return refusal.Faults
}

// refusedField reports whether a field has a validation error.
func refusedField(faults []hooks.Fault, field string) bool {
	for _, fault := range faults {
		if fault.Field == field {
			return true
		}
	}
	return false
}
