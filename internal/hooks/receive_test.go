package hooks_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

func TestReceive_UnknownPath(t *testing.T) {
	// Requests outside configured endpoints must not be stored.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	_, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlabber"})
	if !errors.Is(err, hooks.ErrNoEndpoint) {
		t.Fatalf("error = %v, want ErrNoEndpoint", err)
	}
	if len(m.calls) != 0 {
		t.Errorf("stored %d calls, want 0", len(m.calls))
	}
}

func TestReceive_InvalidToken(t *testing.T) {
	// Failed authentication must not record a call or request a run.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Proof = hooks.Proof{Type: hooks.ProofToken, Header: "X-Gitlab-Token", Secret: "shh"}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	_, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path:    "/api/v1/hooks/gitlab",
		Headers: map[string][]string{"X-Gitlab-Token": {"guess"}},
		Body:    []byte(`{"event":"push","ref":"482"}`),
	})
	if !errors.Is(err, hooks.ErrUnproved) {
		t.Fatalf("error = %v, want ErrUnproved", err)
	}
	if len(m.calls) != 0 || len(m.requests) != 0 {
		t.Errorf("stored %d calls and requested %d runs, want neither", len(m.calls), len(m.requests))
	}
}

func TestReceive_CaseInsensitiveHeaders(t *testing.T) {
	// Authentication header names are case-insensitive.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Proof = hooks.Proof{Type: hooks.ProofToken, Header: "X-Gitlab-Token", Secret: "shh"}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path:    "/api/v1/hooks/gitlab",
		Headers: map[string][]string{"x-gitlab-TOKEN": {"shh"}},
		Body:    []byte(`{"event":"push","ref":"482"}`),
	}); err != nil {
		t.Fatalf("authenticate request: %v", err)
	}
}

func TestReceive_RawBodySignature(t *testing.T) {
	// HMAC authenticates exact bytes, including whitespace irrelevant to JSON.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Proof = hooks.Proof{Type: hooks.ProofHMAC, Header: "X-Hub-Signature", Secret: "shh", Prefix: "sha256="}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	body := []byte(`{"event":"push","ref":"482"}`)
	digest := hmac.New(sha256.New, []byte("shh"))
	digest.Write(body)
	if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path:    "/api/v1/hooks/gitlab",
		Headers: map[string][]string{"X-Hub-Signature": {"sha256=" + hex.EncodeToString(digest.Sum(nil))}},
		Body:    body,
	}); err != nil {
		t.Fatalf("authenticate request: %v", err)
	}
	if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path:    "/api/v1/hooks/gitlab",
		Headers: map[string][]string{"X-Hub-Signature": {"sha256=" + hex.EncodeToString(digest.Sum(nil))}},
		Body:    append(body, ' '),
	}); !errors.Is(err, hooks.ErrUnproved) {
		t.Fatalf("changed body: error = %v, want ErrUnproved", err)
	}
}

func TestReceive_MissingSignaturePrefix(t *testing.T) {
	// A correct digest still requires the configured signature prefix.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Proof = hooks.Proof{Type: hooks.ProofHMAC, Header: "X-Hub-Signature", Secret: "shh", Prefix: "sha256="}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	body := []byte(`{"event":"push","ref":"482"}`)
	digest := hmac.New(sha256.New, []byte("shh"))
	digest.Write(body)
	if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path:    "/api/v1/hooks/gitlab",
		Headers: map[string][]string{"X-Hub-Signature": {hex.EncodeToString(digest.Sum(nil))}},
		Body:    body,
	}); !errors.Is(err, hooks.ErrUnproved) {
		t.Fatalf("bare signature: error = %v, want ErrUnproved", err)
	}
	if len(m.calls) != 0 {
		t.Errorf("stored %d calls, want 0", len(m.calls))
	}
}

func TestReceive_RemovesCredentials(t *testing.T) {
	// Returned headers exclude endpoint credentials and unrelated authentication.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Proof = hooks.Proof{Type: hooks.ProofToken, Header: "X-Gitlab-Token", Secret: "shh"}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path: "/api/v1/hooks/gitlab",
		Headers: map[string][]string{
			"X-Gitlab-Token": {"shh"},
			"Authorization":  {"Bearer somebody-else"},
			"Cookie":         {"session=1"},
			"X-Gitlab-Event": {"Push Hook"},
		},
		Body: []byte(`{"event":"push","ref":"482"}`),
	})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	for _, header := range []string{"x-gitlab-token", "authorization", "cookie"} {
		if _, ok := received.Headers[header]; ok {
			t.Errorf("credential header %q was retained", header)
		}
	}
	if received.Headers["x-gitlab-event"] != "Push Hook" {
		t.Errorf("headers = %v, want ordinary event header retained", received.Headers)
	}
}

