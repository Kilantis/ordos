package docker

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/moby/moby/api/types/container"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Reconciliation needs the execution ID to match expected work and the runtime
// handle to follow or stop the container, including after a server restart.
func TestListContainers_ReturnsExecutionIDsAndHandles(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.list = answers(http.StatusOK, []container.Summary{
		{ID: testContainerID, Labels: map[string]string{jobLabel: "17/0/build#1"}},
		{ID: "1b2c3d", Labels: map[string]string{jobLabel: "17/0/test#2", "team": "platform"}},
	})

	containers, err := runner.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	want := []contract.Container{
		{ExecutionID: "17/0/build#1", Handle: contract.Handle(testContainerID)},
		{ExecutionID: "17/0/test#2", Handle: contract.Handle("1b2c3d")},
	}
	if len(containers) != len(want) {
		t.Fatalf("containers = %v, want %v", containers, want)
	}
	for i, expected := range want {
		if containers[i] != expected {
			t.Errorf("container[%d] = %v, want %v", i, containers[i], expected)
		}
	}
}

// Stopped containers retain exit status for jobs that finished during downtime.
// Excluding them would lose outcomes and could cause unnecessary reruns.
func TestListContainers_IncludesStoppedContainersAndFiltersOwnership(t *testing.T) {
	runner, daemon := newTestRunner(t)

	if _, err := runner.ListContainers(t.Context()); err != nil {
		t.Fatalf("ListContainers: %v", err)
	}

	requests := daemon.sent(listing)
	if len(requests) != 1 {
		t.Fatalf("requests = %v, want one %s request", daemon.allRequests(), listing)
	}
	if got := requests[0].query.Get("all"); got != "1" {
		t.Errorf("all parameter = %q, want 1 to include stopped containers", got)
	}
	var filtered map[string]map[string]bool
	if err := json.Unmarshal([]byte(requests[0].query.Get("filters")), &filtered); err != nil {
		t.Fatalf("decode filters %q: %v", requests[0].query.Get("filters"), err)
	}
	for _, want := range []string{jobLabel, projectLabel + "=" + testProjectID} {
		if !filtered["label"][want] {
			t.Errorf("filters = %q, missing label %s", requests[0].query.Get("filters"), want)
		}
	}
}

// Keep empty execution labels discoverable for orphan cleanup.
func TestListContainers_IncludesEmptyJobLabel(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.list = answers(http.StatusOK, []container.Summary{
		{ID: testContainerID, Labels: map[string]string{jobLabel: ""}},
	})

	containers, err := runner.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	want := contract.Container{ExecutionID: "", Handle: contract.Handle(testContainerID)}
	if len(containers) != 1 || containers[0] != want {
		t.Errorf("containers = %v, want empty-label container %v", containers, []contract.Container{want})
	}
}

// A failed listing must not look like an empty runtime, which would mark all
// expected containers as lost. Include the socket for operator diagnosis.
func TestListContainers_FailureNamesSocket(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.list = answers(http.StatusInternalServerError, errorBody("no such image store"))

	containers, err := runner.ListContainers(t.Context())

	if err == nil {
		t.Fatalf("failed listing returned containers %v without error", containers)
	}
	if containers != nil {
		t.Errorf("failed listing returned containers %v, want nil", containers)
	}
	const want = "Docker daemon at " + testSocket + ": listing project containers: "
	if got := err.Error(); len(got) < len(want) || got[:len(want)] != want {
		t.Errorf("error = %v, want prefix %q", err, want)
	}
}
