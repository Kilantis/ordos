//go:build integration

package api_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

type testPrices struct{ *executionstore.Store }

type testExecutions map[string]api.Execution

func (e testExecutions) GetExecution(_ context.Context, id string) (api.Execution, error) {
	item, ok := e[id]
	if !ok {
		return api.Execution{}, api.Refuse(api.NotFound, "execution not found")
	}
	return item, nil
}

func (p testPrices) GetModelPrice(ctx context.Context, model string) (execution.ModelPrice, error) {
	price, err := p.Store.GetModelPrice(ctx, model)
	if errors.Is(err, executionstore.ErrNoModelPrice) {
		err = api.Refuse(api.NotFound, "model tariff not found")
	}
	return price, err
}
func (p testPrices) DeleteModelPrice(ctx context.Context, model string) error {
	err := p.Store.DeleteModelPrice(ctx, model)
	if errors.Is(err, executionstore.ErrNoModelPrice) {
		return api.Refuse(api.NotFound, "model tariff not found")
	}
	return err
}
func (p testPrices) PutModelPrice(ctx context.Context, price execution.ModelPrice, allowMissing bool) error {
	err := p.Store.PutModelPrice(ctx, price, allowMissing)
	if errors.Is(err, executionstore.ErrNoModelPrice) {
		return api.Refuse(api.NotFound, "model tariff not found")
	}
	return err
}

// reportingStores opens a database with a "build" workflow and running runs
// "a" and "b", each with one running attempt "<run>-job".
func reportingStores(t *testing.T) (*executionstore.Store, *reporting.Store) {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := executionstore.Schema("exec_")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	name, schema, err = workflowstore.Schema("flow_")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	name, schema, err = elementstore.Schema("flow_")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	records, err := elementstore.New(database, "flow_")
	if err != nil {
		t.Fatal(err)
	}
	prices, err := executionstore.New(database, "exec_")
	if err != nil {
		t.Fatal(err)
	}
	reports, err := reporting.New(database, "flow_", "exec_")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := workflowstore.New[string](database, "flow_", workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	runs.SetRunInitializer(func(ctx context.Context, tx *sql.Tx, runID string) error {
		return records.OpenForRunTx(ctx, tx, elementstore.RunStart{Type: "issue", ID: runID, Run: runID, Workflow: "build", At: testTime, Reopens: true})
	})
	spec := workflow.Spec[string]{Steps: []workflow.Step[string]{{Name: "step", Jobs: []workflow.Job[string]{{Name: "job"}}}}}
	if err = runs.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		element := workflow.Element{Type: "issue", ID: id}
		if err = runs.CreateRun(t.Context(), workflow.Run{ID: id, Spec: workflow.RunSpec{WorkflowID: "build", Element: element}, Status: workflow.RunStatus{State: workflow.RunRunning, Step: "step", StepEntry: 1, CreationTime: testTime}}, spec); err != nil {
			t.Fatal(err)
		}
		if err = runs.CreateJobRuns(t.Context(), []workflow.JobRun[string]{{ID: id + "-job", Spec: workflow.JobRunSpec[string]{RunID: id, WorkflowID: "build", Element: element, StepName: "step", StepEntry: 1, JobName: "job", Attempt: 1}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: testTime, StartNotBefore: testTime}}}); err != nil {
			t.Fatal(err)
		}
	}
	return prices, reports
}

