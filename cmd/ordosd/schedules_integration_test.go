//go:build integration

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

const maintenanceRunsPath = "/api/v1/runs?element=maintenance&id=daily"

func TestScheduleProofDeliversToTwoSubscribers(t *testing.T) {
	s := definitionServer(t)
	runtime := &standbyRuntime{}
	s.engine = workflow.New[definitions.Job](runtime, s.workflows, configuration.Defaults().WorkflowConfig())
	publishMaintenance(t, s)
	ctx := t.Context()
	at := nextMaintenance(t)
	clock := scheduleClock{startedAt: at.Add(-time.Hour)}

	blocker, err := s.engine.CreateRun(ctx, workflow.RunRequest{
		WorkflowID: "refresh-index", Element: workflow.Element{Type: "maintenance", ID: "capacity-fixture"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.engine.RunScheduler(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runtime.started) != 1 {
		t.Fatalf("capacity fixture started %d attempts, want 1", len(runtime.started))
	}

	scheduleProofTick(t, s, &clock, at.Add(-time.Second))
	readMaintenanceRuns(t, s, 0)
	scheduleProofTick(t, s, &clock, at.Add(3*time.Second))
	if err := s.engine.RunScheduler(ctx); err != nil {
		t.Fatal(err)
	}
	runs := readMaintenanceRuns(t, s, 2)
	index := scheduleRun(t, s, runs["refresh-index"].ID, at, "work")
	prune := scheduleRun(t, s, runs["prune-cache"].ID, at, "finish")
	if index.State != "queued" || prune.State != "running" {
		t.Fatalf("while refresh-index is at capacity: refresh-index=%s, prune-cache=%s", index.State, prune.State)
	}
	if index.Events[0].Source.ID != prune.Events[0].Source.ID {
		t.Fatal("the two deliveries identify different occurrences")
	}
	assertScheduleReceipts(t, s, at, runs)

	if err := s.engine.CancelRun(ctx, blocker.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.engine.RunScheduler(ctx); err != nil {
		t.Fatal(err)
	}
	if index = scheduleRun(t, s, index.ID, at, "work"); index.State != "running" {
		t.Fatalf("refresh-index after releasing capacity = %s, want running", index.State)
	}
}

func TestScheduleProofSkipsMissedOccurrenceOnRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.sqlite")
	s := durableScheduleServer(t, path)
	publishMaintenance(t, s)
	at := nextMaintenance(t)
	clock := scheduleClock{startedAt: at.Add(-time.Hour)}
	scheduleProofTick(t, s, &clock, at.Add(-time.Second))
	if err := s.database.Close(); err != nil {
		t.Fatal(err)
	}
	t.Logf("closed database before the %s occurrence", at.Format(time.RFC3339))

	s = durableScheduleServer(t, path)
	restarted := at.Add(30 * time.Second)
	clock = scheduleClock{startedAt: restarted}
	t.Logf("reopened database with a new scheduler at %s", restarted.Format(time.RFC3339))
	scheduleProofTick(t, s, &clock, restarted)
	readMaintenanceRuns(t, s, 0)
	assertScheduleReceipts(t, s, at, nil)

	next := at.AddDate(0, 0, 1)
	scheduleProofTick(t, s, &clock, next)
	runs := readMaintenanceRuns(t, s, 2)
	scheduleRun(t, s, runs["refresh-index"].ID, next, "work")
	scheduleRun(t, s, runs["prune-cache"].ID, next, "finish")
	assertScheduleReceipts(t, s, next, runs)
}

func TestScheduleProofRecoversDeliveryWithoutDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.sqlite")
	s := durableScheduleServer(t, path)
	publishMaintenance(t, s)
	at := nextMaintenance(t)
	if err := s.recordScheduledMinute(t.Context(), at.UTC()); err != nil {
		t.Fatal(err)
	}
	// A repeated observation must leave one pending delivery per subscriber.
	if err := s.recordScheduledMinute(t.Context(), at.UTC()); err != nil {
		t.Fatal(err)
	}
	pending, err := s.definitionsStore.DueScheduleDeliveries(t.Context(), at, 10)
	if err != nil || len(pending) != 2 || pending[1].Workflow != "refresh-index" {
		t.Fatalf("expected two pending deliveries in workflow order, got %+v: %v", pending, err)
	}
	admitted, err := s.admitScheduledRun(t.Context(), pending[1])
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("run %s was committed for refresh-index before its delivery receipt", admitted.ID)
	readMaintenanceRuns(t, s, 1)
	if err := s.database.Close(); err != nil {
		t.Fatal(err)
	}

	s = durableScheduleServer(t, path)
	restarted := at.Add(2 * time.Minute)
	clock := scheduleClock{startedAt: restarted}
	t.Logf("reopened database with a new scheduler at %s", restarted.Format(time.RFC3339))
	scheduleProofTick(t, s, &clock, restarted)
	scheduleProofTick(t, s, &clock, restarted.Add(5*time.Second))
	runs := readMaintenanceRuns(t, s, 2)
	if runs["refresh-index"].ID != admitted.ID {
		t.Fatalf("refresh-index run after restart = %s, want %s", runs["refresh-index"].ID, admitted.ID)
	}
	scheduleRun(t, s, admitted.ID, at, "work")
	scheduleRun(t, s, runs["prune-cache"].ID, at, "finish")
	assertScheduleReceipts(t, s, at, runs)

	next := at.AddDate(0, 0, 1)
	scheduleProofTick(t, s, &clock, next)
	readMaintenanceRuns(t, s, 4)
}

func publishMaintenance(t *testing.T, s *server) {
	t.Helper()
	draft := createDraft(t, s)
	index := elementWorkflow(objects.Access{}, api.TriggerSubscription{Endpoint: "maintenance", Trigger: "daily"})
	index.MaxConcurrentRuns = 1
	index.Aggregate = true
	prune := elementWorkflow(objects.Access{}, api.TriggerSubscription{Endpoint: "maintenance", Trigger: "daily", Step: "finish"})
	prune.Steps = append(prune.Steps, api.WorkflowStep{Name: "finish", Jobs: []string{"code"}})
	draft.Definitions.Workflows = map[string]api.WorkflowSpec{"refresh-index": index, "prune-cache": prune}
	draft.Definitions.Triggers = map[string]definitions.EndpointDeclaration{
		"maintenance": {Source: definitions.ScheduleSource, Triggers: map[string]hooks.Trigger{
			"daily": {Cron: "0 7 * * *", Timezone: "Europe/Paris", Element: "maintenance/daily"},
		}},
	}
	draft = saveDraft(t, s, draft)
	path := "/api/v1/definitions/drafts/" + draft.ID + ":publish?etag=" + draft.ETag
	body := definitionRequest(t, s, http.MethodPost, path, nil, http.StatusOK)
	t.Logf("POST %s -> 200 %s", path, body)
}

func durableScheduleServer(t *testing.T, path string) *server {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path, Readers: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return definitionServerWithDatabase(t, database)
}

func nextMaintenance(t *testing.T) time.Time {
	t.Helper()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().In(paris).AddDate(0, 0, 1)
	return time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 7, 0, 0, 0, paris)
}

func scheduleProofTick(t *testing.T, s *server, clock *scheduleClock, at time.Time) {
	t.Helper()
	if err := s.scheduleTick(t.Context(), clock, at); err != nil {
		t.Fatal(err)
	}
	t.Logf("scheduler evaluated at %s", at.Format(time.RFC3339))
}

func readMaintenanceRuns(t *testing.T, s *server, count int) map[string]api.Run {
	t.Helper()
	body := definitionRequest(t, s, http.MethodGet, maintenanceRunsPath, nil, http.StatusOK)
	var page api.RunList
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	t.Logf("GET %s -> 200 %s", maintenanceRunsPath, body)
	if len(page.Runs) != count || page.Next != "" {
		t.Fatalf("got %d maintenance runs, want %d", len(page.Runs), count)
	}
	runs := make(map[string]api.Run, len(page.Runs))
	for _, run := range page.Runs {
		runs[run.Workflow.ID] = run
	}
	return runs
}

func scheduleRun(t *testing.T, s *server, id string, at time.Time, step string) api.Run {
	t.Helper()
	path := "/api/v1/runs/" + id
	body := definitionRequest(t, s, http.MethodGet, path, nil, http.StatusOK)
	t.Logf("GET %s -> 200 %s", path, body)
	var run api.Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatal(err)
	}
	if run.Step != step || run.Element.Type != "maintenance" || run.Element.ID != "daily" || len(run.Events) != 1 {
		t.Fatalf("scheduled run = %+v, want step %s, element maintenance/daily and one event", run, step)
	}
	event := run.Events[0]
	if event.Name != "" || !event.At.Equal(at) || event.Source.Kind != "schedule" || event.Source.ID == "" ||
		event.Source.Endpoint != "maintenance" || event.Source.Trigger != "daily" {
		t.Fatalf("schedule event = %+v, want the maintenance/daily occurrence at %s", event, at)
	}
	var content struct {
		ScheduledAt time.Time `json:"scheduledAt"`
		Timezone    string    `json:"timezone"`
	}
	if err := json.Unmarshal([]byte(event.Content), &content); err != nil || !content.ScheduledAt.Equal(at) || content.Timezone != "Europe/Paris" {
		t.Fatalf("schedule content = %s, want %s in Europe/Paris: %v", event.Content, at, err)
	}
	return run
}

func assertScheduleReceipts(t *testing.T, s *server, at time.Time, runs map[string]api.Run) {
	t.Helper()
	const query = `SELECT o.id, d.workflow, d.run_id FROM ordos_schedule_occurrences o
		JOIN ordos_schedule_deliveries d ON d.occurrence = o.id
		WHERE o.scheduled_at = ? ORDER BY d.workflow`
	var count int
	err := s.database.Read(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(t.Context(), query, at.Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var occurrence int64
			var workflowID, runID string
			if err := rows.Scan(&occurrence, &workflowID, &runID); err != nil {
				return err
			}
			t.Logf("schedule receipt at %s: occurrence=%d workflow=%s run=%s", at.Format(time.RFC3339), occurrence, workflowID, runID)
			if want := runs[workflowID].ID; runID != want || runID == "" {
				t.Errorf("receipt for %s has run %q, want %q", workflowID, runID, want)
			}
			count++
		}
		return rows.Err()
	})
	if err != nil || count != len(runs) {
		t.Fatalf("recorded %d receipts for %s, want %d: %v", count, at, len(runs), err)
	}
	t.Logf("schedule receipt count at %s: %d", at.Format(time.RFC3339), count)
}
