package reporting

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"
)

// originSQL reads the first input event of run r and the source run's element.
// Keep the columns in the same order as originFields.targets.
func (s *Store) originSQL() string {
	return `coalesce(json_extract(r.events,'$[0].Source.Kind'),''),
		coalesce(json_extract(r.events,'$[0].Name'),''),
		coalesce(json_extract(r.events,'$[0].Source.ID'),''),
		coalesce(json_extract(r.events,'$[0].Source.Path'),''),
		coalesce(json_extract(r.events,'$[0].Source.Endpoint'),''),
		coalesce(json_extract(r.events,'$[0].Source.Trigger'),''),
		coalesce(json_extract(r.events,'$[0].Source.WorkflowID'),''),
		coalesce(json_extract(r.events,'$[0].Source.RunID'),''),
		coalesce(json_extract(r.events,'$[0].Source.Step'),''),
		coalesce((SELECT json_array(src.element_type,src.element_id)
			FROM ` + s.runs + ` src WHERE src.id=json_extract(r.events,'$[0].Source.RunID')),'')`
}

// originFields receives the columns of originSQL.
type originFields struct {
	kind, name, call, path, endpoint, trigger, workflow, run, step, element string
}

func (o *originFields) targets() []any {
	return []any{&o.kind, &o.name, &o.call, &o.path, &o.endpoint, &o.trigger, &o.workflow, &o.run, &o.step, &o.element}
}

// origin describes what started a run from its first input event.
func (o originFields) origin() *RunOrigin {
	switch o.kind {
	case "hook":
		origin := &RunOrigin{Kind: "hook", Endpoint: o.endpoint, Trigger: o.trigger}
		if o.trigger == "" {
			// The request path stands for the endpoint until the call names it.
			origin.Endpoint, origin.Call, origin.Path = o.path, o.call, o.path
		}
		return origin
	case "entries":
		return &RunOrigin{Kind: "entries", Endpoint: o.endpoint, Trigger: o.trigger}
	case "transition":
		origin := &RunOrigin{Kind: "transition", Run: o.run, Workflow: o.workflow, Step: o.step, Action: o.name}
		var element []string
		if json.Unmarshal([]byte(o.element), &element) == nil && len(element) == 2 {
			origin.Element = &ElementIdentity{Type: element[0], ID: element[1]}
		}
		return origin
	}
	return &RunOrigin{Kind: "request"}
}

// activeRuns groups unfinished runs by element. Runs that have started come
// first, followed by those still waiting. Each group is ordered by creation time.
func (s *Store) activeRuns(ctx context.Context, tx *sql.Tx, set string, args []any) (map[elementKey][]ActiveRun, error) {
	type activeRow struct {
		key     elementKey
		run     ActiveRun
		created string
		started sql.NullString
		origin  originFields
	}
	rows, err := queryRows(ctx, tx, "SELECT r.element_type,r.element_id,r.id,r.workflow,r.group_name,r.state,r.step,r.created_at,r.started_at,"+s.originSQL()+
		" FROM "+s.runs+" r WHERE (r.element_type,r.element_id) IN "+set+" AND r.state IN ('queued','running','paused')"+
		" ORDER BY r.started_at IS NULL,r.created_at,r.id", args, func(rows *sql.Rows) (activeRow, error) {
		var row activeRow
		targets := append([]any{&row.key.typ, &row.key.id, &row.run.ID, &row.run.Workflow, &row.run.Group, &row.run.State, &row.run.Step, &row.created, &row.started}, row.origin.targets()...)
		err := rows.Scan(targets...)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("read active runs: %w", err)
	}
	result := map[elementKey][]ActiveRun{}
	var started []string
	for _, row := range rows {
		if row.started.Valid {
			started = append(started, row.run.ID)
		}
	}
	progress, err := s.progress(ctx, tx, started)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		run := row.run
		if run.Group == "" {
			run.Group = run.Workflow
		}
		since := row.created
		if row.started.Valid {
			since = row.started.String
		}
		if run.Since, err = time.Parse(timeLayout, since); err != nil {
			return nil, err
		}
		if !row.started.Valid {
			run.Step = ""
		} else {
			run.Steps = progress[run.ID]
			for i := range run.Steps {
				if run.Steps[i].Name == run.Step {
					run.Steps[i].State = "current"
				}
			}
		}
		run.Origin = row.origin.origin()
		result[row.key] = append(result[row.key], run)
	}
	return result, nil
}