func TestReceive_InvalidJSON(t *testing.T) {
	// Retain invalid payloads and parsing errors for diagnosis, without running triggers.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
		Path: "/api/v1/hooks/gitlab",
		Body: []byte("ref: 482\n"),
	})
	if err == nil {
		t.Fatal("accepted invalid JSON")
	}
	if received.Fault == "" || len(received.Triggered) != 0 {
		t.Errorf("fault = %q, triggers = %d; want fault and no triggers", received.Fault, len(received.Triggered))
	}
	if len(m.calls) != 1 || string(m.calls[0].Body) != "ref: 482\n" {
		t.Errorf("calls = %v, want one call with original body", m.calls)
	}
	if len(m.requests) != 0 {
		t.Errorf("requested %d runs, want 0", len(m.requests))
	}
}

func TestReceive_JSONArray(t *testing.T) {
	// Trigger environments require a JSON object.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`["push"]`)})
	if err == nil || !strings.Contains(received.Fault, "a list") {
		t.Errorf("fault = %q, error = %v; want array rejection", received.Fault, err)
	}
}

func TestReceive_EmptyBody(t *testing.T) {
	// An empty body is an empty object, producing a nonmatch without an error.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab"})
	if err != nil {
		t.Fatalf("receive empty body: %v", err)
	}
	if len(received.Triggered) != 1 || received.Triggered[0].Matched || received.Triggered[0].Fault != "" {
		t.Errorf("triggers = %+v, want one nonmatch without a fault", received.Triggered)
	}
}

func TestReceive_MissingNestedField(t *testing.T) {
	// Missing fields remain nonmatches at any access depth.
	m := newMemory()
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.When = `body.object.attributes.action == "open"` })
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if received.Triggered[0].Matched || received.Triggered[0].Fault != "" {
		t.Errorf("trigger = %+v, want nonmatch without a fault", received.Triggered[0])
	}
}

func TestReceive_WrongExpressionType(t *testing.T) {
	// A type mismatch must be visible as a field error rather than a silent nonmatch.
	m := newMemory()
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.When = `body.event` })
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if !strings.Contains(received.Triggered[0].Fault, "when") {
		t.Errorf("fault = %q, want when field error", received.Triggered[0].Fault)
	}
	if len(m.requests) != 0 {
		t.Errorf("requested %d runs, want 0", len(m.requests))
	}
}

func TestReceive_InvalidIdentifier(t *testing.T) {
	// Identifier results must have the <type>/<id> format.
	m := newMemory()
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.Identifier = `body.ref` })
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if !received.Triggered[0].Matched || !strings.Contains(received.Triggered[0].Fault, "identifier") {
		t.Errorf("trigger = %+v, want match with identifier fault", received.Triggered[0])
	}
}

func TestReceive_MatchedTrigger(t *testing.T) {
	// A match submits the configured workflow, element and event, naming the
	// endpoint and trigger that admitted it.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab/merges", Body: []byte(`{"event":"push","ref":"482"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	want := hooks.RunRequest{Workflow: "build", Element: hooks.Element{Type: "issue", ID: "482"}, Event: "push", Endpoint: "gitlab", Trigger: "push"}
	if len(m.requests) != 1 || m.requests[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", m.requests, want)
	}
	if received.Triggered[0].Run == "" || received.Endpoint != "/api/v1/hooks/gitlab" || received.Path != "/api/v1/hooks/gitlab/merges" {
		t.Errorf("call = %+v, want run ID, matched endpoint, and original path", received)
	}
}

func TestReceive_DeliveryPayloadAndProvenance(t *testing.T) {
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	body := []byte(`{"event":"push","ref":"482"}`)
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: body})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if len(m.deliveries) != 1 {
		t.Fatalf("deliveries = %v", m.deliveries)
	}
	delivery := m.deliveries[0]
	if string(delivery.Body) != string(body) || delivery.CallID != received.ID || delivery.Path != received.Path || !delivery.At.Equal(received.At) || delivery.Key == "" {
		t.Errorf("delivery = %+v, want original body and call provenance", delivery)
	}
}

func TestReceive_MultipleTriggers(t *testing.T) {
	// Each matching trigger requests its own run.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Triggers["notify"] = hooks.Trigger{
		When: `body.event == "push"`, Identifier: `"issue/" + body.ref`, Event: "push",
	}
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if len(m.requests) != 2 {
		t.Fatalf("requested %d runs, want 2", len(m.requests))
	}
	if received.Triggered[0].Run == received.Triggered[1].Run {
		t.Errorf("both triggers returned run %q", received.Triggered[0].Run)
	}
}