func TestReporting_HTTPPricesPermissionsAndQueries(t *testing.T) {
	prices, reports := reportingStores(t)
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{"a": {ID: "a", Spec: workflow.RunSpec{WorkflowID: "build"}, Status: workflow.RunStatus{State: workflow.RunRunning}}}, attempts: []api.JobRun{{ID: "a-job", Number: 1}}}
	server, signer := newTestServer(t, f, func(o *api.Options) {
		o.ModelPrices = testPrices{prices}
		o.Reporting = reports
		o.Executions = testExecutions{"a-job": {Attempt: api.Attempt{ID: "a-job"}, Run: "a",
			Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("review this")}}}}
	})
	tariff := `{"model":"provider/model","currency":"USD","prices":{"input":"2","output":"4"}}`
	status, body := requestJSON(t, server, http.MethodPut, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", tariff, operatorHeaders())
	if status != http.StatusNotFound {
		t.Fatalf("put of a missing tariff: %d %v", status, body)
	}
	headers := operatorHeaders()
	headers["If-None-Match"] = "*"
	status, body = requestJSON(t, server, http.MethodPut, "/api/v1/models/cHJvdmlkZXIvbW9kZWw?allowMissing=true", tariff, headers)
	if status != 200 {
		t.Fatalf("put: %d %v", status, body)
	}
	headers = operatorHeaders()
	headers["If-Match"] = authRequest(t, server, http.MethodGet, "/models/cHJvdmlkZXIvbW9kZWw", "", headers).Header().Get("ETag")
	status, body = requestJSON(t, server, http.MethodPut, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", tariff, headers)
	if status != 200 {
		t.Fatalf("put to an existing tariff without allowMissing: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", "", operatorHeaders())
	if status != 200 || body["model"] != "provider/model" {
		t.Fatalf("get: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodPut, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", strings.Replace(tariff, `"2"`, `"-2"`, 1), headers)
	if status != 400 {
		t.Fatalf("invalid price: %d %v", status, body)
	}
	for _, id := range []string{"a", "b"} {
		if err := prices.RecordUsage(t.Context(), id+"-job", protocol.UsageReport{ID: strings.Repeat(id, 32), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "provider/model", Counts: map[string]int64{"input": 1000000}}}}, true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/api/v1/runs/a", "/api/v1/runs/a/jobs/a-job"} {
		status, body = requestJSON(t, server, http.MethodGet, path, "", operatorHeaders())
		if status != 200 || body["usage"].(map[string]any)["costs"].(map[string]any)["USD"] != "2" {
			t.Fatalf("detail lacks usage: %d %v", status, body)
		}
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/a/jobs", "", operatorHeaders())
	if status != 200 || body["jobs"].([]any)[0].(map[string]any)["usage"].(map[string]any)["tokens"] != "1000000" {
		t.Fatalf("attempt usage: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/a/jobs/a-job/usage", "", operatorHeaders())
	if status != 200 || body["items"].([]any)[0].(map[string]any)["pricing"].(map[string]any)["currency"] != "USD" {
		t.Fatalf("report price: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/a/jobs/missing/usage", "", operatorHeaders())
	if status != 404 {
		t.Fatalf("missing execution: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/statistics/usage?groupBy=element&limit=1", "", operatorHeaders())
	if status != 200 {
		t.Fatalf("usage: %d %v", status, body)
	}
	items := body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["usage"].(map[string]any)["costs"].(map[string]any)["USD"] != "2" {
		t.Fatalf("usage body: %v", body)
	}
	cursor := body["next"].(string)
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/statistics/usage?groupBy=element&limit=1&cursor="+url.QueryEscape(cursor), "", operatorHeaders())
	if status != 200 || body["items"].([]any)[0].(map[string]any)["key"] != `["issue","b"]` {
		t.Fatalf("next: %d %v", status, body)
	}
	for _, path := range []string{
		"/api/v1/statistics/usage?groupBy=workflow&cursor=" + url.QueryEscape(cursor),
		"/api/v1/statistics/runs?groupBy=model",
		"/api/v1/statistics/jobs?from=2026-10-01T00:00:00Z&to=2026-09-01T00:00:00Z",
		"/api/v1/elements?state=invalid",
	} {
		status, body = requestJSON(t, server, http.MethodGet, path, "", operatorHeaders())
		if status < 400 || status >= 500 {
			t.Fatalf("invalid query %s: %d %v", path, status, body)
		}
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/elements?workflow=build&state=running&status=open&limit=1", "", operatorHeaders())
	if status != 200 || len(body["items"].([]any)) != 1 || body["items"].([]any)[0].(map[string]any)["runs"] != float64(1) {
		t.Fatalf("elements: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/elements?status=closed", "", operatorHeaders())
	if status != 200 || len(body["items"].([]any)) != 0 {
		t.Fatalf("closed elements: %d %v", status, body)
	}
	for _, path := range []string{"/api/v1/statistics/runs?groupBy=workflow", "/api/v1/statistics/jobs?groupBy=step"} {
		status, body = requestJSON(t, server, http.MethodGet, path, "", operatorHeaders())
		if status != 200 || body["items"].([]any)[0].(map[string]any)["count"] != float64(2) {
			t.Fatalf("stats: %d %v", status, body)
		}
	}
	f.roles = []access.Role{access.RoleViewer}
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/models", "", operatorHeaders())
	if status != 200 {
		t.Fatal(status)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		path := "/api/v1/models/cHJvdmlkZXIvbW9kZWw"
		status, _ = requestJSON(t, server, method, path, tariff, operatorHeaders())
		if status != 403 {
			t.Fatalf("viewer write: %d", status)
		}
	}
	token, err := signer.Issue(access.Job{Execution: "a-job"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, headers := range []map[string]string{nil, {"Authorization": "Bearer " + token}} {
		for _, path := range []string{"/api/v1/models", "/api/v1/statistics/usage", "/api/v1/elements"} {
			status, _ = requestJSON(t, server, http.MethodGet, path, "", headers)
			if status != 403 {
				t.Fatalf("unauthorized read %s: %d", path, status)
			}
		}
	}
	f.roles = []access.Role{access.RoleOperator}
	status, body = requestJSON(t, server, http.MethodDelete, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", "", headers)
	if status != http.StatusNoContent {
		t.Fatalf("delete: %d %v", status, body)
	}
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/models/cHJvdmlkZXIvbW9kZWw", "", operatorHeaders())
	if status != 404 {
		t.Fatal(status)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/statistics/usage", "", operatorHeaders())
	if status != 200 || body["items"].([]any)[0].(map[string]any)["usage"].(map[string]any)["costs"].(map[string]any)["USD"] != "4" {
		t.Fatalf("deleted price rewrote history: %d %v", status, body)
	}
}

func TestReporting_HTTPDashboardParameters(t *testing.T) {
	usage, reports := reportingStores(t)
	for _, id := range []string{"a", "b"} {
		report := protocol.UsageReport{ID: strings.Repeat(id, 32), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "provider/model", Counts: map[string]int64{"input": 10}}}}
		if err := usage.RecordUsage(t.Context(), id+"-job", report, true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Reporting = reports })
	get := func(path string) (int, map[string]any) {
		t.Helper()
		return requestJSON(t, server, http.MethodGet, "/api/v1/statistics/"+path, "", operatorHeaders())
	}
	keys := func(body map[string]any) []string {
		result := []string{}
		for _, item := range body["items"].([]any) {
			result = append(result, item.(map[string]any)["key"].(string))
		}
		return result
	}

	status, body := get("usage?groupBy=run&run=b&run=a&limit=1")
	if status != 200 || !slices.Equal(keys(body), []string{"a"}) {
		t.Fatalf("usage per run: %d %v", status, body)
	}
	cursor := url.QueryEscape(body["next"].(string))
	status, body = get("usage?groupBy=run&run=b&run=a&limit=1&cursor=" + cursor)
	if status != 200 || !slices.Equal(keys(body), []string{"b"}) || body["next"] != nil {
		t.Fatalf("usage per run, next page: %d %v", status, body)
	}
	for _, changed := range []string{"run=a", "run=b&run=a&runState=running", "run=b&run=a&timeZone=Europe/Paris"} {
		status, body = get("usage?groupBy=run&limit=1&" + changed + "&cursor=" + cursor)
		if status != 400 {
			t.Fatalf("cursor reused with %s: %d %v", changed, status, body)
		}
	}
	status, body = get("usage?runState=failed&runState=cancelled")
	if status != 200 || len(body["items"].([]any)) != 0 {
		t.Fatalf("usage of failed runs: %d %v", status, body)
	}
	status, body = get("usage?runState=running")
	if status != 200 || body["items"].([]any)[0].(map[string]any)["runCount"] != float64(2) {
		t.Fatalf("usage of running runs: %d %v", status, body)
	}
	// testTime, 2026-03-04T10:00Z, is 19:00 in Tokyo.
	status, body = get("runs?groupBy=hour&timeZone=Asia/Tokyo")
	if status != 200 || !slices.Equal(keys(body), []string{"2026-03-04T19"}) {
		t.Fatalf("local hours: %d %v", status, body)
	}
	status, body = get("runs?time=ended&groupBy=day")
	if status != 200 || len(body["items"].([]any)) != 0 {
		t.Fatalf("no run has ended: %d %v", status, body)
	}
	status, body = get("jobs")
	if status != 200 || body["items"].([]any)[0].(map[string]any)["p95DurationSeconds"] != nil {
		t.Fatalf("unfinished attempts have no p95: %d %v", status, body)
	}

	for path, message := range map[string]string{
		"jobs?time=ended":                  "time belongs to run statistics",
		"usage?time=created":               "time belongs to run statistics",
		"runs?runState=failed":             "runState belongs to usage statistics",
		"jobs?runState=failed":             "runState belongs to usage statistics",
		"runs?groupBy=run":                 "run grouping belongs to usage statistics",
		"jobs?groupBy=run":                 "run grouping belongs to usage statistics",
		"usage?groupBy=day&timeZone=Mars":  "unknown time zone",
		"runs?groupBy=hour&timeZone=Local": "unknown time zone",
	} {
		status, body = get(path)
		if status != 400 || !strings.Contains(fmt.Sprint(body["message"]), message) {
			t.Fatalf("%s: %d %v, want 400 %q", path, status, body, message)
		}
	}
	for _, path := range []string{"runs?time=started", "usage?runState=lost", "usage?groupBy=minute"} {
		status, body = get(path)
		if status < 400 || status >= 500 {
			t.Fatalf("%s: %d %v", path, status, body)
		}
	}
}

func TestModelPriceProtectsConcurrentChanges(t *testing.T) {
	prices, _ := reportingStores(t)
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.ModelPrices = testPrices{prices} })
	const path = "/api/v1/models/cHJvdmlkZXIvbW9kZWw"
	const price = `{"model":"provider/model","currency":"USD","prices":{"input":"2"}}`
	create := operatorHeaders()
	create["If-None-Match"] = "*"
	if status, body := requestJSON(t, server, http.MethodPut, path+"?allowMissing=true", price, create); status != 200 {
		t.Fatal(status, body)
	}
	updated := strings.Replace(price, `"2"`, `"3"`, 1)
	if status, body := requestJSON(t, server, http.MethodPut, path+"?allowMissing=true", updated, create); status != 412 {
		t.Fatalf("create replaced an existing tariff: %d %v", status, body)
	}
	tag := func() string {
		t.Helper()
		status, body := requestJSON(t, server, http.MethodGet, "/api/v1/models", "", operatorHeaders())
		if status != 200 {
			t.Fatal(status, body)
		}
		return fmt.Sprintf("%q", body["items"].([]any)[0].(map[string]any)["etag"])
	}
	headers := operatorHeaders()
	headers["If-Match"] = tag()
	if status, body := requestJSON(t, server, http.MethodPut, path, updated, headers); status != 200 {
		t.Fatal(status, body)
	}
	if status, _ := requestJSON(t, server, http.MethodPut, path, price, headers); status != 412 {
		t.Errorf("stale edit: %d", status)
	}
	if status, _ := requestJSON(t, server, http.MethodDelete, path, "", headers); status != 412 {
		t.Errorf("stale delete: %d", status)
	}
	if stored, err := prices.GetModelPrice(t.Context(), "provider/model"); err != nil || stored.Prices["input"] != "3" {
		t.Fatal(stored, err)
	}
	headers["If-Match"] = tag()
	if status, body := requestJSON(t, server, http.MethodDelete, path, "", headers); status != 204 {
		t.Fatal(status, body)
	}
}
