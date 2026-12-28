//go:build integration

package reporting_test

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

type fixture struct {
	db      *db.Database
	usage   *executionstore.Store
	runs    *workflowstore.Store[string]
	reports *reporting.Store
	records *elementstore.Store
}

func setup(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){func() (string, fs.FS, error) { return executionstore.Schema("exec_") }, func() (string, fs.FS, error) { return workflowstore.Schema("flow_") }, func() (string, fs.FS, error) { return elementstore.Schema("flow_") }} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	usage, err := executionstore.New(database, "exec_")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := workflowstore.New[string](database, "flow_", workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	reports, err := reporting.New(database, "flow_", "exec_")
	if err != nil {
		t.Fatal(err)
	}
	records, err := elementstore.New(database, "flow_")
	if err != nil {
		t.Fatal(err)
	}
	// Runs open their element's record, as the server's run initializer does.
	runs.SetRunInitializer(func(ctx context.Context, tx *sql.Tx, runID string) error {
		var start elementstore.RunStart
		var created string
		if err := tx.QueryRowContext(ctx, "SELECT element_type, element_id, workflow, created_at FROM flow_workflow_runs WHERE id = ?", runID).Scan(&start.Type, &start.ID, &start.Workflow, &created); err != nil {
			return err
		}
		at, err := time.Parse("2006-01-02T15:04:05.000000000Z07:00", created)
		start.Run, start.At, start.Reopens = runID, at, true
		if err != nil {
			return err
		}
		return records.OpenForRunTx(ctx, tx, start)
	})
	return &fixture{db: database, usage: usage, runs: runs, reports: reports, records: records}
}
func (f *fixture) attempt(t *testing.T, id, workflowID, element string, at time.Time) {
	t.Helper()
	spec := workflow.Spec[string]{Steps: []workflow.Step[string]{{Name: "test", Jobs: []workflow.Job[string]{{Name: "agent", Spec: "test"}}}}}
	if _, err := f.runs.GetWorkflow(t.Context(), workflowID); err != nil {
		if err := f.runs.CreateWorkflow(t.Context(), workflowID, spec); err != nil {
			t.Fatal(err)
		}
	}
	e := workflow.Element{Type: "issue", ID: element}
	run := workflow.Run{ID: id, Spec: workflow.RunSpec{WorkflowID: workflowID, Element: e}, Status: workflow.RunStatus{State: workflow.RunRunning, Step: "test", StepEntry: 1, CreationTime: at, StartTime: at, StepSince: at}}
	if err := f.runs.CreateRun(t.Context(), run, spec); err != nil {
		t.Fatal(err)
	}
	job := workflow.JobRun[string]{ID: id + "-job", Spec: workflow.JobRunSpec[string]{RunID: id, WorkflowID: workflowID, Element: e, StepName: "test", JobName: "agent", StepEntry: 1, Attempt: 1}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: at, StartedAt: at, StartNotBefore: at}}
	if err := f.runs.CreateJobRuns(t.Context(), []workflow.JobRun[string]{job}); err != nil {
		t.Fatal(err)
	}
}
func tokens(id byte, model string, input, cached, output int64) protocol.UsageReport {
	return protocol.UsageReport{ID: strings.Repeat(string(id), 32), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: model, Counts: map[string]int64{"input": input, "cached-input": cached, "output": output}}}}
}
func TestUsage_PricesSurviveEditsDeletionAndRetry(t *testing.T) {
	f := setup(t)
	now := time.Now().UTC()
	f.attempt(t, "first", "build", "1", now)
	price := execution.ModelPrice{Model: "provider/model", Currency: "USD", Prices: map[string]string{"input": "2", "cached-input": "0.5", "output": "4"}}
	if err := f.usage.PutModelPrice(t.Context(), price, true); err != nil {
		t.Fatal(err)
	}
	first := tokens('a', price.Model, 1000000, 200000, 100000)
	if err := f.usage.RecordUsage(t.Context(), "first-job", first, true, 16<<20); err != nil {
		t.Fatal(err)
	}
	price.Prices["input"] = "3"
	if err := f.usage.PutModelPrice(t.Context(), price, false); err != nil {
		t.Fatal(err)
	}
	if err := f.usage.RecordUsage(t.Context(), "first-job", first, false, 16<<20); err != nil {
		t.Fatal(err)
	}
	second := tokens('b', price.Model, 1000000, 200000, 100000)
	if err := f.usage.RecordUsage(t.Context(), "first-job", second, true, 16<<20); err != nil {
		t.Fatal(err)
	}
	if err := f.usage.DeleteModelPrice(t.Context(), price.Model); err != nil {
		t.Fatal(err)
	}
	if err := f.usage.RecordUsage(t.Context(), "first-job", tokens('c', price.Model, 10, 0, 0), true, 16<<20); err != nil {
		t.Fatal(err)
	}
	summary, err := f.reports.Summary(t.Context(), "first", "")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Costs["USD"] != "5" || summary.Tokens != "2200010" || summary.UnpricedTokens != "10" {
		t.Fatalf("summary=%+v", summary)
	}
	grouped, err := f.reports.Usage(t.Context(), reporting.Query{GroupBy: "workflow", Limit: 50})
	if err != nil || len(grouped.Items) != 1 || grouped.Items[0].RunCount != 1 {
		t.Fatalf("several reports must count one run: %+v %v", grouped, err)
	}

	records, next, err := f.reports.UsageRecords(t.Context(), "first-job", 0, 200)
	if err != nil || len(records) != 3 || next != 3 {
		t.Fatalf("records=%+v next=%d err=%v", records, next, err)
	}
	if records[0].Pricing.Prices["input"] != "2" || records[1].Pricing.Prices["input"] != "3" || records[2].Pricing != nil || records[0].RecordedAt == nil {
		t.Fatalf("tariff history changed: %+v", records)
	}
	page, err := f.reports.Usage(t.Context(), reporting.Query{From: *records[0].RecordedAt, To: *records[1].RecordedAt, Limit: 50})
	if err != nil || len(page.Items) != 1 || page.Items[0].Usage.Costs["USD"] != "2.1" {
		t.Fatalf("half-open interval=%+v %v", page, err)
	}
}
func TestReporting_FiltersGroupsAndElementPagination(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	for i := range 3 {
		f.attempt(t, fmt.Sprint(i), []string{"build", "deploy", "build"}[i], fmt.Sprint(i), at.Add(time.Duration(i)*time.Hour))
		if err := f.usage.RecordUsage(t.Context(), fmt.Sprint(i)+"-job", tokens(byte('a'+i), "model", 10, 2, 3), true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.reports.Usage(t.Context(), reporting.Query{GroupBy: "workflow", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Key != "build" || page.Items[0].Usage.Tokens != "26" || page.Items[0].RunCount != 2 || page.Next == "" {
		t.Fatalf("first groups=%+v %v", page, err)
	}
	next, err := f.reports.Usage(t.Context(), reporting.Query{GroupBy: "workflow", Limit: 1, After: page.Next})
	if err != nil || len(next.Items) != 1 || next.Items[0].Key != "deploy" || next.Items[0].RunCount != 1 || next.Next != "" {
		t.Fatalf("next groups=%+v %v", next, err)
	}
	// Elements come latest activity first; a run filter selects those with a matching run.
	elements, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1, Workflow: "build"}, States: []string{"running"}})
	if err != nil || len(elements.Items) != 1 || elements.Items[0].ID != "2" || elements.Next == "" {
		t.Fatalf("elements=%+v %v", elements, err)
	}
	last, err := f.reports.Elements(t.Context(), reporting.ElementQuery{Query: reporting.Query{Limit: 1, Workflow: "build", After: elements.Next}, States: []string{"running"}})
	if err != nil || len(last.Items) != 1 || last.Items[0].ID != "0" || last.Next != "" {
		t.Fatalf("last elements=%+v %v", last, err)
	}
	stats, err := f.reports.Statistics(t.Context(), reporting.Query{From: at, To: at.Add(time.Hour), GroupBy: "workflow", Limit: 50}, false)
	if err != nil || len(stats.Items) != 1 || stats.Items[0].Count != 1 || stats.Items[0].Key != "build" {
		t.Fatalf("run statistics=%+v %v", stats, err)
	}
	jobs, err := f.reports.Statistics(t.Context(), reporting.Query{GroupBy: "step", Limit: 50}, true)
	if err != nil || len(jobs.Items) != 1 || jobs.Items[0].Count != 3 {
		t.Fatalf("job statistics=%+v %v", jobs, err)
	}
}
func TestUsage_OldReportsStayUnpricedWithoutInventedDates(t *testing.T) {
	f := setup(t)
	f.attempt(t, "old", "build", "1", time.Now())
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO exec_job_usage(job_run,report_id,report) VALUES('old-job',?,?)`, strings.Repeat("a", 32), `{"id":"`+strings.Repeat("a", 32)+`","model":"old-model","counts":{"input":9007199254740993}}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s, err := f.reports.Summary(t.Context(), "old", "")
	if err != nil || s.Tokens != "9007199254740993" || s.UnpricedTokens != s.Tokens {
		t.Fatalf("old summary=%+v %v", s, err)
	}
	page, err := f.reports.Usage(t.Context(), reporting.Query{From: time.Now().Add(-time.Hour), Limit: 50})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("undated report put in time window: %+v %v", page, err)
	}
}

