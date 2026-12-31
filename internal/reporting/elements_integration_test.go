//go:build integration

package reporting_test

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
)

var development = workflow.Spec[string]{ConcurrencyGroup: "delivery", Steps: []workflow.Step[string]{
	{Name: "prepare", Jobs: []workflow.Job[string]{{Name: "agent", Spec: "agent"}}},
	{Name: "develop", Jobs: []workflow.Job[string]{{Name: "agent", Spec: "agent"}}},
	{Name: "publish", Jobs: []workflow.Job[string]{{Name: "agent", Spec: "agent"}}},
}}

// elementRun creates a run of development for issue/element, with one
// attempt per visited step lasting a minute, the last one still running
// unless the run has ended.
func (f *fixture) elementRun(t *testing.T, id, element string, state workflow.RunState, created time.Time, visited []string, events []workflow.Event) {
	t.Helper()
	if _, err := f.runs.GetWorkflow(t.Context(), "development"); err != nil {
		if err := f.runs.CreateWorkflow(t.Context(), "development", development); err != nil {
			t.Fatal(err)
		}
	}
	e := workflow.Element{Type: "issue", ID: element}
	status := workflow.RunStatus{State: state, Step: "prepare", CreationTime: created}
	if state != workflow.RunQueued {
		status.StartTime, status.Step, status.StepEntry, status.StepSince = created, visited[len(visited)-1], len(visited), created
	}
	final := state
	if state.IsTerminal() {
		// Attempts belong to an unfinished run; the run ends after them.
		status.State = workflow.RunRunning
	}
	if err := f.runs.CreateRun(t.Context(), workflow.Run{ID: id, Spec: workflow.RunSpec{WorkflowID: "development", Element: e, Events: events}, Status: status}, development); err != nil {
		t.Fatal(err)
	}
	for at, step := range visited {
		start := created.Add(time.Duration(at) * time.Minute)
		if err := f.runs.AppendHistory(t.Context(), id, workflow.HistoryEntry{At: start, Kind: workflow.HistoryStepEntered, Step: step, StepEntry: at + 1}); err != nil {
			t.Fatal(err)
		}
		attempt := workflow.JobRun[string]{ID: id + "-" + step, Spec: workflow.JobRunSpec[string]{RunID: id, WorkflowID: "development", Element: e, StepName: step, JobName: "agent", StepEntry: at + 1, Attempt: 1},
			Status: workflow.JobRunStatus{State: workflow.JobRunSucceeded, StateSince: start, StartedAt: start, StartNotBefore: start, EndedAt: start.Add(time.Minute)}}
		if at == len(visited)-1 && !state.IsTerminal() {
			attempt.Status.State, attempt.Status.EndedAt = workflow.JobRunRunning, time.Time{}
		}
		if err := f.runs.CreateJobRuns(t.Context(), []workflow.JobRun[string]{attempt}); err != nil {
			t.Fatal(err)
		}
	}
	if final.IsTerminal() {
		ended := created.Add(time.Duration(len(visited)) * time.Minute).UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), "UPDATE flow_workflow_runs SET state = ?, ended_at = ? WHERE id = ?", string(final), ended, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func usageReport(id byte, usage protocol.Usage) protocol.UsageReport {
	return protocol.UsageReport{ID: strings.Repeat(string(id), 32), Usage: usage}
}

// The list shows one row per element record, latest activity first, with its
// active runs, their progress and origin, its entries awaiting a person and
// its costs; it filters by status and searches identity and title.
func TestElements_RowsDescribeRecordsRunsAndEntries(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	f.elementRun(t, "old", "22", workflow.RunSucceeded, at.Add(-24*time.Hour), []string{"prepare"}, nil)
	hook := workflow.Event{Name: "code", Source: workflow.EventSource{Kind: "hook", ID: "call", Endpoint: "intent", Trigger: "code"}}
	f.elementRun(t, "dev", "21", workflow.RunRunning, at, []string{"prepare", "develop"}, []workflow.Event{hook})
	handover := workflow.Event{Name: "ready", Source: workflow.EventSource{Kind: "transition", WorkflowID: "development", RunID: "old", Step: "prepare", StepEntry: 1}}
	f.elementRun(t, "next", "21", workflow.RunQueued, at.Add(time.Minute), nil, []workflow.Event{handover})
	price := execution.ModelPrice{Model: "model", Currency: "USD", Prices: map[string]string{"input": "2"}}
	if err := f.usage.PutModelPrice(t.Context(), price, true); err != nil {
		t.Fatal(err)
	}
	if err := f.usage.RecordUsage(t.Context(), "dev-prepare", usageReport('a', protocol.Usage{Tokens: &protocol.TokenUsage{Model: "model", Counts: map[string]int64{"input": 500000}}}), true, 16<<20); err != nil {
		t.Fatal(err)
	}
	person := elements.PersonAuthor("lea")
	if _, err := f.records.SetStatus(t.Context(), "issue", "22", elements.Closed, person, "merged", at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	title := "Export the zones"
	if _, err := f.records.Describe(t.Context(), "issue", "22", &title, nil); err != nil {
		t.Fatal(err)
	}
	open, person2, ordos := "open", "person", "ordos"
	for _, write := range []struct {
		element, key, who string
	}{{"21", "acceptance", person2}, {"21", "pipeline", ordos}, {"22", "question", person2}} {
		if _, err := f.records.PutEntry(t.Context(), "issue", write.element, write.key, elements.EntryWrite{Title: &write.key, State: &open, Who: &write.who}, person, at.Add(-2*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	page, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 50}, Status: "open"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("open elements = %+v, %v", page, err)
	}
	row := page.Items[0]
	if row.ID != "21" || row.Runs != 2 || row.AwaitingPerson != 1 || row.Costs["USD"] != "1" || !row.LastActivityAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("row = %+v", row)
	}
	if len(row.Active) != 2 || row.Active[0].ID != "dev" || row.Active[1].ID != "next" {
		t.Fatalf("active = %+v, want the started run before the queued one", row.Active)
	}
	started, queued := row.Active[0], row.Active[1]
	steps := []reporting.RunProgressStep{{Name: "prepare", State: "done"}, {Name: "develop", State: "current"}, {Name: "publish", State: "pending"}}
	if started.Group != "delivery" || started.Step != "develop" || !started.Since.Equal(at) || len(started.Steps) != 3 {
		t.Fatalf("started = %+v", started)
	}
	for i := range steps {
		if started.Steps[i] != steps[i] {
			t.Fatalf("steps = %+v, want %+v", started.Steps, steps)
		}
	}
	if *started.Origin != (reporting.RunOrigin{Kind: "hook", Endpoint: "intent", Trigger: "code"}) {
		t.Fatalf("hook origin = %+v", started.Origin)
	}
	if queued.Step != "" || queued.Steps != nil || queued.Origin.Kind != "transition" || queued.Origin.Run != "old" || queued.Origin.Action != "ready" || queued.Origin.Element == nil || queued.Origin.Element.ID != "22" {
		t.Fatalf("queued = %+v, origin %+v", queued, queued.Origin)
	}

	closed, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 50}, Status: "closed"})
	if err != nil || len(closed.Items) != 1 || closed.Items[0].ID != "22" || closed.Items[0].AwaitingPerson != 0 || closed.Items[0].Title != title {
		t.Fatalf("closed elements = %+v, %v; a closed element awaits no one", closed, err)
	}
	all, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1}})
	if err != nil || len(all.Items) != 1 || all.Items[0].ID != "21" || all.Next == "" {
		t.Fatalf("first element = %+v, %v", all, err)
	}
	rest, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1, After: all.Next}})
	if err != nil || len(rest.Items) != 1 || rest.Items[0].ID != "22" || rest.Next != "" {
		t.Fatalf("next element = %+v, %v", rest, err)
	}
	for search, want := range map[string]string{"ZONES": "22", "issue/21": "21"} {
		found, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 50}, Search: search})
		if err != nil || len(found.Items) != 1 || found.Items[0].ID != want {
			t.Errorf("search %q = %+v, %v; want %s", search, found, err, want)
		}
	}

	runs, err := f.reports.ElementRuns(t.Context(), "issue", "21", "", 1)
	if err != nil || len(runs.Runs) != 1 || runs.Runs[0].ID != "next" || runs.Runs[0].Group != "delivery" || runs.Next == "" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	more, err := f.reports.ElementRuns(t.Context(), "issue", "21", runs.Next, 10)
	if err != nil || len(more.Runs) != 1 || more.Runs[0].ID != "dev" || more.Runs[0].Costs["USD"] != "1" || more.Runs[0].Step != "develop" {
		t.Fatalf("next runs = %+v, %v", more, err)
	}
}

