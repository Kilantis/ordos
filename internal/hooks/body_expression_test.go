package hooks_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

func TestReceive_SelectedBody(t *testing.T) {
	for _, test := range []struct{ expression, want string }{
		{`body.change`, `{"id":42}`},
		{`body.values`, `[1,2]`},
		{`body.change.id`, `42`},
		{`body.missing`, `null`},
	} {
		t.Run(test.expression, func(t *testing.T) {
			m := newMemory()
			endpoint := oneEndpoint()
			mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.Body = test.expression })
			endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
			original := `{"event":"push","ref":"482","change":{"id":42},"values":[1,2]}`
			received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: endpoint.Path, Body: []byte(original)})
			if err != nil || len(m.deliveries) != 1 {
				t.Fatalf("receive = %+v, %v", received, err)
			}
			if got := string(m.deliveries[0].Body); got != test.want {
				t.Fatalf("event body = %s, want %s", got, test.want)
			}
			if string(m.calls[0].Body) != original {
				t.Fatal("selection changed hook history")
			}
		})
	}
}

func TestCompile_InvalidBodyExpression(t *testing.T) {
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.Body = `unknown.change` })
	if _, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build")); err == nil || !strings.Contains(err.Error(), ".body") {
		t.Fatalf("compile = %v, want body expression error", err)
	}
}

func TestReceive_BodyExpressionPreservesIdentity(t *testing.T) {
	m := newMemory()
	endpoint := oneEndpoint()
	req := hooks.Request{Path: endpoint.Path, Body: []byte(`{"event":"push","ref":"482"}`)}
	for _, expression := range []string{"", "body"} {
		mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.Body = expression })
		if _, err := receiver(m).Receive(t.Context(), compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build")), req); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.deliveries) != 2 || m.deliveries[0].Key != m.deliveries[1].Key {
		t.Fatalf("body selection changed delivery identity: %+v", m.deliveries)
	}
}
