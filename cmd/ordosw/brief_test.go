package main

import (
	"bytes"
	"net/http"
	"testing"
)

func TestShowBrief(t *testing.T) {
	client, calls := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{"text":"# Your job\n"}`) })
	for _, args := range [][]string{nil, {"--workflow"}} {
		var out, errs bytes.Buffer
		if status := showBrief(t.Context(), client, args, &out, &errs); status != 0 || out.String() != "# Your job\n" {
			t.Fatalf("%v: status %d, %q, %s", args, status, out.String(), errs.String())
		}
	}
	got := calls.calls()
	if len(got) != 2 || got[0].path != "/api/v1/jobRuns/e-1/brief" || got[0].query != "" || got[1].query != "workflow=true" {
		t.Fatalf("requests: %+v", got)
	}
	var out, errs bytes.Buffer
	if status := showBrief(t.Context(), client, []string{"review"}, &out, &errs); status == 0 || len(calls.calls()) != 2 {
		t.Fatal("brief accepted an argument")
	}
}

func TestBriefRejectsInvalidResponse(t *testing.T) {
	for _, body := range []string{"{}", "null", "{", `{"text":null}`} {
		client, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, body) })
		var out, errs bytes.Buffer
		if status := showBrief(t.Context(), client, nil, &out, &errs); status == 0 || out.Len() != 0 || errs.Len() == 0 {
			t.Errorf("body %q: status %d, out %q, err %q", body, status, out.String(), errs.String())
		}
	}
}
