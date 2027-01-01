//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/workflow"
)

var everything = objects.Access{
	Read:  objects.ReadAccess{Knowledge: []string{"*"}},
	Write: objects.WriteAccess{Memory: true, Files: true, Knowledge: []string{"*"}, Scratch: true, Output: true},
}

func lifecycleServer(t *testing.T, configure ...func(*api.Options)) *server {
	t.Helper()
	s := definitionServer(t, configure...)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}},
		workflow.Step[definitions.Job]{Name: "ship", Jobs: []workflow.Job[definitions.Job]{declared("send", true)}})
	return s
}

// contextRun leaves a run of an element whose job wrote to every part of its
// context. The run has not ended.
func contextRun(t *testing.T, s *server, element string, number int) contextJob {
	t.Helper()
	run := startRun(t, s, "build", element, workflow.Event{Name: "created", Content: "a comment"})
	attachExecutions(t, s, run.ID)
	job := startAttempt(t, s, run, "work", 1, "code", everything)
	job.want(http.StatusCreated, "PUT", "/files/"+key64("design.md"), "design of "+element, newFile)
	job.want(http.StatusCreated, "PUT", "/scratch/"+key64("state"), "state of "+element, newFile)
	job.want(http.StatusCreated, "PUT", "/memory/"+key64("lessons/"+element), `{"summary":"What was learned","content":"text"}`, "Content-Type: application/json", newFile)
	job.output(number, "note", `{"n":1}`, "note.md")
	if _, err := s.executions.Log(job.attempt.ID).Add(t.Context(), protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "hello"}}}); err != nil {
		t.Fatal(err)
	}
	return job
}

func (j contextJob) finish() {
	j.Helper()
	j.end(workflow.JobRunSucceeded)
	endRun(j.T, j.server, j.attempt.Spec.RunID)
	log := j.server.executions.Log(j.attempt.ID)
	if err := log.Close(j.Context()); err != nil {
		j.Fatal(err)
	}
	if err := (&launcher{engine: j.server.engine, executions: j.server.executions, files: j.server.launcher.files}).archiveRun(j.Context(), j.attempt.Spec.RunID); err != nil {
		j.Fatal(err)
	}
}

func closeTicket(t *testing.T, s *server, id string) {
	t.Helper()
	if err := s.database.Write(t.Context(), func(tx *sql.Tx) error {
		return s.elementRecords.CloseTx(t.Context(), tx, "ticket", id, elements.OrdosAuthor(), time.Now())
	}); err != nil {
		t.Fatal(err)
	}
}

// after applies a rule as if some time had passed, and returns how many items
// it removed.
func after(t *testing.T, s *server, passed time.Duration, rule lifecycle.Rule) int {
	t.Helper()
	now := time.Now().Add(passed)
	expected, err := s.items.Counts(t.Context(), lifecycle.Rules{rule}, now)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := s.applyRule(t.Context(), rule, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != expected[0] {
		t.Errorf("a rule on %s removed %d items after counting %d", rule.Kind, removed, expected[0])
	}
	if left, err := s.items.Counts(t.Context(), lifecycle.Rules{rule}, now); err != nil || left[0] != 0 {
		t.Errorf("%v items on %s still match, %v", left, rule.Kind, err)
	}
	return removed
}

const daily = lifecycle.Age(24 * time.Hour)

func (j contextJob) files(namespace string) int {
	j.Helper()
	files, err := j.server.listFiles(j.Context(), namespace, "")
	if err != nil {
		j.Fatal(err)
	}
	return len(files)
}

func (j contextJob) layer() string { return objects.Layer(j.attempt.Spec.Element.String()) }

func runOutputs(t *testing.T, s *server, run string) []api.Output {
	t.Helper()
	return decode[struct{ Items []api.Output }](t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run+"/outputs", nil, http.StatusOK)).Items
}