func TestStatistics_CompletedDurationsAndRetryCounts(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i, seconds := range []int{2, 4, 12} {
		id := fmt.Sprint(i)
		f.attempt(t, id, "build", id, at)
		// Import completed historical records with known active time and wall time.
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(t.Context(), `UPDATE flow_workflow_runs SET state='succeeded' WHERE id=?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(t.Context(), `UPDATE flow_run_timing SET value=? WHERE run=?`, fmt.Sprintf(`{"RunElapsed":%d}`, int64(seconds)*int64(time.Second)), id); err != nil {
				return err
			}
			_, err := tx.ExecContext(t.Context(), `UPDATE flow_job_runs SET state='succeeded',ended_at=?,attempt=? WHERE id=?`, at.Add(time.Duration(seconds)*time.Second).Format("2006-01-02T15:04:05.000000000Z07:00"), i+1, id+"-job")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, attempts := range []bool{false, true} {
		page, err := f.reports.Statistics(t.Context(), reporting.Query{Workflow: "build", Limit: 50}, attempts)
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("stats: %+v %v", page, err)
		}
		stat := page.Items[0]
		if stat.Count != 3 || stat.MedianDurationSeconds == nil || stat.AverageDurationSeconds == nil {
			t.Fatalf("missing statistics: %+v", stat)
		}
		if math.Abs(*stat.MedianDurationSeconds-4) > 0.001 || math.Abs(*stat.AverageDurationSeconds-6) > 0.001 {
			t.Fatalf("durations: %+v median=%v mean=%v", stat, *stat.MedianDurationSeconds, *stat.AverageDurationSeconds)
		}
		if attempts && stat.Retries != 2 {
			t.Fatalf("retries: %+v", stat)
		}
	}
}

func TestStatistics_UnstartedAttemptsHaveTheUnknownDay(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	f.attempt(t, "started", "build", "1", at)
	f.attempt(t, "waiting", "build", "2", at)
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE flow_job_runs SET started_at=NULL WHERE id='waiting-job'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	page, err := f.reports.Statistics(t.Context(), reporting.Query{GroupBy: "day", Limit: 50}, true)
	if err != nil {
		t.Fatal(err)
	}
	days := map[string]int64{}
	for _, item := range page.Items {
		days[item.Key] += item.Count
	}
	if len(days) != 2 || days["2026-10-24"] != 1 || days["unknown"] != 1 {
		t.Fatalf("days: %v", days)
	}
}

func TestStatistics_CountsDistinctElementsInSelection(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	f.attempt(t, "first", "build", "shared", at)
	f.attempt(t, "second", "build", "shared", at)
	f.attempt(t, "third", "deploy", "other", at.Add(time.Hour))
	for _, test := range []struct {
		workflow string
		to       time.Time
		want     int64
	}{
		{"", at.Add(2 * time.Hour), 2}, {"build", at.Add(2 * time.Hour), 1}, {"", at.Add(time.Hour), 1}, {"absent", at.Add(2 * time.Hour), 0},
	} {
		page, err := f.reports.Statistics(t.Context(), reporting.Query{Workflow: test.workflow, From: at, To: test.to, Limit: 1}, false)
		if err != nil {
			t.Fatal(err)
		}
		if page.ElementCount == nil || *page.ElementCount != test.want {
			t.Fatalf("count for %+v: %+v", test, page)
		}
	}
}

func TestStatistics_GroupMedianUsesIndividualDurations(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i, seconds := range []int{1, 2, 3, 100} {
		id := fmt.Sprint(i)
		f.attempt(t, id, "build", id, at)
		state := "succeeded"
		if i == 3 {
			state = "failed"
		}
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), `UPDATE flow_job_runs SET state=?,ended_at=? WHERE id=?`, state, at.Add(time.Duration(seconds)*time.Second).Format("2006-01-02T15:04:05.000000000Z07:00"), id+"-job")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.reports.Statistics(t.Context(), reporting.Query{Workflow: "build", GroupBy: "step", Limit: 1}, true)
	if err != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("%+v %v", page, err)
	}
	for _, row := range page.Items {
		if row.GroupMedianDurationSeconds == nil || math.Abs(*row.GroupMedianDurationSeconds-2.5) > 0.001 {
			t.Fatalf("wrong group median: %+v", row)
		}
	}
}

func utc(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
func counts(page reporting.StatisticsPage) map[string]int64 {
	result := map[string]int64{}
	for _, item := range page.Items {
		result[item.Key] += item.Count
	}
	return result
}

// Paris leaves summer time (UTC+2) for winter time (UTC+1) at 2026-10-25T01:00Z.
func TestStatistics_LocalDaysAndHoursFollowDaylightSavingChange(t *testing.T) {
	f := setup(t)
	for i, at := range []string{"2026-10-24T21:30:00Z", "2026-10-24T22:30:00Z", "2026-10-25T00:30:00Z", "2026-10-25T01:30:00Z", "2026-10-25T22:30:00Z", "2026-10-25T23:30:00Z"} {
		f.attempt(t, fmt.Sprint(i), "build", fmt.Sprint(i), utc(t, at))
	}
	for _, test := range []struct {
		groupBy, timeZone string
		want              map[string]int64
	}{
		{"day", "Europe/Paris", map[string]int64{"2026-10-24": 1, "2026-10-25": 4, "2026-10-26": 1}},
		{"hour", "Europe/Paris", map[string]int64{"2026-10-24T23": 1, "2026-10-25T00": 1, "2026-10-25T02": 2, "2026-10-25T23": 1, "2026-10-26T00": 1}},
		{"day", "", map[string]int64{"2026-10-24": 2, "2026-10-25": 4}},
	} {
		for _, attempts := range []bool{false, true} {
			page, err := f.reports.Statistics(t.Context(), reporting.Query{GroupBy: test.groupBy, TimeZone: test.timeZone, Limit: 50}, attempts)
			if err != nil {
				t.Fatal(err)
			}
			if got := counts(page); !maps.Equal(got, test.want) {
				t.Fatalf("%s in %q (attempts %v): got %v, want %v", test.groupBy, test.timeZone, attempts, got, test.want)
			}
		}
	}
	// The selected interval alone determines the offsets in use.
	page, err := f.reports.Statistics(t.Context(), reporting.Query{From: utc(t, "2026-10-25T01:00:00Z"), GroupBy: "day", TimeZone: "Europe/Paris", Limit: 50}, false)
	if want := map[string]int64{"2026-10-25": 2, "2026-10-26": 1}; err != nil || !maps.Equal(counts(page), want) {
		t.Fatalf("winter time only: %v %v, want %v", counts(page), err, want)
	}
}

func TestStatistics_UnstartedAttemptsKeepTheUnknownKey(t *testing.T) {
	f := setup(t)
	f.attempt(t, "started", "build", "1", utc(t, "2026-10-24T10:00:00Z"))
	f.attempt(t, "waiting", "build", "2", utc(t, "2026-10-24T11:00:00Z"))
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE flow_job_runs SET started_at=NULL WHERE id='waiting-job'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for groupBy, want := range map[string]map[string]int64{
		"day":  {"2026-10-24": 1, "unknown": 1},
		"hour": {"2026-10-24T12": 1, "unknown": 1},
	} {
		page, err := f.reports.Statistics(t.Context(), reporting.Query{GroupBy: groupBy, TimeZone: "Europe/Paris", Limit: 50}, true)
		if err != nil {
			t.Fatalf("%s: %v", groupBy, err)
		}
		if got := counts(page); !maps.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v", groupBy, got, want)
		}
	}
}

func TestUsage_LocalDaysKeepUndatedReportsUnknown(t *testing.T) {
	f := setup(t)
	f.attempt(t, "run", "build", "1", time.Now())
	for i, at := range []string{"2026-10-24T22:30:00Z", "2026-10-25T22:30:00Z", ""} {
		report := tokens(byte('a'+i), "model", int64(i+1), 0, 0)
		if err := f.usage.RecordUsage(t.Context(), "run-job", report, true, 16<<20); err != nil {
			t.Fatal(err)
		}
		var recorded any
		if at != "" {
			recorded = utc(t, at).Format("2006-01-02T15:04:05.000000000Z07:00")
		}
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), `UPDATE exec_job_usage SET recorded_at=? WHERE report_id=?`, recorded, report.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.reports.Usage(t.Context(), reporting.Query{GroupBy: "day", TimeZone: "Europe/Paris", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range page.Items {
		got[item.Key] = item.Usage.Tokens
	}
	if want := map[string]string{"2026-10-25": "3", "unknown": "3"}; !maps.Equal(got, want) {
		t.Fatalf("usage days: got %v, want %v", got, want)
	}
}

func TestStatistics_EndedTimeSelectsCompletedRuns(t *testing.T) {
	f := setup(t)
	created := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []string{"early", "late", "open"} {
		f.attempt(t, id, "build", id, created)
	}
	for id, at := range map[string]string{"early": "2026-10-24T22:30:00Z", "late": "2026-10-26T10:00:00Z"} {
		if err := f.runs.EndRun(t.Context(), id, workflow.RunSucceeded, workflow.Result{}, utc(t, at)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.reports.Statistics(t.Context(), reporting.Query{Time: "ended", GroupBy: "day", TimeZone: "Europe/Paris", Limit: 50}, false)
	if want := map[string]int64{"2026-10-25": 1, "2026-10-26": 1}; err != nil || !maps.Equal(counts(page), want) {
		t.Fatalf("ended days: %v %v, want %v", counts(page), err, want)
	}
	window := reporting.Query{From: utc(t, "2026-10-26T00:00:00Z"), To: utc(t, "2026-10-27T00:00:00Z"), Limit: 50}
	for _, test := range []struct {
		time string
		want map[string]int64
	}{{"ended", map[string]int64{"": 1}}, {"", map[string]int64{}}, {"created", map[string]int64{}}} {
		q := window
		q.Time = test.time
		page, err := f.reports.Statistics(t.Context(), q, false)
		if err != nil || !maps.Equal(counts(page), test.want) {
			t.Fatalf("time %q: %v %v, want %v", test.time, counts(page), err, test.want)
		}
	}
}

func TestStatistics_P95UsesNearestRank(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	durations := map[string][]int{"succeeded": {}, "failed": {100, 200}}
	for seconds := 1; seconds <= 20; seconds++ {
		durations["succeeded"] = append(durations["succeeded"], seconds)
	}
	for state, values := range durations {
		for _, seconds := range values {
			id := fmt.Sprintf("%s-%d", state, seconds)
			f.attempt(t, id, "build", id, at)
			if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
				_, err := tx.ExecContext(t.Context(), `UPDATE flow_job_runs SET state=?,ended_at=? WHERE id=?`, state, at.Add(time.Duration(seconds)*time.Second).Format("2006-01-02T15:04:05.000000000Z07:00"), id+"-job")
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err := f.reports.Statistics(t.Context(), reporting.Query{GroupBy: "workflow", Limit: 50}, true)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("%+v %v", page, err)
	}
	// Nearest rank: ceil(0.95*20)=19 for succeeded, ceil(0.95*2)=2 for failed and
	// ceil(0.95*22)=21 across the group, whose sorted samples are 1..20, 100, 200.
	want := map[string]float64{"succeeded": 19, "failed": 200}
	for _, row := range page.Items {
		if row.P95DurationSeconds == nil || math.Abs(*row.P95DurationSeconds-want[row.State]) > 0.001 {
			t.Fatalf("%s p95: %+v", row.State, row)
		}
		if row.GroupP95DurationSeconds == nil || math.Abs(*row.GroupP95DurationSeconds-100) > 0.001 {
			t.Fatalf("%s group p95: %+v", row.State, row)
		}
	}
}

func TestUsage_SelectsRunStatesAndGroupsByRun(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"failed", "running", "succeeded"} {
		f.attempt(t, id, "build", id, at)
		if err := f.usage.RecordUsage(t.Context(), id+"-job", tokens(byte('a'+i), "model", int64(1+i), 0, 0), true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	for id, state := range map[string]workflow.RunState{"failed": workflow.RunFailed, "succeeded": workflow.RunSucceeded} {
		if err := f.runs.EndRun(t.Context(), id, state, workflow.Result{}, at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		states []string
		tokens string
		runs   int64
	}{{[]string{"failed"}, "1", 1}, {[]string{"failed", "running"}, "3", 2}, {nil, "6", 3}} {
		page, err := f.reports.Usage(t.Context(), reporting.Query{RunStates: test.states, Limit: 50})
		if err != nil || len(page.Items) != 1 || page.Items[0].Usage.Tokens != test.tokens || page.Items[0].RunCount != test.runs {
			t.Fatalf("run states %v: %+v %v", test.states, page, err)
		}
	}
	page, err := f.reports.Usage(t.Context(), reporting.Query{GroupBy: "run", Runs: []string{"succeeded", "failed"}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range page.Items {
		got[item.Key] = item.Usage.Tokens
	}
	if want := map[string]string{"failed": "1", "succeeded": "3"}; !maps.Equal(got, want) {
		t.Fatalf("usage per run: got %v, want %v", got, want)
	}
}

func TestStatistics_AttemptsAndUsageByArm(t *testing.T) {
	f := setup(t)
	f.runs.SetRunCapture(func(_ context.Context, _ *sql.Tx, run *workflow.Run, spec workflow.Spec[string]) (workflow.Spec[string], error) {
		if run.ID != "outside" {
			run.Spec.Arms = map[string]string{"review-depth": run.ID[:1]}
		}
		return spec, nil
	})
	for i, id := range []string{"a1", "a2", "b1", "outside"} {
		f.attempt(t, id, "build", id, time.Now().UTC())
		if err := f.usage.RecordUsage(t.Context(), id+"-job", tokens(byte('a'+i), "model", int64(i+1), 0, 0), true, 16<<20); err != nil {
			t.Fatal(err)
		}
	}
	q := reporting.Query{GroupBy: "arm", Experiment: "review-depth", Limit: 50}
	jobs, err := f.reports.Statistics(t.Context(), q, true)
	if err != nil || !maps.Equal(counts(jobs), map[string]int64{"a": 2, "b": 1}) {
		t.Fatalf("jobs: %+v, %v", jobs, err)
	}
	q.Limit = 1
	q.RunStates = []string{"running"}
	for i, key := range []string{"a", "b"} {
		page, err := f.reports.Usage(t.Context(), q)
		if err != nil || len(page.Items) != 1 || page.Items[0].Key != key || page.Items[0].RunCount != int64(2-i) || page.Items[0].Usage.Tokens != "3" {
			t.Fatalf("usage for %s: %+v, %v", key, page, err)
		}
		q.After = page.Next
	}
	if q.After != "" {
		t.Fatalf("unexpected continuation: %q", q.After)
	}
}
