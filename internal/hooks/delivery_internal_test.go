package hooks

import "testing"

func deliveryHeaders() map[string]string {
	return map[string]string{"x-gitlab-event": "Push Hook", "x-delivery": "8f21"}
}

func TestDeliveryKey_DuplicateDelivery(t *testing.T) {
	trigger := Trigger{When: `body.event == "push"`, Identifier: `"issue/" + body.ref`, Event: "push"}
	body := []byte(`{"event":"push","ref":"482"}`)
	if deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", trigger, "build", "") != deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", trigger, "build", "") {
		t.Error("identical deliveries produced different keys")
	}
}

func TestDeliveryKey_DistinctInputs(t *testing.T) {
	trigger := Trigger{When: `body.event == "push"`, Identifier: `"issue/" + body.ref`, Event: "push"}
	body := []byte(`{"event":"push","ref":"482"}`)
	original := deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", trigger, "build", "verify")

	otherDelivery := deliveryHeaders()
	otherDelivery["x-delivery"] = "9c04"
	extraHeader := deliveryHeaders()
	extraHeader["x-attempt"] = "2"
	changed := map[string]string{
		"path":         deliveryKey("/api/v1/hooks/board", deliveryHeaders(), body, "push", trigger, "build", "verify"),
		"body":         deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), []byte(`{"event":"push","ref":"483"}`), "push", trigger, "build", "verify"),
		"workflow":     deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", trigger, "release", "verify"),
		"step":         deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", trigger, "build", "deploy"),
		"expression":   deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "push", Trigger{When: `true`, Identifier: trigger.Identifier, Event: trigger.Event}, "build", "verify"),
		"header value": deliveryKey("/api/v1/hooks/gitlab", otherDelivery, body, "push", trigger, "build", "verify"),
		"extra header": deliveryKey("/api/v1/hooks/gitlab", extraHeader, body, "push", trigger, "build", "verify"),
		"trigger name": deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), body, "merge", trigger, "build", "verify"),
	}
	for input, got := range changed {
		if got == original {
			t.Errorf("changing %s did not change the delivery key", input)
		}
	}
}

func TestDeliveryKey_FieldBoundaries(t *testing.T) {
	// Adjacent fields concatenate identically unless each field is framed.
	trigger := Trigger{When: "true", Identifier: `"issue/1"`, Event: "c"}
	other := trigger
	other.Event = "bc"
	if deliveryKey("/api/v1/hooks/gitlab", nil, nil, "push", trigger, "build", "ab") == deliveryKey("/api/v1/hooks/gitlab", nil, nil, "push", other, "build", "a") {
		t.Error("different field boundaries produced the same delivery key")
	}
	if deliveryKey("/api/v1/hooks/gitlab", map[string]string{"ab": "c"}, nil, "push", trigger, "build", "") ==
		deliveryKey("/api/v1/hooks/gitlab", map[string]string{"a": "bc"}, nil, "push", trigger, "build", "") {
		t.Error("different header boundaries produced the same delivery key")
	}
}

func TestDeliveryKey_BodyHeaderBoundary(t *testing.T) {
	// A body containing an encoded header pair must not hash as that header.
	trigger := Trigger{When: "true", Identifier: `"issue/1"`}
	withHeader := deliveryKey("/api/v1/hooks/gitlab", map[string]string{"a": "1", "b": "2"}, nil, "push", trigger, "build", "")
	withBody := deliveryKey("/api/v1/hooks/gitlab", map[string]string{"a": "1"}, []byte("1:b1:2"), "push", trigger, "build", "")
	if withHeader == withBody {
		t.Error("body bytes collided with an encoded header")
	}
}

func TestDeliveryKey_Format(t *testing.T) {
	key := deliveryKey("/api/v1/hooks/gitlab", deliveryHeaders(), nil, "push", Trigger{When: "true", Identifier: `"issue/1"`}, "build", "")
	if len(key) != deliveryKeyLength {
		t.Fatalf("key length = %d, want %d: %q", len(key), deliveryKeyLength, key)
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z') && !(r >= '2' && r <= '7') {
			t.Fatalf("key = %q, want lowercase base32", key)
		}
	}
}

func TestSelectedDeliveryKey_WorkflowScoped(t *testing.T) {
	// Two workflows subscribing to the same trigger must not collide.
	if selectedDeliveryKey("/api/v1/hooks/gitlab", "push", "abc", "build") == selectedDeliveryKey("/api/v1/hooks/gitlab", "push", "abc", "release") {
		t.Error("different subscribing workflows produced the same selected delivery key")
	}
}
