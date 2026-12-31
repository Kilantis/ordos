package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestUsage_RetryKeepsReportAndNewCommandAddsConsumption(t *testing.T) {
	calls := 0
	to, server := serving(t, func(request call) *http.Response {
		calls++
		if calls == 1 {
			return jsonResponse(http.StatusServiceUnavailable, `{}`)
		}
		return jsonResponse(http.StatusOK, `{}`)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var errs bytes.Buffer
	args := []string{"--count", "seconds=1.25", "--count", "warnings=0"}
	if status := sendUsage(ctx, to, args, &errs); status != 0 {
		t.Fatalf("usage failed: %s", errs.String())
	}
	if status := sendUsage(ctx, to, args, &errs); status != 0 {
		t.Fatalf("second usage failed: %s", errs.String())
	}
	sent := server.calls()
	if len(sent) != 3 || sent[0].body != sent[1].body || sent[1].body == sent[2].body {
		t.Fatalf("report retry/identity = %+v", sent)
	}
	for _, request := range sent {
		if request.path != "/api/v1/jobRuns/e-1/usage" {
			t.Fatalf("usage path=%s", request.path)
		}
		var report protocol.UsageReport
		if err := json.Unmarshal([]byte(request.body), &report); err != nil {
			t.Fatal(err)
		}
		if err := report.Check(); err != nil {
			t.Fatal(err)
		}
		if report.Tokens != nil || report.Counts["seconds"] != 1.25 || report.Counts["warnings"] != 0 {
			t.Fatalf("usage payload=%+v", report)
		}
	}
}

func TestUsage_InvalidCountsNeverReachHost(t *testing.T) {
	to, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	for _, args := range [][]string{
		{},
		{"--model", "a", "--count", "input=1"},
		{"--count", "files=-1"},
		{"--count", "files=1", "--count", "files=2"},
		{"--count", "files=1e309"},
		{"--count", "files=NaN"},
		{"--count", "files=Inf"},
	} {
		var errs bytes.Buffer
		if status := sendUsage(t.Context(), to, args, &errs); status == 0 {
			t.Fatalf("invalid usage accepted: %v", args)
		}
	}
	if len(server.calls()) != 0 {
		t.Fatal("invalid usage reached host")
	}
}

func TestTokens_CommandAndValidation(t *testing.T) {
	to, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	var errs bytes.Buffer
	if status := sendTokens(t.Context(), to, []string{"--model", "model-a", "--input", "123", "--output", "0", "--cached-input", "20"}, &errs); status != 0 {
		t.Fatalf("tokens: %s", &errs)
	}
	var report protocol.UsageReport
	if err := json.Unmarshal([]byte(server.calls()[0].body), &report); err != nil {
		t.Fatal(err)
	}
	if report.Counts != nil || report.Tokens == nil || report.Tokens.Model != "model-a" || report.Tokens.Counts["input"] != 123 || report.Tokens.Counts["cached-input"] != 20 {
		t.Fatalf("token payload = %+v", report)
	}
	if output, ok := report.Tokens.Counts["output"]; !ok || output != 0 {
		t.Fatal("explicit output zero lost")
	}
	for _, args := range [][]string{
		{"--input", "1", "--output", "2"},
		{"--model", "a", "--output", "2"},
		{"--model", "a", "--input", "-1", "--output", "2"},
		{"--model", "a", "--input", "1.5", "--output", "2"},
		{"--model", "a", "--input", "9223372036854775808", "--output", "2"},
		{"--model", "a", "--input", "1", "--output", "2", "--cached-input", "2"},
	} {
		if sendTokens(t.Context(), to, args, &errs) == 0 {
			t.Fatalf("invalid tokens accepted: %v", args)
		}
	}
	if len(server.calls()) != 1 {
		t.Fatal("invalid tokens reached host")
	}
}

func TestTokens_AdditionalCategories(t *testing.T) {
	to, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	base := []string{"--model", "a", "--input", "10", "--output", "2"}
	var errs bytes.Buffer
	if status := sendTokens(t.Context(), to, append(base, "--count", "cache-write=3"), &errs); status != 0 {
		t.Fatal(errs.String())
	}
	var report protocol.UsageReport
	if err := json.Unmarshal([]byte(server.calls()[0].body), &report); err != nil {
		t.Fatal(err)
	}
	if report.Tokens.Counts["cache-write"] != 3 {
		t.Fatal(report)
	}
	for _, extra := range [][]string{{"--count", "input=3"}, {"--count", "cached-input=3"}, {"--count", "cache-write=1.5"}, {"--count", "cache-write=3", "--count", "cache-write=4"}} {
		if sendTokens(t.Context(), to, append(base, extra...), &errs) == 0 {
			t.Fatalf("accepted %v", extra)
		}
	}
	if len(server.calls()) != 1 {
		t.Fatal("invalid token counts reached server")
	}
}

func TestUsage_ReceivesWarningsForEveryValidCounter(t *testing.T) {
	report := protocol.UsageReport{ID: strings.Repeat("a", 32), Usage: protocol.Usage{Counts: map[string]float64{}}}
	var warnings []string
	for i := range 32 {
		name := fmt.Sprintf("%02d", i) + strings.Repeat("x", 62)
		report.Counts[name] = 1
		warnings = append(warnings, fmt.Sprintf("element type intent declares no counter %s; it appears only in the statistics", name))
	}
	if err := report.Check(); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(struct {
		Warnings []string `json:"warnings"`
	}{warnings})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= maxRefusalBytes {
		t.Fatal("fixture must exceed the error diagnostic limit")
	}
	to, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, string(body)) })
	got, err := to.reportUsage(t.Context(), report)
	if err != nil || !slices.Equal(got, warnings) {
		t.Fatalf("received %d of %d warnings: %v", len(got), len(warnings), err)
	}
}

func TestUsageValidatesBothReportsBeforeSending(t *testing.T) {
	client, server := serving(t, nil)
	var errs bytes.Buffer
	if sendUsage(t.Context(), client, []string{"--count", "files=1", "--value", " bad=1"}, &errs) == 0 || len(server.calls()) != 0 {
		t.Errorf("sent %d requests for invalid usage", len(server.calls()))
	}
}