func TestReceive_DifferentDeliveryHeaders(t *testing.T) {
	// Headers can identify distinct work even when the bodies are identical.
	m := newMemory()
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.Identifier = `"delivery/" + headers["x-delivery"]` })
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	for _, delivery := range []string{"8f21", "9c04"} {
		received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
			Path: "/api/v1/hooks/gitlab", Headers: map[string][]string{"X-Delivery": {delivery}}, Body: []byte(`{"event":"push","ref":"482"}`),
		})
		if err != nil {
			t.Fatalf("delivery %s: %v", delivery, err)
		}
		if received.Triggered[0].Run == "" || received.Triggered[0].Fault != "" {
			t.Fatalf("delivery %s: trigger = %+v, want run without fault", delivery, received.Triggered[0])
		}
	}
	if len(m.requests) != 2 {
		t.Errorf("requested %d runs, want 2", len(m.requests))
	}
	if len(m.deliveries) != 2 || m.deliveries[0].Key == m.deliveries[1].Key {
		t.Errorf("distinct headers must produce distinct delivery identities: %+v", m.deliveries)
	}
}

func TestReceive_IdenticalTriggerDefinitions(t *testing.T) {
	// Trigger names distinguish otherwise identical definitions.
	m := newMemory()
	endpoint := oneEndpoint()
	endpoint.Triggers["retry"] = endpoint.Triggers["push"]
	endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if err != nil {
		t.Fatalf("receive request: %v", err)
	}
	if len(m.requests) != 2 {
		t.Fatalf("requested %d runs, want 2", len(m.requests))
	}
	if m.deliveries[0].Key == m.deliveries[1].Key {
		t.Errorf("identical trigger definitions share delivery identity %q", m.deliveries[0].Key)
	}
	if len(received.Triggered) != 2 {
		t.Errorf("trigger results = %v", received.Triggered)
	}
}

func TestReceive_DuplicateDeliveryIdentity(t *testing.T) {
	// The admission port receives the same identity, but calls remain distinct.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	req := hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)}
	first, err := receiver(m).Receive(t.Context(), endpoints, req)
	if err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	second, err := receiver(m).Receive(t.Context(), endpoints, req)
	if err != nil {
		t.Fatalf("second delivery: %v", err)
	}
	if len(m.deliveries) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(m.deliveries))
	}
	if m.deliveries[0].Key == "" || m.deliveries[0].Key != m.deliveries[1].Key {
		t.Errorf("duplicate admission identities = %q, %q", m.deliveries[0].Key, m.deliveries[1].Key)
	}
	if first.ID == second.ID {
		t.Errorf("duplicate deliveries share call %q", first.ID)
	}
	if len(m.calls) != 2 {
		t.Errorf("stored %d calls, want 2", len(m.calls))
	}
}