// progress returns the steps of each run in order, done once visited and
// pending otherwise; the caller marks the current step.
func (s *Store) progress(ctx context.Context, tx *sql.Tx, runs []string) (map[string][]RunProgressStep, error) {
	result := map[string][]RunProgressStep{}
	if len(runs) == 0 {
		return result, nil
	}
	ids := make([]any, len(runs))
	for i, run := range runs {
		ids[i] = run
	}
	type stepRow struct{ run, name string }
	steps, err := queryRows(ctx, tx, "SELECT r.id,json_extract(step.value,'$.Name') FROM "+s.runs+" r, json_each(coalesce(json_extract(r.workflow_spec,'$.Steps'),'[]')) step WHERE r.id IN ("+placeholders(len(ids))+") ORDER BY r.id,CAST(step.key AS INTEGER)", ids, func(rows *sql.Rows) (stepRow, error) {
		var row stepRow
		err := rows.Scan(&row.run, &row.name)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("read run steps: %w", err)
	}
	visited, err := queryRows(ctx, tx, "SELECT run,step FROM "+s.history+" WHERE run IN ("+placeholders(len(ids))+") AND kind='step-entered' GROUP BY run,step", ids, func(rows *sql.Rows) (stepRow, error) {
		var row stepRow
		err := rows.Scan(&row.run, &row.name)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("read visited steps: %w", err)
	}
	done := map[stepRow]bool{}
	for _, row := range visited {
		done[row] = true
	}
	for _, row := range steps {
		state := "pending"
		if done[row] {
			state = "done"
		}
		result[row.run] = append(result[row.run], RunProgressStep{Name: row.name, State: state})
	}
	return result, nil
}

// elementUsage accumulates the usage reports of the elements of set.
func (s *Store) elementUsage(ctx context.Context, tx *sql.Tx, set string, args []any) (map[elementKey]*accumulation, error) {
	totals := map[elementKey]*accumulation{}
	rows, err := tx.QueryContext(ctx, "SELECT j.element_type,j.element_id,u.report,u.recorded_at,u.pricing FROM "+s.usage+" u JOIN "+s.jobs+" j ON j.id=u.job_run WHERE (j.element_type,j.element_id) IN "+set+" ORDER BY u.sequence", args...)
	if err != nil {
		return nil, fmt.Errorf("read element usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key elementKey
		var data string
		var at, pricing sql.NullString
		if err := rows.Scan(&key.typ, &key.id, &data, &at, &pricing); err != nil {
			return nil, err
		}
		r, err := record(data, at, pricing)
		if err != nil {
			return nil, err
		}
		if totals[key] == nil {
			totals[key] = newAccumulation()
		}
		if err := totals[key].add(r); err != nil {
			return nil, err
		}
	}
	return totals, rows.Err()
}

// ElementRun is one run of an element.
type ElementRun struct {
	ID        string            `json:"id"`
	Workflow  string            `json:"workflow"`
	Group     string            `json:"group" doc:"Concurrency group: the declared one or the workflow ID."`
	State     string            `json:"state" enum:"queued,running,paused,succeeded,failed,cancelled"`
	Step      string            `json:"step,omitempty" doc:"Current step of a started run, last step of a finished one."`
	CreatedAt time.Time         `json:"createdAt"`
	StartedAt time.Time         `json:"startedAt,omitzero"`
	EndedAt   time.Time         `json:"endedAt,omitzero"`
	Costs     map[string]string `json:"costs" doc:"Known costs by currency, as decimal strings."`
	Origin    *RunOrigin        `json:"origin,omitempty"`
}

// ElementRunPage is one page of an element's runs, newest first.
type ElementRunPage struct {
	Runs []ElementRun `json:"runs"`
	Next string       `json:"next,omitempty"`
}

// ElementRuns returns one page of an element's runs, newest first. after is
// the next value of the previous page.
func (s *Store) ElementRuns(ctx context.Context, typ, id, after string, limit int) (ElementRunPage, error) {
	if limit < 1 || limit > 200 {
		return ElementRunPage{}, fmt.Errorf("limit must be between 1 and 200")
	}
	var createdBefore, idBefore string
	if after != "" {
		parts, err := elementPosition(after, 2)
		if err != nil {
			return ElementRunPage{}, err
		}
		createdBefore, idBefore = parts[0], parts[1]
	}
	page := ElementRunPage{Runs: []ElementRun{}}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		type runRow struct {
			run            ElementRun
			created        string
			started, ended sql.NullString
			origin         originFields
		}
		rows, err := queryRows(ctx, tx, "SELECT r.id,r.workflow,r.group_name,r.state,r.step,r.created_at,r.started_at,r.ended_at,"+s.originSQL()+
			" FROM "+s.runs+" r WHERE r.element_type=? AND r.element_id=? AND (?='' OR (r.created_at,r.id)<(?,?)) ORDER BY r.created_at DESC,r.id DESC LIMIT ?",
			[]any{typ, id, after, createdBefore, idBefore, limit + 1}, func(rows *sql.Rows) (runRow, error) {
				var row runRow
				targets := append([]any{&row.run.ID, &row.run.Workflow, &row.run.Group, &row.run.State, &row.run.Step, &row.created, &row.started, &row.ended}, row.origin.targets()...)
				err := rows.Scan(targets...)
				return row, err
			})
		if err != nil {
			return fmt.Errorf("read element runs: %w", err)
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[len(rows)-1]
			page.Next = string(mustJSON([]string{last.created, last.run.ID}))
		}
		ids := make([]any, 0, len(rows))
		for _, row := range rows {
			run := row.run
			if run.Group == "" {
				run.Group = run.Workflow
			}
			if !row.started.Valid {
				run.Step = ""
			}
			if run.CreatedAt, err = time.Parse(timeLayout, row.created); err != nil {
				return err
			}
			for _, at := range []struct {
				text   sql.NullString
				target *time.Time
			}{{row.started, &run.StartedAt}, {row.ended, &run.EndedAt}} {
				if at.text.Valid {
					if *at.target, err = time.Parse(timeLayout, at.text.String); err != nil {
						return err
					}
				}
			}
			run.Origin = row.origin.origin()
			run.Costs = map[string]string{}
			page.Runs = append(page.Runs, run)
			ids = append(ids, run.ID)
		}
		if len(ids) == 0 {
			return nil
		}
		costs, err := s.runUsage(ctx, tx, ids)
		if err != nil {
			return err
		}
		for i := range page.Runs {
			if total := costs[page.Runs[i].ID]; total != nil {
				page.Runs[i].Costs = total.result().Costs
			}
		}
		return nil
	})
	if err != nil {
		return ElementRunPage{Runs: []ElementRun{}}, err
	}
	return page, nil
}

// runUsage accumulates the usage reports of runs.
func (s *Store) runUsage(ctx context.Context, tx *sql.Tx, runs []any) (map[string]*accumulation, error) {
	totals := map[string]*accumulation{}
	rows, err := tx.QueryContext(ctx, "SELECT j.run,u.report,u.recorded_at,u.pricing FROM "+s.usage+" u JOIN "+s.jobs+" j ON j.id=u.job_run WHERE j.run IN ("+placeholders(len(runs))+") ORDER BY u.sequence", runs...)
	if err != nil {
		return nil, fmt.Errorf("read run usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var run, data string
		var at, pricing sql.NullString
		if err := rows.Scan(&run, &data, &at, &pricing); err != nil {
			return nil, err
		}
		r, err := record(data, at, pricing)
		if err != nil {
			return nil, err
		}
		if totals[run] == nil {
			totals[run] = newAccumulation()
		}
		if err := totals[run].add(r); err != nil {
			return nil, err
		}
	}
	return totals, rows.Err()
}

// ElementFigures are an element's totals beyond its summary.
type ElementFigures struct {
	// Tokens is the total of non-overlapping token quantities.
	Tokens string
	// ComputeSeconds sums the durations of its completed job attempts.
	ComputeSeconds int64
	// Counts sums its count reports by name; Values holds the latest value
	// report by name.
	Counts, Values map[string]string
}

// ElementFigures reads an element's token, compute and counter totals.
func (s *Store) ElementFigures(ctx context.Context, typ, id string) (ElementFigures, error) {
	figures := ElementFigures{Tokens: "0", Counts: map[string]string{}, Values: map[string]string{}}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		set, args := elementSet([]elementKey{{typ, id}})
		usage, err := s.elementUsage(ctx, tx, set, args)
		if err != nil {
			return err
		}
		if total := usage[elementKey{typ, id}]; total != nil {
			summary := total.result()
			figures.Tokens, figures.Counts, figures.Values = summary.Tokens, summary.Counts, total.latest()
		}
		var seconds float64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(max(0,(julianday(ended_at)-julianday(started_at))*86400.0)),0) FROM "+s.jobs+
			" WHERE element_type=? AND element_id=? AND started_at IS NOT NULL AND ended_at IS NOT NULL", typ, id).Scan(&seconds); err != nil {
			return fmt.Errorf("read element compute time: %w", err)
		}
		figures.ComputeSeconds = int64(math.Round(seconds))
		return nil
	})
	return figures, err
}

