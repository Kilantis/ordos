package hooks_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

func TestReceive_SelectedDeliveryKey(t *testing.T) {
	m := newMemory()
	endpoint := oneEndpoint()
	for i, body := range []string{`{"event":"push","ref":"482"}`, `{"event":"push","ref":"483"}`} {
		mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) {
			trigger.Body = []string{"", "body.ref"}[i]
			trigger.DedupKey = []string{`headers["x-delivery"]`, `headers["x-delivery"] ?? "fallback"`}[i]
		})
		_, err := receiver(m).Receive(t.Context(), compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build")), hooks.Request{
			Path: endpoint.Path, Headers: map[string][]string{"X-Delivery": {"delivery-1"}, "X-Attempt": {body}}, Body: []byte(body),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(m.deliveries) != 2 || m.deliveries[0].Key != m.deliveries[1].Key {
		t.Fatalf("same selected key must survive payload, header and expression edits: %+v", m.deliveries)
	}
	_, err := receiver(m).Receive(t.Context(), compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build")), hooks.Request{
		Path: endpoint.Path, Headers: map[string][]string{"X-Delivery": {"delivery-2"}}, Body: []byte(`{"event":"push","ref":"482"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.deliveries) != 3 || m.deliveries[2].Key == m.deliveries[0].Key {
		t.Fatal("different delivery key was deduplicated")
	}
}

func TestReceive_MissingDeliveryKey(t *testing.T) {
	m := newMemory()
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.DedupKey = `headers["x-delivery"]` })
	received, err := receiver(m).Receive(t.Context(), compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build")), hooks.Request{
		Path: endpoint.Path, Body: []byte(`{"event":"push","ref":"482"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.deliveries) != 0 || len(received.Triggered) != 1 || !strings.Contains(received.Triggered[0].Fault, "dedupKey") {
		t.Fatalf("missing key admitted work: %+v", received)
	}
}

func TestCompile_InvalidDeliveryKey(t *testing.T) {
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.DedupKey = `unknown.key` })
	if _, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build")); err == nil || !strings.Contains(err.Error(), "dedupKey") {
		t.Fatalf("compile = %v", err)
	}
}

func TestReceive_ExpressionFaultIdentifiesEverySubscriber(t *testing.T) {
	for _, field := range []string{"identifier", "body", "dedupKey"} {
		t.Run(field, func(t *testing.T) {
			m := newMemory()
			endpoint := oneEndpoint()
			mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) {
				switch field {
				case "identifier":
					trigger.Identifier = "body.missing"
				case "body":
					trigger.Body = "1 / 0"
				case "dedupKey":
					trigger.DedupKey = "body.missing"
				}
			})
			subscribers := []hooks.Subscription{{Workflow: "build", Step: "compile"}, {Workflow: "release", Step: "publish"}}
			endpoints := compiled(t, []hooks.Endpoint{endpoint}, func(string, string) []hooks.Subscription { return subscribers })
			received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: endpoint.Path, Body: []byte(`{"event":"push","ref":"482"}`)})
			if err != nil {
				t.Fatal(err)
			}
			if len(m.deliveries) != 0 || len(received.Triggered) != len(subscribers) {
				t.Fatalf("results = %+v, deliveries = %+v", received.Triggered, m.deliveries)
			}
			for i, result := range received.Triggered {
				if result.Workflow != subscribers[i].Workflow || result.Step != subscribers[i].Step || result.Trigger != "push" || !result.Matched || !strings.Contains(result.Fault, field) || result.Run != "" {
					t.Errorf("result = %+v, subscriber = %+v", result, subscribers[i])
				}
			}
			if len(m.calls) != 1 || len(m.calls[0].Triggered) != 2 {
				t.Fatalf("stored history = %+v", m.calls)
			}
		})
	}
}