func TestReceive_DifferentBodies(t *testing.T) {
	// Distinct request bodies produce distinct admission identities.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	for _, ref := range []string{"482", "483"} {
		if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{
			Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"` + ref + `"}`),
		}); err != nil {
			t.Fatalf("receive %s: %v", ref, err)
		}
	}
	if len(m.requests) != 2 {
		t.Errorf("requested %d runs, want 2", len(m.requests))
	}
	if len(m.deliveries) != 2 || m.deliveries[0].Key == m.deliveries[1].Key {
		t.Errorf("distinct bodies share a delivery identity: %+v", m.deliveries)
	}
}

func TestReceive_BodyAndStorageErrors(t *testing.T) {
	// Storage failures must not hide body validation failures.
	m := newMemory()
	m.refuseKeep = errors.New("database unavailable")
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte("ref: 482\n")})
	if err == nil {
		t.Fatal("accepted invalid body despite storage failure")
	}
	if received.Fault == "" || !strings.Contains(err.Error(), "invalid JSON") {
		t.Errorf("fault = %q, error = %v; want body error", received.Fault, err)
	}
	if !errors.Is(err, hooks.ErrCallNotStored) {
		t.Errorf("error = %v, want storage error", err)
	}
}

func TestReceive_NullBody(t *testing.T) {
	// Null is rejected as an invalid body, not described as a missing expression field.
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte("null")})
	if err == nil {
		t.Fatal("accepted null body")
	}
	if !strings.Contains(received.Fault, "null") || strings.Contains(received.Fault, "missing field") {
		t.Errorf("fault = %q, want null body description", received.Fault)
	}
}

func TestReceive_EngineError(t *testing.T) {
	// Engine errors are recorded as trigger faults while the call is retained.
	m := newMemory()
	m.refuseRun = errors.New("field workflow: unknown build\nfield identifier: unknown issue")
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if !errors.Is(err, hooks.ErrAdmissionFailed) || !errors.Is(err, m.refuseRun) {
		t.Fatalf("admission error = %v, want ErrAdmissionFailed", err)
	}
	if received.Triggered[0].Run != "" || !strings.Contains(received.Triggered[0].Fault, "workflow") {
		t.Errorf("trigger = %+v, want engine fault without run", received.Triggered[0])
	}
	if strings.Contains(received.Triggered[0].Fault, "\n") || !strings.Contains(received.Triggered[0].Fault, "identifier") {
		t.Errorf("trigger fault must retain both fields on one line: %q", received.Triggered[0].Fault)
	}
	if len(m.calls) != 1 {
		t.Errorf("stored %d calls, want 1", len(m.calls))
	}
}

func TestReceive_CallStorageError(t *testing.T) {
	// Do not acknowledge success when the call was not persisted.
	m := newMemory()
	m.refuseKeep = errors.New("database unavailable")
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	_, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if !errors.Is(err, hooks.ErrCallNotStored) || !errors.Is(err, m.refuseKeep) {
		t.Fatalf("call storage failure must retain its category and cause, got %v", err)
	}
}

func TestListReceived_ExplicitLimit(t *testing.T) {
	// A zero limit must not request an unbounded history read.
	m := newMemory()
	if _, err := receiver(m).ListReceived(t.Context(), hooks.ReceivedQuery{}); err == nil {
		t.Error("accepted zero limit")
	}
	if m.query != nil {
		t.Fatal("zero limit reached the call store")
	}
	query := hooks.ReceivedQuery{Limit: 1, Endpoint: "/api/v1/hooks/gitlab", Cursor: "call-position"}
	if _, err := receiver(m).ListReceived(t.Context(), query); err != nil {
		t.Errorf("list one call: %v", err)
	}
	if m.query == nil || *m.query != query {
		t.Errorf("store query = %v, want %+v", m.query, query)
	}
}

func TestReceive_SubscriberFailureDoesNotMarkSuccessfulRuns(t *testing.T) {
	m := newMemory()
	m.refuseRun = errors.New("unavailable")
	m.refuseWorkflow = "broken"
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, func(string, string) []hooks.Subscription {
		return []hooks.Subscription{{Workflow: "broken"}, {Workflow: "working"}}
	})
	received, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)})
	if !errors.Is(err, hooks.ErrAdmissionFailed) {
		t.Fatalf("error = %v", err)
	}
	if len(received.Triggered) != 2 {
		t.Fatalf("results = %+v", received.Triggered)
	}
	if received.Triggered[0].Fault == "" || received.Triggered[1].Fault != "" || received.Triggered[1].Run == "" {
		t.Fatalf("results = %+v", received.Triggered)
	}
}

func TestReceive_DeliveryKeySurvivesAnotherTrigger(t *testing.T) {
	for _, expression := range []string{"", "body.ref"} {
		t.Run(expression, func(t *testing.T) {
			m := newMemory()
			endpoint := oneEndpoint()
			mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.DedupKey = expression })
			request := hooks.Request{Path: "/api/v1/hooks/gitlab", Body: []byte(`{"event":"push","ref":"482"}`)}
			receive := func() {
				t.Helper()
				endpoints := compiled(t, []hooks.Endpoint{endpoint}, oneSubscriber("build"))
				if _, err := receiver(m).Receive(t.Context(), endpoints, request); err != nil {
					t.Fatal(err)
				}
			}
			receive()
			endpoint.Triggers["added"] = hooks.Trigger{When: "false", Identifier: `"issue/1"`}
			receive()
			if len(m.deliveries) != 2 || m.deliveries[0].Key != m.deliveries[1].Key {
				t.Fatalf("deliveries = %+v", m.deliveries)
			}
			endpoint.Triggers["renamed"] = endpoint.Triggers["push"]
			delete(endpoint.Triggers, "push")
			receive()
			if m.deliveries[2].Key == m.deliveries[0].Key {
				t.Fatal("renaming a trigger reused its previous delivery key")
			}
		})
	}
}

func TestReceive_TrailingContentNeverStartsRun(t *testing.T) {
	body := `{"event":"push","ref":"482"} {}`
	m := newMemory()
	endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
	_, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: oneEndpoint().Path, Body: []byte(body)})
	if err == nil || len(m.requests) != 0 || len(m.calls) != 1 || m.calls[0].Fault == "" || string(m.calls[0].Body) != body {
		t.Errorf("err=%v requests=%d calls=%+v", err, len(m.requests), m.calls)
	}
}

// JavaScript senders cut texts in the middle of an emoji.
func TestReceive_CutTextStartsTheRun(t *testing.T) {
	for _, note := range []string{`\ud83d`, "\xf0\x9f"} {
		m := newMemory()
		endpoints := compiled(t, []hooks.Endpoint{oneEndpoint()}, oneSubscriber("build"))
		body := `{"event":"push","ref":"482","note":"cut ` + note + `"}`
		if _, err := receiver(m).Receive(t.Context(), endpoints, hooks.Request{Path: oneEndpoint().Path, Body: []byte(body)}); err != nil || len(m.requests) != 1 {
			t.Errorf("body %q: err=%v requests=%d", body, err, len(m.requests))
		}
	}
}
