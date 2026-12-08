package hooks_test

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

var errRefused = errors.New("workflow not published")

// transient treats every failure but errRefused as transient.
func transient(err error) bool { return !errors.Is(err, errRefused) }

func entriesEndpoint(t *testing.T, triggers map[string]hooks.Trigger) *hooks.EntriesEndpoint {
	t.Helper()
	endpoint, err := hooks.CompileEntries("entries", triggers, oneSubscriber("announce"))
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func entriesCall(fired map[string]string) hooks.EntriesCall {
	inputs := map[string][]byte{}
	for name, input := range fired {
		inputs[name] = []byte(input)
	}
	return hooks.EntriesCall{ID: "entries-change-1", Endpoint: "entries", Element: hooks.Element{Type: "intent", ID: "acme-1"},
		Body: []byte(`{"action":"approved"}`), Fired: inputs}
}

// A fired trigger whose when expression rejects the change starts nothing,
// a trigger without when starts its runs, and the call history records both
// with the triggers that did not fire.
func TestReceiveEntries_WhenFiltersFiredTriggers(t *testing.T) {
	m := newMemory()
	endpoint := entriesEndpoint(t, map[string]hooks.Trigger{
		"by-person": {On: "changed", When: `body.author.kind == "person"`},
		"any":       {On: "changed"},
		"settled":   {On: "all-done"},
	})
	input := `{"action":"approved","author":{"kind":"run","workflow":"delivery-tracking"}}`
	received, retry, err := receiver(m).ReceiveEntries(t.Context(), endpoint, entriesCall(map[string]string{"by-person": input, "any": input}), transient)
	if err != nil || retry {
		t.Fatalf("retry %v, error %v", retry, err)
	}
	if len(m.requests) != 1 || m.requests[0].Trigger != "any" || !m.requests[0].Entries || m.requests[0].Element.ID != "acme-1" {
		t.Fatalf("requests = %+v", m.requests)
	}
	if string(m.deliveries[0].Body) != input {
		t.Fatalf("run input = %s, want the trigger's input", m.deliveries[0].Body)
	}
	got := map[string]bool{}
	for _, result := range received.Triggered {
		got[result.Trigger] = result.Matched
	}
	if len(m.calls) != 1 || m.calls[0].Endpoint != "entries" || len(got) != 3 || !got["any"] || got["by-person"] || got["settled"] {
		t.Fatalf("history = %+v", m.calls)
	}
}

// A repeated call admits the same run identity; only a transient run failure
// asks for another attempt.
func TestReceiveEntries_RetriesOnlyTransientFailures(t *testing.T) {
	endpoint := entriesEndpoint(t, map[string]hooks.Trigger{"any": {On: "changed"}})
	call := entriesCall(map[string]string{"any": `{}`})
	m := newMemory()
	for range 2 {
		if _, retry, err := receiver(m).ReceiveEntries(t.Context(), endpoint, call, transient); retry || err != nil {
			t.Fatalf("retry %v, error %v", retry, err)
		}
	}
	if m.deliveries[0].Key != m.deliveries[1].Key {
		t.Fatalf("delivery keys differ: %q, %q", m.deliveries[0].Key, m.deliveries[1].Key)
	}
	for _, test := range []struct {
		failure error
		retry   bool
	}{{errors.New("database is locked"), true}, {errRefused, false}} {
		m := newMemory()
		m.refuseRun = test.failure
		received, retry, err := receiver(m).ReceiveEntries(t.Context(), endpoint, call, transient)
		if retry != test.retry || err == nil || received.Triggered[0].Fault == "" || len(m.calls) != 1 {
			t.Errorf("%v: retry %v, error %v, history %+v", test.failure, retry, err, m.calls)
		}
	}
	m = newMemory()
	m.refuseKeep = errors.New("disk full")
	if _, retry, _ := receiver(m).ReceiveEntries(t.Context(), endpoint, call, transient); !retry {
		t.Fatal("an unrecorded call was not retried")
	}
}

func TestCompileEntries_RefusesAnInvalidWhen(t *testing.T) {
	_, err := hooks.CompileEntries("entries", map[string]hooks.Trigger{"broken": {On: "changed", When: "body.author.kind =="}}, nil)
	var refusal *hooks.Refusal
	if !errors.As(err, &refusal) || refusal.Faults[0].Field != "triggers.entries.triggers.broken.when" {
		t.Fatalf("error = %v", err)
	}
}
