//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/db"
)

const maintenanceSchedulePath = "/api/v1/triggers/schedules/maintenance/daily"
const maintenanceHistoryPath = maintenanceSchedulePath + "/occurrences"

func TestScheduleOperationsProofPauseResume(t *testing.T) {
	at := nextMaintenance(t)
	now := at.Add(-time.Hour)
	path := filepath.Join(t.TempDir(), "ordos.sqlite")
	configure := func(options *api.Options) {
		options.Now = func() time.Time { return now }
		options.Authenticator = elementCallers{}
	}
	s := scheduleOperationsServer(t, path, configure)
	publishMaintenance(t, s)
	assertNextSchedule(t, readScheduleStatus(t, s), at)
	scheduleProofRequest(t, s, "test-viewer", http.MethodGet, maintenanceSchedulePath, nil, http.StatusOK)
	scheduleProofRequest(t, s, "test-viewer", http.MethodPut, maintenanceSchedulePath+"/state", schedulePauseBody{Paused: true}, http.StatusForbidden)

	paused := changeSchedulePause(t, s, true)
	if !paused.Paused || paused.NextAt != nil {
		t.Fatalf("paused schedule = %+v, want paused with no next occurrence", paused)
	}
	if err := s.database.Close(); err != nil {
		t.Fatal(err)
	}
	s = scheduleOperationsServer(t, path, configure)
	t.Log("reopened SQLite after pausing the schedule")
	if paused = readScheduleStatus(t, s); !paused.Paused || paused.NextAt != nil {
		t.Fatalf("paused state after reopen = %+v", paused)
	}
	clock := scheduleClock{startedAt: now}
	now = at
	scheduleProofTick(t, s, &clock, now)
	readMaintenanceRuns(t, s, 0)
	readScheduleHistory(t, s, maintenanceHistoryPath, 0)

	// Resume after the second paused occurrence, before the scheduler has
	// seen that minute. Its grace window must not permit catch-up.
	missed := at.AddDate(0, 0, 1)
	now = missed.Add(30 * time.Second)
	next := missed.AddDate(0, 0, 1)
	assertNextSchedule(t, changeSchedulePause(t, s, false), next)
	scheduleProofTick(t, s, &clock, now)
	readMaintenanceRuns(t, s, 0)
	readScheduleHistory(t, s, maintenanceHistoryPath, 0)

	// A repeated resume within the upcoming occurrence's minute cannot move
	// the resume boundary and suppress this new occurrence.
	now = next.Add(time.Second)
	assertNextSchedule(t, changeSchedulePause(t, s, false), next.AddDate(0, 0, 1))
	scheduleProofTick(t, s, &clock, now)
	runs := readMaintenanceRuns(t, s, 2)
	scheduleRun(t, s, runs["refresh-index"].ID, next, "work")
	scheduleRun(t, s, runs["prune-cache"].ID, next, "finish")
	page := readScheduleHistory(t, s, maintenanceHistoryPath, 1)
	if !page.Items[0].ScheduledAt.Equal(next) {
		t.Fatalf("history contains a catch-up occurrence: %+v", page)
	}
}

