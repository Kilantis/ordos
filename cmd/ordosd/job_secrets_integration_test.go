//go:build integration

package main

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestJobSecretsGrantsAndLifetime(t *testing.T) {
	s := definitionServer(t)
	putTestSecrets(t, s, map[string]string{"on-demand": "one", "injected": "two", "private": "three"})
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	job := resourceAttempt(t, s, "secrets", objects.Access{Read: objects.ReadAccess{Secrets: []string{"on-demand"}}}, nil, false)
	attempt, err := s.engine.GetJobRun(t.Context(), job.Execution)
	if err != nil {
		t.Fatal(err)
	}
	attempt.ID = "injected-attempt"
	attempt.Spec.Attempt = 2
	attempt.Spec.Job.Access = objects.Access{}
	attempt.Spec.Job.Secrets = map[string]string{"TOKEN": "injected"}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	port := &jobsPort{server: s}
	for _, tc := range []struct{ id, name, want string }{{job.Execution, "on-demand", "one"}, {attempt.ID, "injected", "two"}} {
		got, err := port.ReadSecret(t.Context(), tc.id, tc.name)
		if err != nil || got != tc.want {
			t.Fatalf("read authorized secret: %q, %v", got, err)
		}
	}
	for _, name := range []string{"private", "injected", "missing"} {
		_, err := port.ReadSecret(t.Context(), job.Execution, name)
		var failure *api.Failure
		if !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
			t.Fatalf("read %s: %v", name, err)
		}
	}
	ended, now := workflow.JobRunSucceeded, time.Now().UTC()
	if err := s.workflows.UpdateJobRun(t.Context(), job.Execution, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &now, EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	if _, err := port.ReadSecret(t.Context(), job.Execution, "on-demand"); err == nil {
		t.Fatal("completed job read secret")
	}
}