func TestLifecycleForgetsTheContextOfClosedElements(t *testing.T) {
	s := lifecycleServer(t)
	closed, open, busy := contextRun(t, s, "closed", 1), contextRun(t, s, "open", 2), contextRun(t, s, "busy", 3)
	for _, job := range []contextJob{closed, open, busy} {
		job.finish()
	}
	waiting := startRun(t, s, "build", "busy")
	closeTicket(t, s, "closed")
	closeTicket(t, s, "busy")

	rule := lifecycle.Rule{Kind: lifecycle.Context, ElementClosedFor: new(30 * daily)}
	if removed := after(t, s, 29*24*time.Hour, rule); removed != 0 {
		t.Fatalf("%d elements lost their context too early", removed)
	}
	if removed := after(t, s, 31*24*time.Hour, rule); removed != 1 {
		t.Fatalf("%d elements lost their context, want the closed one", removed)
	}
	for i, job := range []contextJob{closed, open, busy} {
		if files, want := job.files(job.layer()), []int{0, 1, 1}[i]; files != want {
			t.Errorf("%s keeps %d files, want %d", job.attempt.Spec.Element, files, want)
		}
	}
	listed := definitionRequest(t, s, http.MethodGet, "/api/v1/contexts/ticket/closed/memories", nil, http.StatusOK)
	if strings.Contains(string(listed), "lessons") {
		t.Errorf("memory left by the closed element: %s", listed)
	}
	// The run stays, with the names of what it produced.
	output := runOutputs(t, s, closed.attempt.Spec.RunID)[0]
	if output.State != api.OutputRemoved || output.Name != "note" || output.Data != nil || len(output.Files) != 0 {
		t.Errorf("output of the closed element: %+v", output)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+closed.attempt.Spec.RunID+"/outputs/"+outputID(1)+"/files/"+key64("note.md"), nil, http.StatusNotFound)
	if output := runOutputs(t, s, open.attempt.Spec.RunID)[0]; output.State != api.OutputAvailable || len(output.Files) != 1 {
		t.Errorf("output of the open element: %+v", output)
	}

	endRun(t, s, waiting.ID)
	if removed := after(t, s, 31*24*time.Hour, rule); removed != 1 {
		t.Errorf("%d elements lost their context once the last run ended", removed)
	}
}

func TestLifecycleDeletesRunsWithAllTheyLeft(t *testing.T) {
	s := lifecycleServer(t)
	job, kept, running := contextRun(t, s, "one", 1), contextRun(t, s, "two", 2), contextRun(t, s, "three", 3)
	id := job.attempt.Spec.RunID
	job.finish()
	kept.end(workflow.JobRunSucceeded)
	endRun(t, s, kept.attempt.Spec.RunID)

	// The logs of the second run are not archived yet.
	rule := lifecycle.Rule{Kind: lifecycle.Runs, RunEndedFor: new(7 * daily)}
	if removed := after(t, s, 6*24*time.Hour, rule); removed != 0 {
		t.Fatalf("%d runs were removed too early", removed)
	}
	if removed := after(t, s, 8*24*time.Hour, rule); removed != 1 {
		t.Fatalf("%d runs were removed, want one", removed)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+id, nil, http.StatusNotFound)
	for _, left := range []string{kept.attempt.Spec.RunID, running.attempt.Spec.RunID} {
		definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+left, nil, http.StatusOK)
	}
	// What the element keeps does not go with the run.
	if job.files(job.layer()) != 1 {
		t.Error("the element lost its files with the run")
	}
	s.objectCleanupOnce(t.Context())
	for _, mention := range mentions(t, s, id) {
		// The audit has its own rule. An element and its entries keep their authors.
		table, _, _ := strings.Cut(mention, ".")
		if !slices.Contains([]string{"ordos_audit", "ordos_elements", "ordos_element_statuses", "ordos_corpus_entries", "ordos_corpus_revisions", "ordos_resource_objects"}, table) {
			t.Errorf("%s still names the deleted run", mention)
		}
	}
}

