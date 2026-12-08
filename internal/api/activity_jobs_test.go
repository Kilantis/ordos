package api_test

import (
	"net/http"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestActivityFiltersStepPassage(t *testing.T) {
	b := &activityObjectBackend{}
	f := &testProject{
		authenticated: true, roles: []access.Role{access.RoleOperator},
		runs: map[string]workflow.Run{"r": {ID: "r"}},
		attempts: []api.JobRun{
			{ID: "first", RunID: "r", StepName: "review", StepEntry: 1},
			{ID: "second", RunID: "r", StepName: "review", StepEntry: 3},
			{ID: "parallel", RunID: "r", StepName: "review", StepEntry: 3},
			{ID: "other-run", RunID: "other", StepName: "review", StepEntry: 3},
		},
	}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Objects = b })
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?resource=objects&stepEntry=3", "", operatorHeaders())
	if status != http.StatusOK || !slices.Equal(b.filter.JobRunIDs, []string{"second", "parallel"}) {
		t.Fatalf("step filter: %d %+v %+v", status, b.filter, body)
	}
	cursor := body["next"].(string)
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?resource=objects&stepEntry=1&cursor="+cursor, "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("cursor reused for another passage: %d", status)
	}
	calls := b.calls
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?resource=objects&stepEntry=3&jobRunId=first", "", operatorHeaders())
	if status != http.StatusOK || len(body["items"].([]any)) != 0 || b.calls != calls {
		t.Fatalf("job outside passage: %d %+v", status, body)
	}
}
