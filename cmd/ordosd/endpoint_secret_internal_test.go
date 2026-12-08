package main

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/hooks"
)

func TestResolveEndpoints_UnknownReference(t *testing.T) {
	declarations := []definitions.EndpointDeclaration{{
		Path:  "/hooks/test",
		Proof: definitions.ProofDeclaration{Type: hooks.ProofToken, Header: "x-proof", SecretRef: "missing"},
	}}
	endpoints, err := compileHookEndpoints(definitionsstore.Snapshot{Endpoints: []definitions.HookEndpoint{{ID: "test", Definition: declarations[0]}}}, nil)
	var refusal *definitions.Refusal
	if !errors.As(err, &refusal) || endpoints != nil {
		t.Fatalf("want declaration refusal without endpoints, got %v, %v", endpoints, err)
	}
	if len(refusal.Faults) == 0 || refusal.Faults[0].Field != "hook-endpoints.test.definition.proof.secret" {
		t.Errorf("want a secret-reference fault, got %v", refusal)
	}
}
