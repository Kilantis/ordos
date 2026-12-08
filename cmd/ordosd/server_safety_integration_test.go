//go:build integration

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/hooks"
)

func TestRuntimeDiagnostic_StartMasksSecrets(t *testing.T) {
	l, database := recoveryLauncher(t)
	const secret = "runtime-secret-not-a-real-credential"
	captureTestAttemptSecrets(t, l, database, "attempt", map[string]string{"deploy": secret})
	l.runner = &fakeRuntime{startFault: errors.New("runtime rejected environment: " + secret)}
	l.launchContainer(context.Background(), "attempt", execution.Launch{})
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	detail := attempt.Status.Result.Detail
	if strings.Contains(detail, secret) || !strings.Contains(detail, "[REDACTED]") {
		t.Fatalf("unsafe or missing diagnostic: %s", detail)
	}
}

func TestDefinitions_RequireExplicitCaller(t *testing.T) {
	if err := checkDefinitionsSecretUse(t.Context(), definitions.Definitions{}); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("missing caller = %v", err)
	}
}

func TestRuntimeDiagnostic_WatchMasksSecrets(t *testing.T) {
	l, database := recoveryLauncher(t)
	const secret = "watch-secret-not-a-real-credential"
	captureTestAttemptSecrets(t, l, database, "attempt", map[string]string{"deploy": secret})
	l.runner = observedRuntime{
		observe: func(context.Context) (int32, error) { return 0, errors.New("runtime stopped: " + secret) },
		remove:  func() error { return nil },
	}
	l.watch("attempt", "container")
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	detail := attempt.Status.Result.Detail
	if strings.Contains(detail, secret) || !strings.Contains(detail, "[REDACTED]") {
		t.Fatalf("unsafe or missing diagnostic: %s", detail)
	}
}

func TestHookSnapshot_MatchesDescendantsAtSegmentBoundary(t *testing.T) {
	s := definitionServer(t)
	if _, err := publishTestEndpoint(t, s, "source", definitions.EndpointDeclaration{Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "false", Identifier: `"repo/one"`}}}); err != nil {
		t.Fatal(err)
	}
	publishTestWorkflow(t, s, "build", api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push"}},
	})
	for _, path := range []string{"/api/v1/hooks/source", "/api/v1/hooks/source/branch"} {
		snapshot, err := s.definitionsStore.SnapshotForHookPath(t.Context(), path)
		if err != nil || len(snapshot.Endpoints) != 1 || len(snapshot.Workflows) != 1 {
			t.Fatalf("%s: %+v %v", path, snapshot, err)
		}
	}
	snapshot, err := s.definitionsStore.SnapshotForHookPath(t.Context(), "/api/v1/hooks/source-other")
	if err != nil || len(snapshot.Endpoints) != 0 || len(snapshot.Workflows) != 0 {
		t.Fatalf("non-descendant: %+v %v", snapshot, err)
	}
}
