package api_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestRunJobs_OnePageAndRunBoundCursor(t *testing.T) {
	f := &testProject{
		authenticated: true, roles: []access.Role{access.RoleViewer},
		runs:     map[string]workflow.Run{"r-1": {ID: "r-1"}, "r-2": {ID: "r-2"}},
		attempts: []api.JobRun{{ID: "e-1"}}, attemptNext: "row-7",
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs?limit=1", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("list attempts: %d", status)
	}
	if len(f.attemptQueries) != 1 || f.attemptQueries[0].RunID != "r-1" || f.attemptQueries[0].Limit != 1 {
		t.Fatalf("want one bounded query for r-1, got %+v", f.attemptQueries)
	}
	cursor, ok := body["next"].(string)
	if !ok || cursor == "" {
		t.Fatalf("missing continuation: %v", body)
	}
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-2/jobs?cursor="+url.QueryEscape(cursor), "", operatorHeaders())
	if status != http.StatusBadRequest || len(f.attemptQueries) != 1 {
		t.Fatalf("cross-run cursor status %d, queries %+v", status, f.attemptQueries)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs?limit=2&cursor="+url.QueryEscape(cursor), "", operatorHeaders())
	if status != http.StatusOK || len(f.attemptQueries) != 2 || f.attemptQueries[1].Cursor != "row-7" || f.attemptQueries[1].Limit != 2 {
		t.Fatalf("continuation status %d, queries %+v", status, f.attemptQueries)
	}
	if jobs, ok := body["jobs"].([]any); !ok || len(jobs) != 0 {
		t.Fatalf("empty final page: %v", body)
	}
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs/missing/jobs", "", operatorHeaders())
	if status != http.StatusNotFound || len(f.attemptQueries) != 2 {
		t.Fatalf("absent run status %d, queries %+v", status, f.attemptQueries)
	}
}

func TestLog_ExecutionIdentityAndOperatorBoundary(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer},
		runs: map[string]workflow.Run{"r-1": {ID: "r-1"}},
		attempts: []api.JobRun{
			{ID: "entry-1-attempt-1", RunID: "r-1"},
			{ID: "entry-3-attempt-1", RunID: "r-1"},
		}}
	server, signer := newTestServer(t, f)
	for _, execution := range []string{"entry-1-attempt-1", "entry-3-attempt-1"} {
		status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs/"+execution+"/logs?after=2&limit=7", "", operatorHeaders())
		if status != http.StatusOK || f.logID != execution || f.logQuery.After != 2 || f.logQuery.Limit != 7 {
			t.Fatalf("execution %s: status %d, read %s %+v", execution, status, f.logID, f.logQuery)
		}
	}
	token, err := signer.Issue(access.Job{Execution: "entry-1-attempt-1"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	f.logID = ""
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs/entry-1-attempt-1/logs", "", map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusForbidden || f.logID != "" {
		t.Fatalf("worker accessed operator logs: status %d, read %s", status, f.logID)
	}
}

// testExecutions answers by execution ID alone, exactly as the engine port
// does: the run-scoping check belongs to the route, not to this dependency.
type testExecutionStore map[string]api.Execution

func (e testExecutionStore) GetExecution(_ context.Context, id string) (api.Execution, error) {
	item, found := e[id]
	if !found {
		return api.Execution{}, api.Refuse(api.NotFound, "execution not found")
	}
	return item, nil
}

// TestRunJobs_ScopedToTheirRun covers the run-scoping check the nested routes
// add: a job execution reached through a run that did not produce it is not
// found, rather than read across runs.
func TestRunJobs_ScopedToTheirRun(t *testing.T) {
	f := &testProject{
		authenticated: true, roles: []access.Role{access.RoleViewer},
		runs:     map[string]workflow.Run{"r-1": {ID: "r-1"}, "r-2": {ID: "r-2"}},
		attempts: []api.JobRun{{ID: "j-1", RunID: "r-1", StepName: "build", JobName: "compile", Number: 1}},
	}
	server, _ := newTestServer(t, f, func(o *api.Options) {
		o.Executions = testExecutionStore{"j-1": {Attempt: api.Attempt{ID: "j-1"}, Run: "r-1"}}
	})
	for _, suffix := range []string{"", "/logs", "/usage"} {
		if status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs/j-1"+suffix, "", operatorHeaders()); status != http.StatusOK {
			t.Errorf("own run %s: status %d, want 200", suffix, status)
		}
		status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-2/jobs/j-1"+suffix, "", operatorHeaders())
		if status != http.StatusNotFound {
			t.Errorf("another run %s: status %d, want 404", suffix, status)
		}
	}
	if f.logID != "j-1" {
		t.Errorf("log read %q, want the run's own job", f.logID)
	}
}

// TestRunJobs_RunSummarizesItsStepEntries covers the workflow field embedded in
// one run's read: step entries in the order they happened, each with its jobs.
func TestRunJobs_RunSummarizesItsStepEntries(t *testing.T) {
	f := &testProject{
		authenticated: true, roles: []access.Role{access.RoleViewer},
		runs: map[string]workflow.Run{"r-1": {
			ID:   "r-1",
			Spec: workflow.RunSpec{WorkflowID: "release", WorkflowRevision: 4},
			// Declaration order puts review before build; execution did the
			// opposite, and entered build twice.
			Pipeline: []workflow.RunStep{{Name: "review", Entries: []int{2}}, {Name: "build", Entries: []int{1, 3}}},
			Status:   workflow.RunStatus{State: workflow.RunRunning},
		}},
		attempts: []api.JobRun{
			{ID: "j-1", RunID: "r-1", StepName: "build", StepEntry: 1, JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunFailed}},
			{ID: "j-2", RunID: "r-1", StepName: "build", StepEntry: 1, JobName: "compile", Number: 2, Status: workflow.JobRunStatus{State: workflow.JobRunSucceeded}},
			{ID: "j-3", RunID: "r-1", StepName: "review", StepEntry: 2, JobName: "read", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunSucceeded}},
			{ID: "j-4", RunID: "r-1", StepName: "build", StepEntry: 3, JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunRunning}},
		},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read run: status %d, want 200", status)
	}
	shown, _ := body["workflow"].(map[string]any)
	if shown["id"] != "release" || shown["revision"] != float64(4) {
		t.Fatalf("workflow identity = %v", shown)
	}
	steps, _ := shown["steps"].([]any)
	if len(steps) != 3 {
		t.Fatalf("step entries = %v, want the three visits in execution order", steps)
	}
	var visited []string
	for _, entry := range steps {
		step, _ := entry.(map[string]any)
		visited = append(visited, step["name"].(string))
	}
	if visited[0] != "build" || visited[1] != "review" || visited[2] != "build" {
		t.Fatalf("visits = %v, want build, review, build", visited)
	}
	first, _ := steps[0].(map[string]any)
	jobs, _ := first["jobs"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("first visit jobs = %v, want the repeated attempts folded into one job", jobs)
	}
	compile, _ := jobs[0].(map[string]any)
	if compile["name"] != "compile" || compile["state"] != "succeeded" {
		t.Errorf("job = %v, want compile in its latest state", compile)
	}
	if attempts, _ := compile["attempts"].([]any); len(attempts) != 2 || attempts[0] != "j-1" || attempts[1] != "j-2" {
		t.Errorf("attempt IDs = %v, want both in order", compile["attempts"])
	}
}