// WorkflowFigures are an element's figures for one workflow.
type WorkflowFigures struct {
	Workflow       string            `json:"workflow"`
	Runs           int64             `json:"runs"`
	Costs          map[string]string `json:"costs"`
	Tokens         string            `json:"tokens"`
	ComputeSeconds int64             `json:"computeSeconds"`
}

// ModelFigures are an element's consumption of one model.
type ModelFigures struct {
	Model  string            `json:"model"`
	Costs  map[string]string `json:"costs"`
	Tokens string            `json:"tokens"`
}

// StepDurations describe the completed visits of one step of a workflow:
// from the start of their first attempt to the end of their last.
type StepDurations struct {
	Workflow      string  `json:"workflow"`
	Step          string  `json:"step"`
	Executions    int64   `json:"executions"`
	MedianSeconds float64 `json:"medianSeconds"`
	P95Seconds    float64 `json:"p95Seconds" doc:"95th percentile by nearest rank."`
}

// CounterValue is the total of a counter in one mode: the sum of its count
// reports, or its latest value report.
type CounterValue struct {
	Key   string `json:"key"`
	Mode  string `json:"mode" enum:"sum,last"`
	Value string `json:"value"`
}

// ElementStatistics summarizes usage, timing and run states for one element.
type ElementStatistics struct {
	ByWorkflow []WorkflowFigures `json:"byWorkflow"`
	ByModel    []ModelFigures    `json:"byModel"`
	Steps      []StepDurations   `json:"steps"`
	Counters   []CounterValue    `json:"counters" doc:"Every counter reported for the element, in both modes."`
	States     map[string]int64  `json:"states" doc:"Its runs by current state."`
}

