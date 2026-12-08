//go:build integration

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
)

// Registry credentials are resolved when a container is launched, not captured
// with the attempt as job secrets are. An image is pulled at launch, so a
// rotated credential must apply to the next launch, including a retry of an
// attempt created before the change.
func TestRegistryCredentialsResolveAtLaunchRatherThanCapture(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()

	none, err := s.launcher.registries(t.Context())
	if err != nil || len(none) != 0 {
		t.Fatalf("credentials without a configured registry = %+v, error=%v", none, err)
	}

	const original, rotated = "original-registry-password", "rotated-registry-password"
	if err := s.vault.PutRegistry(t.Context(), "registry.example", "team", original, "operator", true); err != nil {
		t.Fatalf("store the credential: %v", err)
	}
	first, err := s.launcher.registries(t.Context())
	if err != nil {
		t.Fatalf("resolve credentials: %v", err)
	}
	if len(first) != 1 || first[0].Host != "registry.example" || first[0].Password != original {
		t.Fatalf("resolved credentials = %d entries for %+v", len(first), hosts(first))
	}

	if err := s.vault.PutRegistry(t.Context(), "registry.example", "team", rotated, "operator", false); err != nil {
		t.Fatalf("rotate the credential: %v", err)
	}
	next, err := s.launcher.registries(t.Context())
	if err != nil {
		t.Fatalf("resolve credentials after rotation: %v", err)
	}
	if len(next) != 1 || next[0].Password != rotated {
		t.Fatal("a launch after rotation still used the previous credential")
	}

	if err := s.vault.DeleteRegistry(t.Context(), "registry.example", "operator"); err != nil {
		t.Fatalf("delete the credential: %v", err)
	}
	removed, err := s.launcher.registries(t.Context())
	if err != nil || len(removed) != 0 {
		t.Fatalf("credentials after deletion = %+v, error=%v", hosts(removed), err)
	}
}

// hosts names credentials in a diagnostic without disclosing their passwords.
func hosts(registries []runner.Registry) []string {
	names := make([]string, 0, len(registries))
	for _, registry := range registries {
		names = append(names, registry.Host)
	}
	return names
}

// A runtime diagnostic can quote what the server gave it. A registry password
// must be masked there like the attempt's own secrets.
func TestRegistryPasswordsAreMaskedInRuntimeDiagnostics(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	const password = "private-registry-password"
	if err := s.vault.PutRegistry(t.Context(), "registry.example", "team", password, "operator", true); err != nil {
		t.Fatalf("store the credential: %v", err)
	}
	// Masking reads the attempt's captured secrets first; an attempt that
	// captured none still has a record.
	if _, err := s.vault.CaptureAttemptValues(t.Context(), "attempt", nil, nil); err != nil {
		t.Fatalf("capture the attempt values: %v", err)
	}

	diagnostic := s.launcher.maskRuntimeDiagnostic("attempt",
		"ImagePullBackOff: authenticating as team with "+password)

	if strings.Contains(diagnostic, password) {
		t.Fatalf("the diagnostic discloses the registry password: %s", diagnostic)
	}
	if !strings.Contains(diagnostic, "[REDACTED]") {
		t.Errorf("the password was dropped instead of masked: %s", diagnostic)
	}
}

func TestRegistryLookupFailureReleasesLaunch(t *testing.T) {
	for _, mode := range []string{"settled", "settlement unavailable", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			l, database := recoveryLauncher(t)
			recoverySQL(t, database, `UPDATE ordos_job_runs SET state='creating' WHERE id='attempt'`)
			// The fixture has no registry table, so credential lookup fails
			// while the workflow and execution stores remain available.
			var err error
			l.vault, err = authstore.NewVault(database, "ordos_", make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "settlement unavailable" {
				recoverySQL(t, database, `CREATE TRIGGER refuse_completion BEFORE UPDATE ON ordos_job_runs BEGIN SELECT RAISE(ABORT, 'completion unavailable'); END`)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			l.watching["attempt"] = attemptWatch{stop: cancel}
			if mode == "cancelled" {
				cancel()
			}
			runtime := &fakeRuntime{}
			l.runner = runtime
			l.launchContainer(ctx, "attempt", execution.Launch{})
			if l.hasWatch("attempt") || ctx.Err() == nil {
				t.Fatal("credential failure retained a watch or creation context")
			}
			if runtime.starts != 0 {
				t.Fatal("container started without registry credentials")
			}
			attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
			if err != nil {
				t.Fatal(err)
			}
			closed, err := l.executions.Log("attempt").IsClosed(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if mode == "settled" {
				if attempt.Status.State != workflow.JobRunFailed || attempt.Status.Result.Failure.Kind != workflow.FailureCreate || !closed {
					t.Fatalf("credential failure not durably closed: status=%+v closed=%t", attempt.Status, closed)
				}
			} else if attempt.Status.State != workflow.JobRunCreating || closed {
				t.Fatalf("recoverable attempt lost: status=%+v closed=%t", attempt.Status, closed)
			}
		})
	}
}

func TestRegistryRotationDoesNotExposeLaunchPassword(t *testing.T) {
	l, database := recoveryLauncher(t)
	name, schema, err := authenticationSchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	l.vault, err = authstore.NewVault(database, "ordos_", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.vault.CaptureAttemptValues(t.Context(), "attempt", nil, nil); err != nil {
		t.Fatal(err)
	}
	const password = "original-private-registry-password"
	if err := l.vault.PutRegistry(t.Context(), "registry.example", "team", password, "operator", true); err != nil {
		t.Fatal(err)
	}
	l.registerWatch("attempt")
	l.runner = observedRuntime{start: func(ctx context.Context, job runner.Job) (runner.Handle, error) {
		if len(job.Registries) != 1 || job.Registries[0].Password != password {
			t.Fatal("launch did not receive the original credential")
		}
		if err := l.vault.PutRegistry(ctx, "registry.example", "team", "rotated-password", "operator", false); err != nil {
			t.Fatal(err)
		}
		return "", fmt.Errorf("authentication failed with %s", password)
	}}
	l.launchContainer(t.Context(), "attempt", execution.Launch{})
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(attempt.Status.Result.Detail, password) || !strings.Contains(attempt.Status.Result.Detail, "[REDACTED]") {
		t.Fatalf("rotated launch credential was not masked: %s", attempt.Status.Result.Detail)
	}
}
