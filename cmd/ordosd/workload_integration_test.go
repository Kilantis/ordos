//go:build integration

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestWorkloadIdentityRequiresRunningAttempt(t *testing.T) {
	port := &workloadPort{issuer: "https://ordos.example"}
	s := definitionServer(t, func(o *api.Options) {
		o.Workload = port
		o.APIURL = port.issuer
	})
	port.Vault = s.vault
	port.server = s
	if err := s.vault.EnsureWorkloadKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []workflow.JobRunState{
		workflow.JobRunRunning, workflow.JobRunInterrupting,
		workflow.JobRunSucceeded, workflow.JobRunFailed,
		workflow.JobRunCancelled, workflow.JobRunInterrupted,
	} {
		t.Run(string(state), func(t *testing.T) {
			job := resourceAttempt(t, s, string(state), objects.Access{}, nil, false)
			at := time.Now().UTC()
			token, err := signer.Issue(job, at)
			if err != nil {
				t.Fatal(err)
			}
			if state != workflow.JobRunRunning {
				if err := s.workflows.UpdateJobRun(t.Context(), job.Execution, workflow.JobRunRunning, workflow.JobRunUpdate{State: &state, StateSince: &at}); err != nil {
					t.Fatal(err)
				}
			}
			request := httptest.NewRequest(http.MethodPost, "/api/v1/jobRuns/"+job.Execution+"/identityToken", strings.NewReader(`{"audience":"https://external.example"}`))
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			s.api.ServeHTTP(response, request)
			want := http.StatusForbidden
			if state == workflow.JobRunRunning || state == workflow.JobRunInterrupting {
				want = http.StatusOK
			}
			if response.Code != want {
				t.Fatalf("identity token in state %s: status=%d, want=%d", state, response.Code, want)
			}
		})
	}
}