// ElementStatistics reads an element's figures by workflow, model and step,
// its counters and its runs by state.
func (s *Store) ElementStatistics(ctx context.Context, typ, id string) (ElementStatistics, error) {
	stats := ElementStatistics{ByWorkflow: []WorkflowFigures{}, ByModel: []ModelFigures{}, Steps: []StepDurations{}, Counters: []CounterValue{}, States: map[string]int64{}}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		type workflowRow struct {
			workflow, state string
			runs            int64
		}
		runs, err := queryRows(ctx, tx, "SELECT workflow,state,count(*) FROM "+s.runs+" WHERE element_type=? AND element_id=? GROUP BY workflow,state", []any{typ, id}, func(rows *sql.Rows) (workflowRow, error) {
			var row workflowRow
			err := rows.Scan(&row.workflow, &row.state, &row.runs)
			return row, err
		})
		if err != nil {
			return fmt.Errorf("read element runs by workflow: %w", err)
		}
		byWorkflow := map[string]*WorkflowFigures{}
		figuresOf := func(workflow string) *WorkflowFigures {
			if byWorkflow[workflow] == nil {
				byWorkflow[workflow] = &WorkflowFigures{Workflow: workflow, Costs: map[string]string{}, Tokens: "0"}
			}
			return byWorkflow[workflow]
		}
		for _, row := range runs {
			figuresOf(row.workflow).Runs += row.runs
			stats.States[row.state] += row.runs
		}
		type computeRow struct {
			workflow string
			seconds  float64
		}
		compute, err := queryRows(ctx, tx, "SELECT workflow,coalesce(sum(max(0,(julianday(ended_at)-julianday(started_at))*86400.0)),0) FROM "+s.jobs+
			" WHERE element_type=? AND element_id=? AND started_at IS NOT NULL AND ended_at IS NOT NULL GROUP BY workflow", []any{typ, id}, func(rows *sql.Rows) (computeRow, error) {
			var row computeRow
			err := rows.Scan(&row.workflow, &row.seconds)
			return row, err
		})
		if err != nil {
			return fmt.Errorf("read element compute time by workflow: %w", err)
		}
		for _, row := range compute {
			figuresOf(row.workflow).ComputeSeconds = int64(math.Round(row.seconds))
		}
		perWorkflow := map[string]*accumulation{}
		overall := newAccumulation()
		reports, err := tx.QueryContext(ctx, "SELECT j.workflow,u.report,u.recorded_at,u.pricing FROM "+s.usage+" u JOIN "+s.jobs+" j ON j.id=u.job_run WHERE j.element_type=? AND j.element_id=? ORDER BY u.sequence", typ, id)
		if err != nil {
			return fmt.Errorf("read element usage: %w", err)
		}
		for reports.Next() {
			var workflow, data string
			var at, pricing sql.NullString
			if err := reports.Scan(&workflow, &data, &at, &pricing); err != nil {
				reports.Close()
				return err
			}
			r, err := record(data, at, pricing)
			if err != nil {
				reports.Close()
				return err
			}
			if perWorkflow[workflow] == nil {
				perWorkflow[workflow] = newAccumulation()
			}
			for _, total := range []*accumulation{perWorkflow[workflow], overall} {
				if err := total.add(r); err != nil {
					reports.Close()
					return err
				}
			}
		}
		if err := reports.Close(); err != nil {
			return err
		}
		if err := reports.Err(); err != nil {
			return err
		}
		for workflow, total := range perWorkflow {
			summary := total.result()
			figures := figuresOf(workflow)
			figures.Costs, figures.Tokens = summary.Costs, summary.Tokens
		}
		for _, workflow := range slices.Sorted(maps.Keys(byWorkflow)) {
			stats.ByWorkflow = append(stats.ByWorkflow, *byWorkflow[workflow])
		}
		summary := overall.result()
		models := map[string]*ModelFigures{}
		for _, line := range summary.Lines {
			model := models[line.Model]
			if model == nil {
				model = &ModelFigures{Model: line.Model, Costs: map[string]string{}, Tokens: "0"}
				models[line.Model] = model
			}
			model.Tokens = addDecimal(model.Tokens, line.Quantity)
			if line.Cost != nil {
				model.Costs[line.Currency] = addDecimal(model.Costs[line.Currency], *line.Cost)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(models)) {
			stats.ByModel = append(stats.ByModel, *models[name])
		}
		for _, key := range slices.Sorted(maps.Keys(summary.Counts)) {
			stats.Counters = append(stats.Counters, CounterValue{Key: key, Mode: "sum", Value: summary.Counts[key]})
		}
		latest := overall.latest()
		for _, key := range slices.Sorted(maps.Keys(latest)) {
			stats.Counters = append(stats.Counters, CounterValue{Key: key, Mode: "last", Value: latest[key]})
		}
		slices.SortStableFunc(stats.Counters, func(a, b CounterValue) int { return cmp.Compare(a.Key, b.Key) })
		stats.Steps, err = s.stepDurations(ctx, tx, typ, id)
		return err
	})
	if err != nil {
		return ElementStatistics{}, err
	}
	return stats, nil
}

