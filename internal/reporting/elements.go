package reporting

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

// ElementQuery selects element records. Run filters (from, to, workflow,
// states) select the elements with at least one matching run; the figures of
// a row describe all of the element's runs.
type ElementQuery struct {
	Query
	// Search matches a substring of the element's type/id or title,
	// ignoring ASCII letter case.
	Search string   `json:"search,omitempty"`
	States []string `json:"states,omitempty"`
	// Status selects open or closed elements; empty selects both.
	Status string `json:"status,omitempty"`
}

// ElementSummary is one element of the element list.
type ElementSummary struct {
	Type           string            `json:"type"`
	ID             string            `json:"id"`
	Title          string            `json:"title,omitempty"`
	Link           string            `json:"link,omitempty"`
	Status         string            `json:"status" enum:"open,closed"`
	Active         []ActiveRun       `json:"active" doc:"Queued, running and paused runs: started ones first, then queued ones, each oldest first."`
	AwaitingPerson int64             `json:"awaitingPerson" doc:"Open entries awaiting a person; zero for a closed element."`
	Costs          map[string]string `json:"costs" doc:"Known costs by currency, as decimal strings."`
	Runs           int64             `json:"runs"`
	Workflows      int64             `json:"workflows" doc:"Distinct workflows of its runs."`
	States         map[string]int64  `json:"states" doc:"Its runs by current state."`
	FirstRunAt     time.Time         `json:"firstRunAt"`
	LastRunAt      time.Time         `json:"lastRunAt" doc:"Creation time of its latest run."`
	LastActivityAt time.Time         `json:"lastActivityAt" doc:"Latest run creation, start, step entry or end, entry change or status change."`
}

// ElementPage is one page of the element list, latest activity first.
type ElementPage struct {
	Items []ElementSummary `json:"items"`
	Next  string           `json:"next,omitempty"`
}

// ActiveRun is a queued, running or paused run of an element.
type ActiveRun struct {
	ID       string            `json:"id"`
	Workflow string            `json:"workflow"`
	Group    string            `json:"group" doc:"Concurrency group: the declared one or the workflow ID."`
	State    string            `json:"state" enum:"queued,running,paused"`
	Step     string            `json:"step,omitempty" doc:"Current step of a started run."`
	Since    time.Time         `json:"since" doc:"Start time, or creation time of a queued run."`
	Steps    []RunProgressStep `json:"steps,omitempty" doc:"The workflow's steps in order, for a started run."`
	Origin   *RunOrigin        `json:"origin,omitempty"`
}

// RunProgressStep is a step of a started run: done once visited, current,
// or pending.
type RunProgressStep struct {
	Name  string `json:"name"`
	State string `json:"state" enum:"done,current,pending"`
}

// RunOrigin is what started a run: a webhook trigger, a transition of
// another run, an entries trigger, or a request.
type RunOrigin struct {
	Kind     string           `json:"kind" enum:"hook,transition,entries,request"`
	Endpoint string           `json:"endpoint,omitempty" doc:"For a hook or entries trigger: the trigger definition."`
	Trigger  string           `json:"trigger,omitempty" doc:"For a hook or entries trigger: the trigger's name."`
	Run      string           `json:"run,omitempty" doc:"For a transition: the source run."`
	Workflow string           `json:"workflow,omitempty" doc:"For a transition: the source run's workflow."`
	Step     string           `json:"step,omitempty" doc:"For a transition: the source step."`
	Action   string           `json:"action,omitempty" doc:"For a transition: the action that started this run."`
	Element  *ElementIdentity `json:"element,omitempty" doc:"For a transition: the source run's element."`
	// Call is the webhook call of a hook origin recorded before triggers
	// were named in run inputs; the server resolves its trigger from it.
	Call string `json:"-"`
	// Path is the request path of such a call.
	Path string `json:"-"`
}

// ElementIdentity names an element by type and ID.
type ElementIdentity struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

var ErrInvalidCursor = errors.New("invalid element cursor")

// elementPosition decodes the position at which a page of elements or runs resumes.
func elementPosition(cursor string, size int) ([]string, error) {
	var parts []string
	if json.Unmarshal([]byte(cursor), &parts) != nil || len(parts) != size {
		return nil, ErrInvalidCursor
	}
	return parts, nil
}

