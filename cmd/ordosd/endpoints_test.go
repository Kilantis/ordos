package main

import (
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestCompileHookEndpoints_ValidatesPersistedDefinitions(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*definitionsstore.Snapshot)
		field  string
	}{
		{"unknown secret", func(s *definitionsstore.Snapshot) { s.Endpoints[0].Definition.Proof.SecretRef = "missing" }, ".proof.secret"},
		{"invalid expression", func(s *definitionsstore.Snapshot) {
			trigger := s.Endpoints[0].Definition.Triggers["push"]
			trigger.When = "1 +"
			s.Endpoints[0].Definition.Triggers["push"] = trigger
		}, ".triggers.push.when"},
		{"overlapping path", func(s *definitionsstore.Snapshot) {
			second := s.Endpoints[0]
			second.ID = "second"
			second.Definition.Path += "/child"
			s.Endpoints = append(s.Endpoints, second)
		}, ".path"},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := endpointSnapshot()
			test.change(&snapshot)
			_, err := compileHookEndpoints(snapshot, map[string]string{"gitlab-token": "private-token-value"})
			var refused *definitions.Refusal
			if !errors.As(err, &refused) {
				t.Fatalf("compile = %v, want declaration refusal", err)
			}
			found := false
			for _, fault := range refused.Faults {
				if strings.HasSuffix(fault.Field, test.field) {
					found = true
				}
			}
			if !found {
				t.Fatalf("faults %+v do not identify %s", refused.Faults, test.field)
			}
			if strings.Contains(err.Error(), "private-token-value") {
				t.Fatalf("credential disclosed: %v", err)
			}
		})
	}
}

func TestCompileHookEndpoints_PreservesStoredSecretReference(t *testing.T) {
	snapshot := endpointSnapshot()
	compiled, err := compileHookEndpoints(snapshot, map[string]string{"gitlab-token": "private-token-value"})
	if err != nil {
		t.Fatal(err)
	}
	if !compiled.Covers("/api/v1/hooks/gitlab/push") {
		t.Fatal("valid endpoint was not compiled")
	}
	if snapshot.Endpoints[0].Definition.Proof.SecretRef != "gitlab-token" {
		t.Fatal("compilation changed the stored reference")
	}
}

func endpointSnapshot() definitionsstore.Snapshot {
	return definitionsstore.Snapshot{
		Endpoints: []definitions.HookEndpoint{{ID: "gitlab", Revision: 1, Definition: definitions.EndpointDeclaration{
			Path: "/api/v1/hooks/gitlab", Proof: definitions.ProofDeclaration{Type: hooks.ProofToken, Header: "X-Token", SecretRef: "gitlab-token"},
			Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `'issue/1'`}},
		}}},
		Workflows: map[string]workflow.Spec[definitions.Job]{"build": {
			Steps:    []workflow.Step[definitions.Job]{{Name: "compile"}},
			Triggers: []workflow.TriggerSubscription{{Endpoint: "gitlab", Trigger: "push"}},
		}},
	}
}
