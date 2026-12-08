package hooks_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
)

func TestCompile_PathOutsideHooks(t *testing.T) {
	// Endpoints must use routes protected by webhook authentication.
	_, err := hooks.Compile([]hooks.Endpoint{anEndpoint("/api/v1/runs")}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/runs.path") {
		t.Errorf("error = %v, want path fault", err)
	}
}

func TestCompile_OverlappingPaths(t *testing.T) {
	// Overlapping endpoints would make routing depend on declaration order.
	_, err := hooks.Compile([]hooks.Endpoint{
		anEndpoint("/api/v1/hooks/gitlab"),
		anEndpoint("/api/v1/hooks/gitlab/merges"),
	}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab/merges.path") {
		t.Errorf("error = %v, want second path fault", err)
	}
}

func TestCompile_DistinctPathSegments(t *testing.T) {
	// A shared text prefix does not imply overlapping path segments.
	compiled(t, []hooks.Endpoint{
		anEndpoint("/api/v1/hooks/gitlab"),
		anEndpoint("/api/v1/hooks/gitlabber"),
	}, oneSubscriber("build"))
}

func TestCompile_EmptySecret(t *testing.T) {
	// An empty token would match a missing authentication header.
	endpoint := anEndpoint("/api/v1/hooks/gitlab")
	endpoint.Proof = hooks.Proof{Type: hooks.ProofToken, Header: "X-Gitlab-Token"}
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.proof.secret") {
		t.Errorf("error = %v, want secret fault", err)
	}
}

func TestCompile_CredentialsWithNoAuthentication(t *testing.T) {
	// Credentials with ProofNone can indicate accidentally disabled authentication.
	endpoint := anEndpoint("/api/v1/hooks/gitlab")
	endpoint.Proof = hooks.Proof{Type: hooks.ProofNone, Header: "X-Gitlab-Token", Secret: "shh"}
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.proof.type") {
		t.Errorf("error = %v, want proof type fault", err)
	}
}

func TestCompile_UnknownAuthentication(t *testing.T) {
	// An unsupported method must not silently disable authentication.
	endpoint := anEndpoint("/api/v1/hooks/gitlab")
	endpoint.Proof = hooks.Proof{Type: "mtls", Header: "X-Certificate", Secret: "shh"}
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.proof.type") {
		t.Errorf("error = %v, want proof type fault", err)
	}
}

func TestCompile_InvalidWhenType(t *testing.T) {
	// A statically incompatible result must fail at configuration time.
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.When = `1 + 1` })
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.triggers.push.when") {
		t.Errorf("error = %v, want when fault", err)
	}
}

func TestCompile_UnknownExpressionVariable(t *testing.T) {
	// Unknown names should produce errors rather than silently unmatched triggers.
	endpoint := oneEndpoint()
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.When = `payload.event == "push"` })
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.triggers.push.when") {
		t.Errorf("error = %v, want when fault", err)
	}
}

func TestCompile_NoTriggers(t *testing.T) {
	// An endpoint must declare work to trigger.
	endpoint := oneEndpoint()
	endpoint.Triggers = nil
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.triggers") {
		t.Errorf("error = %v, want triggers fault", err)
	}
}

func TestCompile_InvalidTriggerName(t *testing.T) {
	// Trigger names are subscription identifiers and must be identifiers.
	endpoint := oneEndpoint()
	endpoint.Triggers["not an identifier"] = endpoint.Triggers["push"]
	delete(endpoint.Triggers, "push")
	_, err := hooks.Compile([]hooks.Endpoint{endpoint}, oneSubscriber("build"))
	if !refusedField(faults(t, err), "endpoints./api/v1/hooks/gitlab.triggers.not an identifier") {
		t.Errorf("error = %v, want trigger name fault", err)
	}
}

func TestCompile_AllFaults(t *testing.T) {
	// Return all validation failures together without partially applying endpoints.
	endpoint := oneEndpoint()
	endpoint.Path = "/gitlab"
	endpoint.Proof = hooks.Proof{Type: hooks.ProofHMAC}
	mutateTrigger(endpoint, "push", func(trigger *hooks.Trigger) { trigger.When = "" })
	validationErrors := faults(t, mustRefuse(t, []hooks.Endpoint{endpoint}))
	for _, field := range []string{
		"endpoints./gitlab.path",
		"endpoints./gitlab.proof.header",
		"endpoints./gitlab.proof.secret",
		"endpoints./gitlab.triggers.push.when",
	} {
		if !refusedField(validationErrors, field) {
			t.Errorf("faults = %v, want an error for %s", validationErrors, field)
		}
	}
}

func TestCovers_PathSegments(t *testing.T) {
	// Match the configured path and descendants at segment boundaries.
	endpoints := compiled(t, []hooks.Endpoint{anEndpoint("/api/v1/hooks/gitlab")}, oneSubscriber("build"))
	for _, tt := range []struct {
		path string
		want bool
	}{
		{"/api/v1/hooks/gitlab", true},
		{"/api/v1/hooks/gitlab/merges", true},
		{"/api/v1/hooks/gitlab/merges/deep", true},
		{"/api/v1/hooks/gitlabber", false},
		{"/api/v1/hooks/git", false},
		{"/hooks", false},
		{"/api/v1/hooks/gitlab-two", false},
	} {
		if got := endpoints.Covers(tt.path); got != tt.want {
			t.Errorf("Covers(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func mustRefuse(t *testing.T, declared []hooks.Endpoint) error {
	t.Helper()
	_, err := hooks.Compile(declared, oneSubscriber("build"))
	if err == nil {
		t.Fatal("Compile succeeded, want a validation error")
	}
	return err
}
