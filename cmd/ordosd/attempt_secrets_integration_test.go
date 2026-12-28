//go:build integration

package main

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestAttemptMaskValues_OnlyReferencedSecretsAndWorkerTokens(t *testing.T) {
	l, database := recoveryLauncher(t)
	s := &server{database: database}
	putTestSecrets(t, s, map[string]string{"registry": "s3cret", "unused": "other"})
	l.vault = s.vault
	l.watching["attempt"] = attemptWatch{token: "access-token", refreshToken: "refresh-token"}
	captured, err := l.attemptValues("attempt", definitions.Job{Secrets: map[string]string{"TOKEN": "registry"}})
	values := l.maskValues("attempt", captured.Secrets)
	if err != nil || len(values) != 3 || !slices.Contains(values, "s3cret") || !slices.Contains(values, "access-token") || !slices.Contains(values, "refresh-token") || slices.Contains(values, "other") {
		t.Fatalf("mask values = %v, error = %v", values, err)
	}
}

func TestAttemptValuesComposeAndMaskAfterRotationAndRestart(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.close()
		}
	}()
	const original, replacement = "original-private-deploy-value", "replacement-private-deploy-value"
	const firstRegion, secondRegion = "eu-west", "eu-central"
	if err := s.vault.PutSecret(t.Context(), "deploy", original, "operator", true); err != nil {
		t.Fatal(err)
	}
	if err := s.vault.PutParameter(t.Context(), "region", firstRegion, "operator", true); err != nil {
		t.Fatal(err)
	}
	spec := workflow.JobRunSpec[definitions.Job]{RunID: "run", StepName: "build", JobName: "compile", Job: definitions.Job{Image: "alpine",
		Secrets: map[string]string{"DEPLOY_TOKEN": "deploy"}, Parameters: map[string]string{"REGION": "region"}}}
	first, _, err := s.launcher.compose("attempt-before-rotation", spec, spec.Element)
	if err != nil || first.Environment["DEPLOY_TOKEN"] != original || first.Environment["REGION"] != firstRegion {
		t.Fatalf("first environment=%v error=%v", first.Environment, err)
	}
	if err := s.vault.PutSecret(t.Context(), "deploy", replacement, "operator", false); err != nil {
		t.Fatal(err)
	}
	if err := s.vault.PutParameter(t.Context(), "region", secondRegion, "operator", false); err != nil {
		t.Fatal(err)
	}
	s.close()
	s = nil
	s, err = open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	relaunched, _, err := s.launcher.compose("attempt-before-rotation", spec, spec.Element)
	if err != nil || relaunched.Environment["DEPLOY_TOKEN"] != original || relaunched.Environment["REGION"] != firstRegion {
		t.Fatalf("restarted environment=%v error=%v", relaunched.Environment, err)
	}
	captured, err := s.launcher.attemptValues("attempt-before-rotation", spec.Job)
	maskValues := s.launcher.maskValues("attempt-before-rotation", captured.Secrets)
	// A parameter is configuration: it stays readable in records and diagnostics.
	if err != nil || !slices.Contains(maskValues, original) || slices.Contains(maskValues, replacement) || slices.Contains(maskValues, firstRegion) {
		t.Fatalf("manifest masking values=%v error=%v", maskValues, err)
	}
	diagnostic := s.launcher.maskRuntimeDiagnostic("attempt-before-rotation", "runtime reported "+original+" in "+firstRegion+" alongside "+replacement)
	if strings.Contains(diagnostic, original) || !strings.Contains(diagnostic, "[REDACTED]") || !strings.Contains(diagnostic, replacement) || !strings.Contains(diagnostic, firstRegion) {
		t.Fatalf("runtime masking used wrong secret generation: %s", diagnostic)
	}
	next, _, err := s.launcher.compose("attempt-after-rotation", spec, spec.Element)
	if err != nil || next.Environment["DEPLOY_TOKEN"] != replacement || next.Environment["REGION"] != secondRegion {
		t.Fatalf("new attempt environment=%v error=%v", next.Environment, err)
	}
}

func TestFileSecretsCapturedWithoutContainerEnvironment(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	l := s.launcher
	putTestSecrets(t, s, map[string]string{"auth": "original-auth"})
	l.vault = s.vault
	job := definitions.Job{Image: "alpine", SecretFiles: []definitions.SecretFile{{Secret: "auth", Path: "~/.tool/auth.json"}}}
	spec := workflow.JobRunSpec[definitions.Job]{RunID: "run", StepName: "step", JobName: "job", Job: job}
	launch, _, err := l.compose("file-attempt", spec, spec.Element)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range launch.Environment {
		if value == "original-auth" {
			t.Fatal("file secret leaked into environment")
		}
	}
	if err := s.vault.PutSecret(t.Context(), "auth", "rotated-auth", "operator", false); err != nil {
		t.Fatal(err)
	}
	values, err := l.attemptValues("file-attempt", job)
	if err != nil || values.Secrets["auth"] != "original-auth" {
		t.Fatal("file secret snapshot not preserved", err)
	}
	if !workflowUsesSecret(workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Jobs: []workflow.Job[definitions.Job]{{Spec: job}}}}}, "auth") {
		t.Fatal("file secret absent from authorization/deletion references")
	}
}