// Elements returns one page of element records, latest activity first. It
// leaves out the elements of trials unless the query names their type.
func (s *Store) Elements(ctx context.Context, q ElementQuery) (ElementPage, error) {
	if err := q.Query.Check(); err != nil {
		return ElementPage{}, err
	}
	if q.GroupBy != "" || q.Model != "" || q.Execution != "" || len(q.Runs) > 0 {
		return ElementPage{}, fmt.Errorf("unsupported element query field")
	}
	switch q.Status {
	case "", "open", "closed":
	default:
		return ElementPage{}, fmt.Errorf("status must be open or closed")
	}
	where, args := "1=1", []any{}
	for _, field := range []struct{ column, value string }{{"e.type", q.ElementType}, {"e.id", q.ElementID}, {"e.status", q.Status}} {
		if field.value != "" {
			where += " AND " + field.column + "=?"
			args = append(args, field.value)
		}
	}
	if q.ElementType != workflow.TrialElementType {
		where += " AND e.type<>'" + workflow.TrialElementType + "'"
	}
	if q.Search != "" {
		where += " AND (instr(lower(e.type||'/'||e.id),lower(?))>0 OR instr(lower(e.title),lower(?))>0)"
		args = append(args, q.Search, q.Search)
	}
	runFilter := q.Query
	runFilter.ElementType, runFilter.ElementID = "", ""
	runs, runArgs := filter(runFilter, "j.created_at", "j.id")
	if len(q.States) > 0 {
		if err := checkRunStates(q.States); err != nil {
			return ElementPage{}, err
		}
		runs += " AND j.state IN (" + placeholders(len(q.States)) + ")"
		for _, state := range q.States {
			runArgs = append(runArgs, state)
		}
	}
	if runs != "1=1" {
		where += " AND EXISTS (SELECT 1 FROM " + s.runs + " j WHERE j.element_type=e.type AND j.element_id=e.id AND " + runs + ")"
		args = append(args, runArgs...)
	}
	var activity, afterType, afterID string
	if q.After != "" {
		after, err := elementPosition(q.After, 3)
		if err != nil {
			return ElementPage{}, err
		}
		activity, afterType, afterID = after[0], after[1], after[2]
	}
	// Activity is stored in a fixed-width UTC layout, so text order is time order.
	query := `WITH listed AS (SELECT e.type,e.id,e.title,e.link,e.status,` + s.activitySQL("e") + ` AS activity FROM ` + s.elements + ` e WHERE ` + where + `)
 SELECT type,id,title,link,status,activity FROM listed
 WHERE ? = '' OR activity < ? OR (activity = ? AND (type,id) > (?,?))
 ORDER BY activity DESC, type, id LIMIT ?`
	page := ElementPage{Items: []ElementSummary{}}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := queryRows(ctx, tx, query, append(args, activity, activity, activity, afterType, afterID, q.Limit+1), func(rows *sql.Rows) (ElementSummary, error) {
			var row ElementSummary
			var activity string
			if err := rows.Scan(&row.Type, &row.ID, &row.Title, &row.Link, &row.Status, &activity); err != nil {
				return row, err
			}
			var err error
			row.LastActivityAt, err = time.Parse(timeLayout, activity)
			return row, err
		})
		if err != nil {
			return err
		}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			last := rows[len(rows)-1]
			page.Next = string(mustJSON([]string{timestamp(last.LastActivityAt), last.Type, last.ID}))
		}
		if err := s.describe(ctx, tx, rows); err != nil {
			return err
		}
		page.Items = rows
		return nil
	})
	if err != nil {
		return ElementPage{Items: []ElementSummary{}}, err
	}
	return page, nil
}

// Element reads one element's summary; found is false without a record.
func (s *Store) Element(ctx context.Context, typ, id string) (summary ElementSummary, found bool, err error) {
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := queryRows(ctx, tx, "SELECT e.type,e.id,e.title,e.link,e.status,"+s.activitySQL("e")+" FROM "+s.elements+" e WHERE e.type=? AND e.id=?", []any{typ, id}, func(rows *sql.Rows) (ElementSummary, error) {
			var row ElementSummary
			var activity string
			if err := rows.Scan(&row.Type, &row.ID, &row.Title, &row.Link, &row.Status, &activity); err != nil {
				return row, err
			}
			var err error
			row.LastActivityAt, err = time.Parse(timeLayout, activity)
			return row, err
		})
		if err != nil || len(rows) == 0 {
			return err
		}
		if err := s.describe(ctx, tx, rows); err != nil {
			return err
		}
		summary, found = rows[0], true
		return nil
	})
	return summary, found, err
}

