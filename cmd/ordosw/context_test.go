package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestContextUsesCurrentAttempt(t *testing.T) {
	client, calls := serving(t, func(request call) *http.Response {
		return jsonResponse(http.StatusOK, `{"runId":"run-one","languages":{"exchange":"fr","documentation":"en","additional":[]},"access":{"read":{"memory":["run"]}}}`)
	})
	var out, errs bytes.Buffer
	if status := showContext(t.Context(), client, nil, &out, &errs); status != 0 {
		t.Fatal(errs.String())
	}
	var result corpus.JobContext
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.RunID != "run-one" || result.Languages.Exchange != "fr" {
		t.Fatalf("context: %s %v", out.String(), err)
	}
	if got := calls.calls(); len(got) != 1 || got[0].path != "/api/v1/jobRuns/e-1/context" {
		t.Fatalf("requests: %+v", got)
	}
	if status := showContext(t.Context(), client, []string{"--run-id", "other"}, &out, &errs); status == 0 || len(calls.calls()) != 1 {
		t.Fatal("context accepted arguments")
	}
}