// stepDurations measures the completed step visits of an element's runs, in
// the order steps were first visited within each workflow.
func (s *Store) stepDurations(ctx context.Context, tx *sql.Tx, typ, id string) ([]StepDurations, error) {
	type visitRow struct {
		workflow, step string
		seconds        float64
	}
	visits, err := queryRows(ctx, tx, "SELECT workflow,step,max(0,(julianday(max(ended_at))-julianday(min(started_at)))*86400.0) FROM "+s.jobs+
		" WHERE element_type=? AND element_id=? GROUP BY run,step,step_entry HAVING count(*)=count(ended_at) AND min(started_at) IS NOT NULL ORDER BY workflow,min(started_at)",
		[]any{typ, id}, func(rows *sql.Rows) (visitRow, error) {
			var row visitRow
			err := rows.Scan(&row.workflow, &row.step, &row.seconds)
			return row, err
		})
	if err != nil {
		return nil, fmt.Errorf("read element step durations: %w", err)
	}
	type stepKey struct{ workflow, step string }
	var order []stepKey
	samples := map[stepKey][]float64{}
	for _, visit := range visits {
		key := stepKey{visit.workflow, visit.step}
		if samples[key] == nil {
			order = append(order, key)
		}
		samples[key] = append(samples[key], visit.seconds)
	}
	result := []StepDurations{}
	for _, key := range order {
		durations := samples[key]
		slices.Sort(durations)
		n := len(durations)
		median := (durations[(n-1)/2] + durations[n/2]) / 2
		p95 := durations[(95*n+99)/100-1]
		result = append(result, StepDurations{Workflow: key.workflow, Step: key.step, Executions: int64(n), MedianSeconds: round(median), P95Seconds: round(p95)})
	}
	return result, nil
}

func round(seconds float64) float64 { return math.Round(seconds*10) / 10 }