func TestScheduleOperationsProofHistory(t *testing.T) {
	at := nextMaintenance(t)
	now := at.Add(-time.Hour)
	s := definitionServer(t, func(options *api.Options) { options.Now = func() time.Time { return now } })
	publishMaintenance(t, s)
	assertNextSchedule(t, readScheduleStatus(t, s), at)

	now = at
	if err := s.recordScheduledMinute(t.Context(), now.UTC()); err != nil {
		t.Fatal(err)
	}
	first := readScheduleHistory(t, s, maintenanceHistoryPath, 1).Items[0]
	if !first.ScheduledAt.Equal(at) || first.Timezone != "Europe/Paris" ||
		first.Element.Type != "maintenance" || first.Element.ID != "daily" {
		t.Fatalf("first occurrence = %+v", first)
	}
	for _, workflow := range []string{"prune-cache", "refresh-index"} {
		scheduleDelivery(t, first, workflow, "pending")
	}
	now = at.Add(time.Second)
	changeSchedulePause(t, s, true)
	scheduleProofTick(t, s, &scheduleClock{startedAt: now}, now)
	first = readScheduleHistory(t, s, maintenanceHistoryPath, 1).Items[0]
	for _, workflow := range []string{"prune-cache", "refresh-index"} {
		delivery := scheduleDelivery(t, first, workflow, "admitted")
		scheduleRun(t, s, delivery.Run, at, map[string]string{"prune-cache": "finish", "refresh-index": "work"}[workflow])
	}
	now = at.Add(time.Hour)
	changeSchedulePause(t, s, false)

	second := at.AddDate(0, 0, 1)
	now = second
	if err := s.recordScheduledMinute(t.Context(), second.UTC()); err != nil {
		t.Fatal(err)
	}
	previous := scheduleDelivery(t, first, "prune-cache", "admitted")
	scheduleProofRequest(t, s, "test-operator", http.MethodPost, "/api/v1/runs/"+previous.Run+":stop", nil, http.StatusOK)
	draft := createDraft(t, s)
	delete(draft.Definitions.Workflows, "prune-cache")
	draft = saveDraft(t, s, draft)
	scheduleProofRequest(t, s, "test-operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusOK)
	scheduleProofTick(t, s, &scheduleClock{startedAt: now}, now)

	latest := readScheduleHistory(t, s, maintenanceHistoryPath+"?limit=1", 1)
	if latest.Next == "" || !latest.Items[0].ScheduledAt.Equal(second) {
		t.Fatalf("latest history page = %+v, want the second occurrence and a continuation", latest)
	}
	scheduleDelivery(t, latest.Items[0], "refresh-index", "admitted")
	refusal := scheduleDelivery(t, latest.Items[0], "prune-cache", "refused")
	if refusal.Run != "" || refusal.Reason == "" {
		t.Fatalf("refusal = %+v, want a reason and no run", refusal)
	}
	encodedCursor := url.QueryEscape(latest.Next)
	scheduleProofRequest(t, s, "test-operator", http.MethodGet,
		"/api/v1/triggers/schedules/maintenance/other/occurrences?limit=1&cursor="+encodedCursor, nil, http.StatusBadRequest)
	older := readScheduleHistory(t, s, maintenanceHistoryPath+"?limit=1&cursor="+encodedCursor, 1)
	if older.Next != "" || older.Items[0].ID != first.ID {
		t.Fatalf("older history page = %+v, want only occurrence %s", older, first.ID)
	}
}

func assertNextSchedule(t *testing.T, status api.ScheduleStatus, at time.Time) {
	t.Helper()
	if status.Paused || status.NextAt == nil || !status.NextAt.Equal(at) || status.Element != "maintenance/daily" ||
		status.Timezone != "Europe/Paris" || len(status.Subscribers) != 2 || status.Subscribers[0].Workflow != "prune-cache" ||
		status.Subscribers[0].Step != "finish" || status.Subscribers[1].Workflow != "refresh-index" {
		t.Fatalf("schedule status = %+v, want both subscribers and the next occurrence at %s", status, at)
	}
}

func scheduleDelivery(t *testing.T, item api.ScheduleOccurrence, workflow, status string) api.ScheduleDelivery {
	t.Helper()
	if len(item.Deliveries) != 2 {
		t.Fatalf("occurrence %s has %d deliveries, want 2", item.ID, len(item.Deliveries))
	}
	for _, delivery := range item.Deliveries {
		if delivery.Workflow == workflow && delivery.Status == status {
			return delivery
		}
	}
	t.Fatalf("no %s delivery for %s in %+v", status, workflow, item)
	return api.ScheduleDelivery{}
}

func scheduleOperationsServer(t *testing.T, path string, configure func(*api.Options)) *server {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path, Readers: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return definitionServerWithDatabase(t, database, configure)
}

type schedulePauseBody struct {
	Paused bool `json:"paused"`
}

func changeSchedulePause(t *testing.T, s *server, paused bool) api.ScheduleStatus {
	t.Helper()
	body := scheduleProofRequest(t, s, "test-operator", http.MethodPut, maintenanceSchedulePath+"/state", schedulePauseBody{Paused: paused}, http.StatusOK)
	var result api.ScheduleStatus
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func readScheduleStatus(t *testing.T, s *server) api.ScheduleStatus {
	t.Helper()
	body := scheduleProofRequest(t, s, "test-operator", http.MethodGet, maintenanceSchedulePath, nil, http.StatusOK)
	var result api.ScheduleStatus
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func readScheduleHistory(t *testing.T, s *server, path string, count int) api.ScheduleOccurrencePage {
	t.Helper()
	body := scheduleProofRequest(t, s, "test-operator", http.MethodGet, path, nil, http.StatusOK)
	var page api.ScheduleOccurrencePage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != count {
		t.Fatalf("history contains %d occurrences, want %d", len(page.Items), count)
	}
	return page
}

func scheduleProofRequest(t *testing.T, s *server, token, method, path string, body any, status int) []byte {
	t.Helper()
	requestBody, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	response := call(t, s, token, method, path, body, status)
	t.Logf("%s %s %s -> %d %s", method, path, requestBody, status, response)
	return response
}