// activitySQL is the latest activity of the element aliased e: its status
// change, its runs' creation, start, step entry and end, and its entries'
// changes.
func (s *Store) activitySQL(e string) string {
	return "max(" + e + ".status_changed_at," +
		"coalesce((SELECT max(max(r.created_at,coalesce(r.started_at,''),coalesce(r.step_since,''),coalesce(r.ended_at,''))) FROM " + s.runs + " r WHERE r.element_type=" + e + ".type AND r.element_id=" + e + ".id),'')," +
		"coalesce((SELECT max(n.at) FROM " + s.entryChanges + " n WHERE n.type=" + e + ".type AND n.id=" + e + ".id),''))"
}

func mustJSON(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

// elementKey identifies an element in maps.
type elementKey struct{ typ, id string }

type keyedCount struct {
	key elementKey
	n   int64
}

func scanKeyedCount(rows *sql.Rows) (keyedCount, error) {
	var item keyedCount
	err := rows.Scan(&item.key.typ, &item.key.id, &item.n)
	return item, err
}

// elementSet lists elements as SQL row values for an IN clause.
func elementSet(keys []elementKey) (string, []any) {
	values, args := make([]string, 0, len(keys)), make([]any, 0, 2*len(keys))
	for _, key := range keys {
		values = append(values, "(?,?)")
		args = append(args, key.typ, key.id)
	}
	return "(VALUES " + strings.Join(values, ",") + ")", args
}

// describe fills the run figures, active runs, awaited entries and costs of rows.
func (s *Store) describe(ctx context.Context, tx *sql.Tx, rows []ElementSummary) error {
	if len(rows) == 0 {
		return nil
	}
	index := make(map[elementKey]*ElementSummary, len(rows))
	keys := make([]elementKey, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		row.Active, row.Costs, row.States = []ActiveRun{}, map[string]string{}, map[string]int64{}
		key := elementKey{row.Type, row.ID}
		index[key] = row
		keys = append(keys, key)
	}
	set, args := elementSet(keys)
	type figure struct {
		key         elementKey
		state       string
		count       int64
		first, last string
	}
	figures, err := queryRows(ctx, tx, "SELECT element_type,element_id,state,count(*),min(created_at),max(created_at) FROM "+s.runs+
		" WHERE (element_type,element_id) IN "+set+" GROUP BY element_type,element_id,state", args, func(rows *sql.Rows) (figure, error) {
		var f figure
		err := rows.Scan(&f.key.typ, &f.key.id, &f.state, &f.count, &f.first, &f.last)
		return f, err
	})
	if err != nil {
		return fmt.Errorf("read element run figures: %w", err)
	}
	for _, f := range figures {
		row := index[f.key]
		row.States[f.state] += f.count
		row.Runs += f.count
		first, err := time.Parse(timeLayout, f.first)
		if err != nil {
			return err
		}
		last, err := time.Parse(timeLayout, f.last)
		if err != nil {
			return err
		}
		if row.FirstRunAt.IsZero() || first.Before(row.FirstRunAt) {
			row.FirstRunAt = first
		}
		if last.After(row.LastRunAt) {
			row.LastRunAt = last
		}
	}
	workflows, err := queryRows(ctx, tx, "SELECT element_type,element_id,count(DISTINCT workflow) FROM "+s.runs+
		" WHERE (element_type,element_id) IN "+set+" GROUP BY element_type,element_id", args, scanKeyedCount)
	if err != nil {
		return fmt.Errorf("read element workflows: %w", err)
	}
	for _, item := range workflows {
		index[item.key].Workflows = item.n
	}
	awaiting, err := queryRows(ctx, tx, "SELECT n.type,n.id,count(*) FROM "+s.entries+" n JOIN "+s.elements+
		" e ON e.type=n.type AND e.id=n.id WHERE e.status='open' AND n.state='open' AND n.who='person' AND (n.type,n.id) IN "+set+" GROUP BY n.type,n.id", args, scanKeyedCount)
	if err != nil {
		return fmt.Errorf("read entries awaiting a person: %w", err)
	}
	for _, item := range awaiting {
		index[item.key].AwaitingPerson = item.n
	}
	active, err := s.activeRuns(ctx, tx, set, args)
	if err != nil {
		return err
	}
	for key, runs := range active {
		index[key].Active = runs
	}
	usage, err := s.elementUsage(ctx, tx, set, args)
	if err != nil {
		return err
	}
	for key, total := range usage {
		index[key].Costs = total.result().Costs
	}
	return nil
}
