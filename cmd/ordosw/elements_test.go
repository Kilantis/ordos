package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestEntriesPut_SendsOnlyTheNamedFieldsAndPrintsWarnings(t *testing.T) {
	to, server := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusOK, `{"key":"mr","title":"t","warnings":["element type intent declares no section reviews; the entry appears under Other"]}`)
	})
	var out, errs bytes.Buffer
	if status := runEntries(t.Context(), to, []string{"put", "mr", "--state", "done", "--clear", "detail", "--section", "reviews", "--link", ""}, &out, &errs); status != 0 {
		t.Fatalf("put failed: %s", errs.String())
	}
	sent := server.calls()
	if len(sent) != 1 || sent[0].method != http.MethodPut || sent[0].path != "/api/v1/jobRuns/e-1/entries/mr" {
		t.Fatalf("calls = %+v", sent)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(sent[0].body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 4 || body["state"] != "done" || body["section"] != "reviews" || body["detail"] != nil || body["link"] != nil {
		t.Fatalf("body = %v, want state and section set, detail and link cleared, nothing else", body)
	}
	if _, named := body["title"]; named {
		t.Fatalf("an omitted title was sent: %v", body)
	}
	if !strings.Contains(errs.String(), "warning: element type intent declares no section reviews") {
		t.Fatalf("stderr = %q, want the warning", errs.String())
	}
}

func TestEntries_RefusalsAndRetriedDeletion(t *testing.T) {
	to, server := serving(t, func(request call) *http.Response {
		return jsonResponse(http.StatusNotFound, `{"errorCode":"NOT_FOUND","message":"entry not found"}`)
	})
	for _, args := range [][]string{{"put", "mr"}, {"put"}, {"put", "mr", "--title", "t", "--clear", "title"}, {"put", "mr", "--clear", "colour"}, {"rename"}} {
		var out, errs bytes.Buffer
		if status := runEntries(t.Context(), to, args, &out, &errs); status == 0 {
			t.Errorf("entries %v succeeded", args)
		}
	}
	if len(server.calls()) != 0 {
		t.Fatalf("invalid commands reached ordos: %+v", server.calls())
	}
	var out, errs bytes.Buffer
	if status := runEntries(t.Context(), to, []string{"delete", "mr"}, &out, &errs); status != 0 {
		t.Fatalf("deleting an absent entry failed: %s", errs.String())
	}
	if sent := server.calls(); len(sent) != 1 || sent[0].method != http.MethodDelete || sent[0].path != "/api/v1/jobRuns/e-1/entries/mr" {
		t.Fatalf("calls = %+v", sent)
	}
}

func TestElements_SetCloseAndOpen(t *testing.T) {
	to, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	var out, errs bytes.Buffer
	for _, args := range [][]string{
		{"set", "--title", "ACME-21 · Show the areas", "--link", "https://tracker.example/ACME-21"},
		{"close", "--note", "Merged"},
		{"open"},
	} {
		if status := runElements(t.Context(), to, args, &out, &errs); status != 0 {
			t.Fatalf("elements %v failed: %s", args, errs.String())
		}
	}
	if status := runElements(t.Context(), to, []string{"set"}, &out, &errs); status == 0 {
		t.Fatal("set without a field succeeded")
	}
	sent := server.calls()
	want := []struct{ method, path, body string }{
		{http.MethodPatch, "/api/v1/jobRuns/e-1/element", `{"link":"https://tracker.example/ACME-21","title":"ACME-21 · Show the areas"}`},
		{http.MethodPost, "/api/v1/jobRuns/e-1/element:close", `{"note":"Merged"}`},
		{http.MethodPost, "/api/v1/jobRuns/e-1/element:open", `{}`},
	}
	if len(sent) != len(want) {
		t.Fatalf("calls = %+v", sent)
	}
	for i, call := range sent {
		if call.method != want[i].method || call.path != want[i].path || call.body != want[i].body {
			t.Errorf("call %d = %s %s %s, want %+v", i, call.method, call.path, call.body, want[i])
		}
	}
}

func TestUsage_ValuesAreSeparateReportsWithWarnings(t *testing.T) {
	to, server := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusOK, `{"warnings":["element type intent declares no counter coverage; it appears only in the statistics"]}`)
	})
	var errs bytes.Buffer
	if status := sendUsage(t.Context(), to, []string{"--count", "review-findings=2", "--value", "coverage=78.4"}, &errs); status != 0 {
		t.Fatalf("usage failed: %s", errs.String())
	}
	sent := server.calls()
	if len(sent) != 2 {
		t.Fatalf("calls = %+v, want a count report and a value report", sent)
	}
	var counts, values protocol.UsageReport
	if err := json.Unmarshal([]byte(sent[0].body), &counts); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(sent[1].body), &values); err != nil {
		t.Fatal(err)
	}
	if counts.Counts["review-findings"] != 2 || counts.Values != nil || values.Values["coverage"] != 78.4 || values.Counts != nil || values.Check() != nil {
		t.Fatalf("reports = %+v, %+v", counts, values)
	}
	if strings.Count(errs.String(), "warning:") != 2 {
		t.Fatalf("stderr = %q, want each report's warning", errs.String())
	}
	for _, args := range [][]string{{"--value", "coverage=NaN"}, {"--value", "coverage"}, {"--value", "a=1", "--value", "a=2"}} {
		if status := sendUsage(t.Context(), to, args, &errs); status == 0 {
			t.Errorf("usage %v succeeded", args)
		}
	}
}
