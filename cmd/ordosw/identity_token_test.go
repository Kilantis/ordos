package main

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestIdentityTokenRejectsPositionalArguments(t *testing.T) {
	client, calls := serving(t, nil)
	var out, errs bytes.Buffer
	status := identityToken(t.Context(), client, []string{"unexpected", "--audience", "board"}, &out, &errs)
	if status != failureExitCode || len(calls.calls()) != 0 || out.Len() != 0 {
		t.Fatalf("status=%d requests=%d output=%q", status, len(calls.calls()), out.String())
	}
}

func TestIdentityTokenOutput(t *testing.T) {
	client, calls := serving(t, func(request call) *http.Response {
		if request.method != http.MethodPost || request.path != "/api/v1/jobRuns/e-1/identityToken" || request.body != `{"audience":"board"}` {
			t.Fatalf("unexpected request: %+v", request)
		}
		return jsonResponse(http.StatusOK, `{"token":"issued-token"}`)
	})
	var out, errs bytes.Buffer
	args := []string{"--audience", "board"}
	if status := identityToken(t.Context(), client, args, &out, &errs); status != 0 || out.String() != "issued-token\n" {
		t.Fatalf("status=%d output=%q errors=%q", status, out.String(), errs.String())
	}
	status := identityToken(t.Context(), client, args, refusedTokenOutput{}, &errs)
	if status != failureExitCode || !strings.Contains(errs.String(), "output closed") || strings.Contains(errs.String(), "issued-token") {
		t.Fatalf("status=%d errors=%q", status, errs.String())
	}
	if len(calls.calls()) != 2 {
		t.Fatalf("requests=%d", len(calls.calls()))
	}
}

type refusedTokenOutput struct{}

func (refusedTokenOutput) Write([]byte) (int, error) { return 0, errors.New("output closed") }