// Count reports add up and value reports keep the latest; durations cover
// completed step visits and attempts.
func TestElementStatistics_CountersAndDurations(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	f.elementRun(t, "first", "30", workflow.RunSucceeded, at, []string{"prepare", "develop"}, nil)
	f.elementRun(t, "second", "30", workflow.RunRunning, at.Add(time.Hour), []string{"prepare", "develop"}, nil)
	for i, usage := range []protocol.Usage{
		{Counts: map[string]float64{"review-findings": 2}},
		{Values: map[string]float64{"coverage": 70}},
		{Counts: map[string]float64{"review-findings": 3, "coverage": 1}},
		{Values: map[string]float64{"coverage": 78.4}},
	} {
		attempt := []string{"first-prepare", "first-develop", "second-prepare", "second-develop"}[i]
		if err := f.usage.RecordUsage(t.Context(), attempt, usageReport(byte('a'+i), usage), true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	figures, err := f.reports.ElementFigures(t.Context(), "issue", "30")
	if err != nil {
		t.Fatal(err)
	}
	if figures.Counts["review-findings"] != "5" || figures.Values["coverage"] != "78.4" || figures.ComputeSeconds != 180 {
		t.Fatalf("figures = %+v", figures)
	}
	stats, err := f.reports.ElementStatistics(t.Context(), "issue", "30")
	if err != nil {
		t.Fatal(err)
	}
	want := []reporting.CounterValue{{Key: "coverage", Mode: "sum", Value: "1"}, {Key: "coverage", Mode: "last", Value: "78.4"}, {Key: "review-findings", Mode: "sum", Value: "5"}}
	if len(stats.Counters) != len(want) {
		t.Fatalf("counters = %+v, want %+v", stats.Counters, want)
	}
	for i := range want {
		if stats.Counters[i] != want[i] {
			t.Fatalf("counters = %+v, want %+v", stats.Counters, want)
		}
	}
	if stats.States["succeeded"] != 1 || stats.States["running"] != 1 || len(stats.ByWorkflow) != 1 || stats.ByWorkflow[0].Runs != 2 || stats.ByWorkflow[0].ComputeSeconds != 180 {
		t.Fatalf("stats = %+v", stats)
	}
	if len(stats.Steps) != 2 || stats.Steps[0].Step != "prepare" || stats.Steps[0].Executions != 2 || stats.Steps[0].MedianSeconds != 60 || stats.Steps[1].Executions != 1 {
		t.Fatalf("steps = %+v, want both prepare visits and the completed develop visit", stats.Steps)
	}
}

func TestElements_PaginationWithSpecialCharacters(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	for index, id := range []string{"a&b", "a-b"} {
		f.elementRun(t, []string{"first", "second"}[index], id, workflow.RunQueued, at, nil, nil)
	}
	page, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1}})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "a&b" || page.Next == "" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	next, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1, After: page.Next}})
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != "a-b" || next.Next != "" {
		t.Fatalf("next page = %+v, %v; want a-b exactly once", next, err)
	}
}