// mentions lists the database columns containing the given text.
func mentions(t *testing.T, s *server, text string) []string {
	t.Helper()
	var found []string
	err := s.database.Read(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(t.Context(), "SELECT m.name,c.name FROM sqlite_master m,pragma_table_info(m.name) c WHERE m.type='table' AND m.sql NOT LIKE 'CREATE VIRTUAL%'")
		if err != nil {
			return err
		}
		defer rows.Close()
		var columns [][2]string
		for rows.Next() {
			var column [2]string
			if err := rows.Scan(&column[0], &column[1]); err != nil {
				return err
			}
			columns = append(columns, column)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, column := range columns {
			var held bool
			if err := tx.QueryRowContext(t.Context(), fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %q WHERE instr(CAST(%q AS TEXT),?)>0)", column[0], column[1]), text).Scan(&held); err != nil {
				return fmt.Errorf("%v: %w", column, err)
			}
			if held {
				found = append(found, column[0]+"."+column[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestLifecycleDeletesLogsOnly(t *testing.T) {
	s := lifecycleServer(t)
	job, other := contextRun(t, s, "one", 1), contextRun(t, s, "two", 2)
	job.finish()
	page := func(job contextJob) api.Log {
		return decode[api.Log](t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.attempt.Spec.RunID+"/jobs/"+job.attempt.ID+"/logs", nil, http.StatusOK))
	}
	if log := page(job); len(log.Records) != 1 || !log.Archived || log.Removed {
		t.Fatalf("archived log: %+v", log)
	}
	if removed := after(t, s, time.Hour, lifecycle.Rule{Kind: lifecycle.Logs, RunEndedFor: new(lifecycle.Age(0))}); removed != 1 {
		t.Fatalf("%d logs were removed", removed)
	}
	if log := page(job); len(log.Records) != 0 || !log.Archived || !log.Closed || !log.Removed {
		t.Errorf("removed log: %+v", log)
	}
	if log := page(other); len(log.Records) != 1 || log.Removed {
		t.Errorf("log of the running job: %+v", log)
	}
	if output := runOutputs(t, s, job.attempt.Spec.RunID)[0]; output.State != api.OutputAvailable {
		t.Errorf("output of the run: %+v", output)
	}
}

func TestLifecycleDeletesGlobalEntriesOnTheirOwnAge(t *testing.T) {
	s := lifecycleServer(t)
	job := contextRun(t, s, "one", 1)
	for path, body := range map[string]string{
		"memories/" + key64("small"):       `"content":"x"`,
		"memories/" + key64("large"):       `"content":"` + strings.Repeat("x", 3<<10) + `"`,
		"knowledge/" + key64("team/guide"): `"content":"x","source":{"name":"wiki","id":"guide"}`,
	} {
		rawRequest(t, s, http.MethodPut, "/api/v1/"+path, "application/json", []byte(`{"summary":"What it says",`+body+`}`), http.StatusCreated, newFile)
	}
	rawRequest(t, s, http.MethodPut, "/api/v1/knowledge/"+key64("team/guide")+"/files/"+key64("plan.pdf"), "application/octet-stream", []byte(strings.Repeat("x", 4<<10)), http.StatusCreated, newFile)
	rawRequest(t, s, http.MethodPut, "/api/v1/files/"+key64("logo.svg"), "application/octet-stream", []byte("<svg/>"), http.StatusCreated, newFile)

	for _, tc := range []struct {
		name   string
		rule   lifecycle.Rule
		passed time.Duration
		want   int
	}{
		{"recent", lifecycle.Rule{Kind: lifecycle.Memory, EntryUnchangedFor: new(daily)}, time.Hour, 0},
		{"large", lifecycle.Rule{Kind: lifecycle.Memory, SizeOver: new(lifecycle.Size(2 << 10))}, time.Hour, 1},
		{"unchanged", lifecycle.Rule{Kind: lifecycle.Memory, EntryUnchangedFor: new(daily)}, 25 * time.Hour, 1},
		{"unchanged but small", lifecycle.Rule{Kind: lifecycle.Knowledge, EntryUnchangedFor: new(daily), SizeOver: new(lifecycle.Size(8 << 10))}, 25 * time.Hour, 0},
		{"large with its files", lifecycle.Rule{Kind: lifecycle.Knowledge, SizeOver: new(lifecycle.Size(2 << 10))}, time.Hour, 1},
		{"file", lifecycle.Rule{Kind: lifecycle.Files, EntryUnchangedFor: new(daily)}, 25 * time.Hour, 1},
	} {
		if removed := after(t, s, tc.passed, tc.rule); removed != tc.want {
			t.Errorf("%s: %d items removed, want %d", tc.name, removed, tc.want)
		}
	}
	if job.files(objects.Attachments("team/guide")) != 0 {
		t.Error("a knowledge entry left its files")
	}
	// The versions an element made stay with it.
	if job.files(job.layer()) != 1 || !strings.Contains(string(definitionRequest(t, s, http.MethodGet, "/api/v1/contexts/ticket/one/memories", nil, http.StatusOK)), "lessons") {
		t.Error("a rule on global entries deleted element data")
	}
}

func TestScratchIsReadableUntilItsRuleDeletesIt(t *testing.T) {
	s := lifecycleServer(t)
	job, running := contextRun(t, s, "one", 1), contextRun(t, s, "two", 2)
	path := "/api/v1/runs/" + job.attempt.Spec.RunID + "/scratch"
	job.finish()
	if got := string(definitionRequest(t, s, http.MethodGet, path+"/"+key64("state"), nil, http.StatusOK)); got != "state of one" {
		t.Errorf("scratch file = %q", got)
	}
	if removed := after(t, s, 25*time.Hour, lifecycle.Rule{Kind: lifecycle.Scratch, RunEndedFor: new(daily), SizeOver: new(lifecycle.Size(1 << 10))}); removed != 0 {
		t.Errorf("removed scratch files for %d runs below the size threshold", removed)
	}
	if removed := after(t, s, 25*time.Hour, lifecycle.Rule{Kind: lifecycle.Scratch, RunEndedFor: new(daily)}); removed != 1 {
		t.Errorf("removed scratch files for %d runs", removed)
	}
	if keys := listedKeys(t, definitionRequest(t, s, http.MethodGet, path, nil, http.StatusOK)); len(keys) != 0 {
		t.Errorf("scratch after its rule: %v", keys)
	}
	if running.files(objects.Scratch(running.attempt.Spec.RunID)) != 1 {
		t.Error("an active run lost its scratch files")
	}
}

func TestLifecycleForgetsWhatUnretainedWritesSent(t *testing.T) {
	s := lifecycleServer(t)
	granted := contextRun(t, s, "one", 1)
	granted.finish()
	run := startRun(t, s, "build", "two", workflow.Event{Name: "created", Content: "a comment"})
	attachExecutions(t, s, run.ID)
	job := startAttempt(t, s, run, "work", 1, "code", objects.Access{})
	job.want(http.StatusOK, "PUT", "/files/"+key64("design.md"), "a refused design", newFile)
	job.want(http.StatusOK, "PUT", "/memory/"+key64("lessons/two"), `{"summary":"Not allowed","content":"a refused lesson"}`, "Content-Type: application/json", newFile)
	job.output(2, "guess", `{"n":2}`, "guess.md")
	rule := lifecycle.Rule{Kind: lifecycle.Unretained, RunEndedFor: new(30 * daily)}
	if removed := after(t, s, 31*24*time.Hour, rule); removed != 0 {
		t.Fatalf("%d active runs lost their unretained writes", removed)
	}
	job.finish()

	activityOf := func(run string) []activity.Call {
		page, err := s.activity.List(t.Context(), activity.Filter{RunID: run, Changes: new(true), Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return page.Calls
	}
	contents := func(calls []activity.Call, status int) {
		t.Helper()
		read := 0
		for _, call := range calls {
			if call.Version == nil {
				continue
			}
			read++
			path := "/files/"
			if call.Resource == activity.Memory {
				path = "/entries/"
			}
			definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity%s%s/revisions/%d", run.ID, path, call.Version.Item, call.Version.Revision), nil, status)
		}
		if read != 3 {
			t.Errorf("%d calls have content, want the file, memory entry and output file", read)
		}
	}
	sent := activityOf(run.ID)
	contents(sent, http.StatusOK)
	if removed := after(t, s, 29*24*time.Hour, rule); removed != 0 {
		t.Fatalf("%d runs lost their unretained writes too early", removed)
	}
	before := activityOf(granted.attempt.Spec.RunID)
	if removed := after(t, s, 31*24*time.Hour, rule); removed != 1 {
		t.Fatalf("%d runs lost their unretained writes, want one", removed)
	}
	contents(sent, http.StatusNotFound)
	left := activityOf(run.ID)
	if len(left) != len(sent) {
		t.Fatalf("%d calls are left of %d", len(left), len(sent))
	}
	for i, call := range left {
		if !call.ContentRemoved || call.Version != nil || call.Submitted != "" || call.Outcome != activity.Unretained || call.Key != sent[i].Key || !call.At.Equal(sent[i].At) {
			t.Errorf("call after the rule: %+v, was %+v", call, sent[i])
		}
	}
	if after := activityOf(granted.attempt.Spec.RunID); !reflect.DeepEqual(after, before) {
		t.Errorf("the rule changed retained writes: %+v", after)
	}
	if _, err := s.corpus.For("ordos", activity.Caller{}, nil).CollectUnusedRevisions(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if err := s.database.Read(t.Context(), func(tx *sql.Tx) error {
		var texts int
		err := tx.QueryRowContext(t.Context(), "SELECT count(*) FROM ordos_corpus_revisions WHERE text LIKE '%refused%'").Scan(&texts)
		if texts != 0 {
			t.Errorf("%d refused texts are still stored", texts)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestScratchHasATotalSize(t *testing.T) {
	s := lifecycleServer(t)
	setSettings(s, func(settings *configuration.Settings) { settings.Lifecycle.Limits.Scratch.RunGiB = 1 })
	job := contextRun(t, s, "one", 1)
	if err := s.database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "UPDATE ordos_resource_objects SET size=? WHERE namespace=?", 1<<30-10, objects.Scratch(job.attempt.Spec.RunID))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	job.want(http.StatusCreated, "PUT", "/scratch/"+key64("small"), "0123456789", newFile)
	refused := job.want(http.StatusRequestEntityTooLarge, "PUT", "/scratch/"+key64("more"), "x", newFile)
	if !strings.Contains(string(refused), "at most 1024 MiB in total") {
		t.Errorf("refusal: %s", refused)
	}
	job.want(http.StatusOK, "PUT", "/scratch/"+key64("state"), "short", anyVersion)
	job.want(http.StatusCreated, "PUT", "/scratch/"+key64("more"), "x", newFile)
}

func TestReplayKeepsWhatItReads(t *testing.T) {
	s, draft := trialServer(t)
	past := startRun(t, s, "team/build", "one", workflow.Event{Name: "created", Content: "a comment"})
	attachExecutions(t, s, past.ID)
	if err := s.workflows.AppendHistory(t.Context(), past.ID, workflow.HistoryEntry{At: time.Now(), Kind: workflow.HistoryStepEntered, Step: "plan", StepEntry: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.workflows.AppendHistory(t.Context(), past.ID, workflow.HistoryEntry{At: time.Now(), Kind: workflow.HistoryStepEntered, Step: "ship", StepEntry: 2}); err != nil {
		t.Fatal(err)
	}
	job := trialJob(t, s, api.Run{ID: past.ID}, "plan", 1, "write")
	job.output(1, "plan", "", "plan.md")
	job.finish()
	closeTicket(t, s, "one")
	replay := func(r *api.NewTrial) {
		r.Element, r.Step, r.Replay = api.Element{}, "ship", &api.TrialReplay{Run: past.ID}
	}
	trial := try(t, s, draft, replay)

	context := lifecycle.Rule{Kind: lifecycle.Context, ElementClosedFor: new(daily)}
	runs := lifecycle.Rule{Kind: lifecycle.Runs, RunEndedFor: new(daily)}
	trials := lifecycle.Rule{Kind: lifecycle.Trials, RunEndedFor: new(daily)}
	for _, rule := range []lifecycle.Rule{context, runs, trials} {
		if removed := after(t, s, 48*time.Hour, rule); removed != 0 {
			t.Errorf("a running trial lost %d items to a rule on %s", removed, rule.Kind)
		}
	}
	reading := trialJob(t, s, trial, "ship", 1, "send")
	reading.want(http.StatusOK, http.MethodGet, "/input/"+outputID(1)+"/files/"+key64("plan.md"), "")
	reading.want(http.StatusCreated, "PUT", "/files/"+key64("draft.md"), "draft", newFile)
	reading.finish()

	if removed := after(t, s, 48*time.Hour, context); removed != 1 {
		t.Errorf("%d elements lost their context after the trial", removed)
	}
	inputs := decode[struct{ Items []api.Input }](t, call(t, s, "operator", http.MethodGet, "/api/v1/runs/"+trial.ID+"/input", nil, http.StatusOK)).Items
	if len(inputs) != 2 || inputs[0].Removed || !inputs[1].Removed || inputs[1].Name != "plan" || len(inputs[1].Files) != 0 {
		t.Errorf("inputs of the trial: %+v", inputs)
	}
	request := api.NewTrial{Draft: draft.ID, Workflow: "team/build", Step: "ship", Replay: &api.TrialReplay{Run: past.ID}}
	if refused := call(t, s, "operator", http.MethodPost, trialsPath, request, http.StatusBadRequest); !strings.Contains(string(refused), "replay.run") || !strings.Contains(string(refused), "lifecycle deleted") {
		t.Errorf("replay without its inputs: %s", refused)
	}
	// A step never consumes its own outputs.
	first := try(t, s, draft, func(r *api.NewTrial) {
		r.Element, r.Step, r.Replay = api.Element{}, "plan", &api.TrialReplay{Run: past.ID}
	})
	endRun(t, s, first.ID)
	// A trial of the whole workflow reads only what started the past run.
	whole := try(t, s, draft, func(r *api.NewTrial) { r.Element, r.Replay = api.Element{}, &api.TrialReplay{Run: past.ID} })
	endRun(t, s, whole.ID)

	if removed := after(t, s, 48*time.Hour, trials); removed != 3 {
		t.Errorf("%d trials were removed, want three", removed)
	}
	// The cleanup drops the past versions of files that no run cites any more.
	s.objectCleanupOnce(t.Context())
	for _, mention := range mentions(t, s, trial.ID) {
		if !strings.HasPrefix(mention, "ordos_audit.") {
			t.Errorf("%s still names the deleted trial", mention)
		}
	}
	if removed := after(t, s, 48*time.Hour, runs); removed != 1 {
		t.Errorf("%d runs were removed after the trials", removed)
	}
}

func TestLifecycleAppliesTheSettings(t *testing.T) {
	s := lifecycleServer(t)
	job := contextRun(t, s, "one", 1)
	job.finish()
	// By default, scratch files go when the run ends and runs stay.
	s.applyLifecycle(t.Context())
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.attempt.Spec.RunID, nil, http.StatusOK)
	if job.files(objects.Scratch(job.attempt.Spec.RunID)) != 0 {
		t.Error("scratch files remain after the run")
	}
	rules := lifecycle.Rules{{Kind: lifecycle.Runs, RunEndedFor: new(lifecycle.Age(0))}, {Kind: lifecycle.Trials, RunEndedFor: new(daily)}}
	preview := decode[struct{ Counts []int }](t, definitionRequest(t, s, http.MethodPost, "/api/v1/settings:previewLifecycle", map[string]any{"rules": rules}, http.StatusOK))
	if !slices.Equal(preview.Counts, []int{1, 0}) {
		t.Errorf("preview = %v", preview.Counts)
	}
	definitionRequest(t, s, http.MethodPost, "/api/v1/settings:previewLifecycle", map[string]any{"rules": lifecycle.Rules{{Kind: lifecycle.Runs}}}, http.StatusBadRequest)
	setSettings(s, func(settings *configuration.Settings) { settings.Lifecycle.Rules = rules })
	s.applyLifecycle(t.Context())
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.attempt.Spec.RunID, nil, http.StatusNotFound)
}

func TestLifecycleDeletesOldAuditRecords(t *testing.T) {
	s := lifecycleServer(t)
	for range lifecyclePage + 1 {
		definitionRequest(t, s, http.MethodPut, "/api/v1/parameters/channel?allowMissing=true", map[string]any{"value": "x"}, http.StatusNoContent)
	}
	rule := lifecycle.Rule{Kind: lifecycle.Audit, EntryUnchangedFor: new(daily)}
	if removed := after(t, s, time.Hour, rule); removed != 0 {
		t.Errorf("%d recent records were removed", removed)
	}
	if removed := after(t, s, 25*time.Hour, rule); removed != lifecyclePage+1 {
		t.Errorf("%d old records were removed", removed)
	}
}

// An item that changed since it was selected is kept.
func TestLifecycleChecksAgainBeforeDeleting(t *testing.T) {
	s := lifecycleServer(t)
	job := contextRun(t, s, "one", 1)
	job.finish()
	rule, now := lifecycle.Rule{Kind: lifecycle.Context, ElementClosedFor: new(daily)}, time.Now().Add(48*time.Hour)
	check := func(ctx context.Context, tx *sql.Tx) error { return s.items.CheckTx(ctx, tx, rule, now, "ticket/one") }
	if err := s.removeItem(t.Context(), rule.Kind, "ticket/one", check); err != lifecycle.ErrKept {
		t.Fatalf("removing the context of an open element: %v", err)
	}
	if job.files(job.layer()) != 1 {
		t.Error("the open element lost its files")
	}
}

func TestLifecycleArchiveDeletionFollowsCommit(t *testing.T) {
	s := lifecycleServer(t)
	job := contextRun(t, s, "one", 1)
	job.finish()
	ctx := t.Context()
	id := job.attempt.Spec.RunID
	exec := func(query string) {
		t.Helper()
		if err := s.database.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, query); return err }); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TRIGGER refuse_delete BEFORE DELETE ON " + workflowTablePrefix + "workflow_runs BEGIN SELECT RAISE(ABORT,'keep run'); END")
	rule := lifecycle.Rule{Kind: lifecycle.Runs, RunEndedFor: new(lifecycle.Age(0))}
	if _, err := s.applyRule(ctx, rule, time.Now()); err == nil || !strings.Contains(err.Error(), "keep run") {
		t.Fatalf("expected rollback, got %v", err)
	}
	s.applyLifecycle(ctx)
	log := decode[api.Log](t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+id+"/jobs/"+job.attempt.ID+"/logs", nil, http.StatusOK))
	if log.Removed || len(log.Records) != 1 {
		t.Fatalf("rollback lost log: %+v", log)
	}
	exec("DROP TRIGGER refuse_delete")
	after(t, s, time.Hour, rule)
	outage := errors.New("storage unavailable")
	if err := s.items.CollectLogs(ctx, 1, func(context.Context, string) error { return outage }); !errors.Is(err, outage) {
		t.Fatalf("storage error: %v", err)
	}
	s.applyLifecycle(ctx)
	reader, _, err := s.launcher.files.Read(ctx, "log/"+job.attempt.ID)
	if reader != nil {
		reader.Close()
	}
	if !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("archive after retry: %v", err)
	}
	if err := s.items.CollectLogs(ctx, 1, func(context.Context, string) error { return outage }); err != nil {
		t.Fatalf("completed deletion was retried: %v", err)
	}
}

func TestLifecycleKeepsSharedInputUntilLastRunIsGone(t *testing.T) {
	s := lifecycleServer(t)
	ctx := t.Context()
	address := objects.Address{Namespace: payloadNamespace([]byte("event")), Key: payloadKey}
	if _, err := s.objects.Put(ctx, address, objects.Object{}, strings.NewReader("event"), 5, objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	event := workflow.Event{Name: "received", Key: address.Namespace}
	first := startRun(t, s, "build", "one", event)
	attachExecutions(t, s, first.ID)
	last := startRun(t, s, "build", "two", event)
	setSettings(s, func(settings *configuration.Settings) {
		settings.Lifecycle.Rules = lifecycle.Rules{{Kind: lifecycle.Runs, RunEndedFor: new(lifecycle.Age(0))}}
	})
	endRun(t, s, first.ID)
	s.applyLifecycle(ctx)
	if _, err := s.objects.Head(ctx, address); err != nil {
		t.Fatalf("lost shared input: %v", err)
	}
	endRun(t, s, last.ID)
	s.applyLifecycle(ctx)
	if _, err := s.objects.Head(ctx, address); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("orphaned input: %v", err)
	}
}

func TestLifecyclePermissions(t *testing.T) {
	s, draft := trialServer(t)
	published := startRun(t, s, "team/build", "one").ID
	trial := try(t, s, draft, nil).ID
	for _, tc := range []struct {
		token, run string
		status     int
	}{
		{"runs.get", published, http.StatusOK}, {"trials.get", published, http.StatusForbidden},
		{"runs.get", trial, http.StatusForbidden}, {"trials.get", trial, http.StatusOK},
	} {
		path := "/api/v1/runs/" + tc.run + "/scratch"
		call(t, s, tc.token, http.MethodGet, path, nil, tc.status)
		if tc.status == http.StatusForbidden {
			call(t, s, tc.token, http.MethodGet, path+"/"+key64("state"), nil, tc.status)
		}
	}
	body := map[string]any{"rules": lifecycle.Defaults().Rules}
	call(t, s, "settings.get", http.MethodPost, "/api/v1/settings:previewLifecycle", body, http.StatusOK)
	call(t, s, "runs.get", http.MethodPost, "/api/v1/settings:previewLifecycle", body, http.StatusForbidden)
	call(t, s, "settings.get", http.MethodPatch, "/api/v1/settings", map[string]any{"lifecycle": body}, http.StatusForbidden)
}