func TestElements_DeletionRemainsTheLatestActivity(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	f.elementRun(t, "run", "21", workflow.RunQueued, at, nil, nil)
	title := "Acceptance"
	author := elements.PersonAuthor("lea")
	if _, err := f.records.PutEntry(t.Context(), "issue", "21", "acceptance", elements.EntryWrite{Title: &title}, author, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	deletedAt := at.Add(2 * time.Hour)
	if err := f.records.DeleteEntry(t.Context(), "issue", "21", "acceptance", author, deletedAt); err != nil {
		t.Fatal(err)
	}
	item, found, err := f.reports.Element(t.Context(), "issue", "21")
	if err != nil || !found || !item.LastActivityAt.Equal(deletedAt) {
		t.Fatalf("element after deletion = %+v, found %v, error %v", item, found, err)
	}
}

func TestPausedBeforeStartHasNoCurrentStep(t *testing.T) {
	f := setup(t)
	at := time.Now().UTC()
	f.elementRun(t, "waiting", "42", workflow.RunQueued, at, nil, nil)
	if err := f.runs.ChangeRunState(t.Context(), "waiting", workflow.RunQueued, workflow.RunPaused, at); err != nil {
		t.Fatal(err)
	}
	f.elementRun(t, "working", "42", workflow.RunRunning, at.Add(time.Minute), []string{"prepare"}, nil)
	row, found, err := f.reports.Element(t.Context(), "issue", "42")
	if err != nil || !found || len(row.Active) != 2 || row.Active[1].ID != "waiting" || row.Active[1].Step != "" || len(row.Active[1].Steps) > 0 {
		t.Errorf("active: %+v, %v", row.Active, err)
	}
	page, err := f.reports.ElementRuns(t.Context(), "issue", "42", "", 10)
	if err != nil || len(page.Runs) != 2 || page.Runs[1].Step != "" {
		t.Errorf("runs: %+v, %v", page, err)
	}
}
