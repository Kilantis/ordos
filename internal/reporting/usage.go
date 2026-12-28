package reporting

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// UsageLine retains separate rows when currency or price changes. Decimal strings
// preserve exact totals in clients, including quantities beyond JavaScript's safe integer range.
type UsageLine struct {
	Model           string  `json:"model"`
	Category        string  `json:"category"`
	Quantity        string  `json:"quantity"`
	Currency        string  `json:"currency,omitempty"`
	PricePerMillion *string `json:"pricePerMillion,omitempty"`
	Cost            *string `json:"cost,omitempty"`
}
type UsageSummary struct {
	Counts         map[string]string `json:"counts" doc:"General measurement totals as decimal strings, preserving large sums and small fractions."`
	Tokens         string            `json:"tokens" doc:"Total non-overlapping token quantities, as an exact decimal integer."`
	Costs          map[string]string `json:"costs" doc:"Known costs by currency, as decimal strings. Unpriced quantities are excluded, not valued at zero."`
	UnpricedTokens string            `json:"unpricedTokens"`
	Lines          []UsageLine       `json:"lines"`
}
type UsageGroup struct {
	RunCount int64        `json:"runCount" doc:"Distinct runs with usage reports in this selection."`
	Key      string       `json:"key" doc:"Grouping value; for element, a JSON-encoded [type,id] pair that preserves both boundaries."`
	Usage    UsageSummary `json:"usage"`
}
type UsagePage struct {
	Items []UsageGroup `json:"items"`
	Next  string       `json:"next,omitempty"`
}
type UsageRecord struct {
	protocol.UsageReport
	RecordedAt *time.Time            `json:"recordedAt,omitempty" doc:"Server acceptance time. Absent on reports recorded before timestamp collection."`
	Pricing    *execution.ModelPrice `json:"pricing,omitempty" doc:"Tariff captured at first acceptance. Absent when the model was unknown."`
	Charges    []UsageLine           `json:"charges"`
}

func emptyUsage() UsageSummary {
	return UsageSummary{Counts: map[string]string{}, Tokens: "0", Costs: map[string]string{}, UnpricedTokens: "0", Lines: []UsageLine{}}
}
func addInteger(a string, b int64) string {
	n, _ := new(big.Int).SetString(a, 10)
	return n.Add(n, big.NewInt(b)).String()
}
func addDecimal(a, b string) string {
	x := new(big.Rat)
	if a != "" {
		x.SetString(a)
	}
	y, _ := new(big.Rat).SetString(b)
	x.Add(x, y)
	return strings.TrimRight(strings.TrimRight(x.FloatString(12), "0"), ".")
}
func decodeReport(data string) (protocol.UsageReport, error) {
	var r protocol.UsageReport
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return r, err
	}
	var legacy struct {
		Model  string           `json:"model"`
		Counts map[string]int64 `json:"counts"`
	}
	// Older token reports used a sibling model field. Their prices remain unknown.
	var header struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal([]byte(data), &header); err != nil {
		return r, err
	}
	if header.Model != "" {
		if err := json.Unmarshal([]byte(data), &legacy); err != nil {
			return r, err
		}
		r.Counts = nil
		r.Tokens = &protocol.TokenUsage{Model: legacy.Model, Counts: legacy.Counts}
	}
	return r, nil
}
func record(data string, at, pricing sql.NullString) (UsageRecord, error) {
	r, err := decodeReport(data)
	if err != nil {
		return UsageRecord{}, err
	}
	out := UsageRecord{UsageReport: r, Charges: []UsageLine{}}
	if at.Valid {
		t, err := time.Parse(timeLayout, at.String)
		if err != nil {
			return out, err
		}
		out.RecordedAt = &t
	}
	if pricing.Valid {
		out.Pricing = &execution.ModelPrice{}
		if err := json.Unmarshal([]byte(pricing.String), out.Pricing); err != nil {
			return out, err
		}
	}
	if r.Tokens != nil {
		keys := make([]string, 0, len(r.Tokens.Counts))
		for key := range r.Tokens.Counts {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, category := range keys {
			quantity := r.Tokens.Counts[category]
			if category == "input" {
				quantity -= r.Tokens.Counts["cached-input"]
			}
			line := UsageLine{Model: r.Tokens.Model, Category: category, Quantity: strconv.FormatInt(quantity, 10)}
			if out.Pricing != nil {
				if price, ok := out.Pricing.Prices[category]; ok {
					cost, err := execution.TokenCost(line.Quantity, price)
					if err != nil {
						return out, err
					}
					line.PricePerMillion = &price
					line.Currency = out.Pricing.Currency
					line.Cost = &cost
				}
			}
			out.Charges = append(out.Charges, line)
		}
	}
	return out, nil
}

// accumulation indexes only distinct tariff/category combinations; individual
// reports are decoded one at a time and discarded after accumulation.
type accumulation struct {
	summary UsageSummary
	indexes map[usageLineKey]int
	counts  map[string]*measurementTotal
	// values holds the latest value report by name, in arrival order.
	values map[string]string
}

type usageLineKey struct{ model, category, currency, price string }

func lineKey(line UsageLine) usageLineKey {
	key := usageLineKey{model: line.Model, category: line.Category, currency: line.Currency}
	if line.PricePerMillion != nil {
		key.price = *line.PricePerMillion
	}
	return key
}

type measurementTotal struct {
	value    big.Rat
	decimals int
}

func (t *measurementTotal) add(value float64) {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	_, fraction, _ := strings.Cut(text, ".")
	t.decimals = max(t.decimals, len(fraction))
	number, _ := new(big.Rat).SetString(text)
	t.value.Add(&t.value, number)
}

func newAccumulation() *accumulation {
	return &accumulation{summary: emptyUsage(), indexes: map[usageLineKey]int{}, counts: map[string]*measurementTotal{}, values: map[string]string{}}
}
func (a *accumulation) add(r UsageRecord) error {
	for name, value := range r.Values {
		a.values[name] = strconv.FormatFloat(value, 'f', -1, 64)
	}
	for category, value := range r.Counts {
		if a.counts[category] == nil {
			a.counts[category] = &measurementTotal{}
		}
		a.counts[category].add(value)
	}
	for _, line := range r.Charges {
		quantity, err := strconv.ParseInt(line.Quantity, 10, 64)
		if err != nil {
			return err
		}
		a.summary.Tokens = addInteger(a.summary.Tokens, quantity)
		if line.Cost == nil {
			a.summary.UnpricedTokens = addInteger(a.summary.UnpricedTokens, quantity)
		} else {
			a.summary.Costs[line.Currency] = addDecimal(a.summary.Costs[line.Currency], *line.Cost)
		}
		key := lineKey(line)
		if index, ok := a.indexes[key]; ok {
			current := &a.summary.Lines[index]
			current.Quantity = addInteger(current.Quantity, quantity)
			if current.Cost != nil {
				cost := addDecimal(*current.Cost, *line.Cost)
				current.Cost = &cost
			}
		} else {
			a.indexes[key] = len(a.summary.Lines)
			a.summary.Lines = append(a.summary.Lines, line)
		}
	}
	return nil
}

// latest returns the latest value report by name.
func (a *accumulation) latest() map[string]string { return maps.Clone(a.values) }

func (a *accumulation) result() UsageSummary {
	for category, total := range a.counts {
		text := total.value.FloatString(total.decimals)
		if total.decimals > 0 {
			text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
		}
		a.summary.Counts[category] = text
	}
	sort.Slice(a.summary.Lines, func(i, j int) bool {
		x, y := lineKey(a.summary.Lines[i]), lineKey(a.summary.Lines[j])
		return cmp.Or(cmp.Compare(x.model, y.model), cmp.Compare(x.category, y.category), cmp.Compare(x.currency, y.currency), cmp.Compare(x.price, y.price)) < 0
	})
	return a.summary
}
func (s *Store) usageSource(q Query) (string, []any) {
	where, args := filter(q, "u.recorded_at", "j.run")
	if q.Model != "" {
		where += " AND coalesce(json_extract(u.report,'$.tokens.model'),json_extract(u.report,'$.model'))=?"
		args = append(args, q.Model)
	}
	if q.Experiment != "" {
		_, inExperiment := s.arm(q, "j.run")
		where += inExperiment
	}
	join := ""
	if len(q.RunStates) > 0 {
		join = " JOIN " + s.runs + " r ON r.id=j.run"
		where += " AND r.state IN (" + placeholders(len(q.RunStates)) + ")"
		for _, state := range q.RunStates {
			args = append(args, state)
		}
	}
	return " FROM " + s.usage + " u JOIN " + s.jobs + " j ON j.id=u.job_run" + join + " WHERE " + where, args
}
func (s *Store) usageGroup(ctx context.Context, tx *sql.Tx, q Query, source string, args []any) (string, error) {
	switch q.GroupBy {
	case "workflow":
		return "j.workflow", nil
	case "element":
		return "json_array(j.element_type,j.element_id)", nil
	case "model":
		return "coalesce(json_extract(u.report,'$.tokens.model'),json_extract(u.report,'$.model'),'')", nil
	case "day", "hour":
		key, err := timeKey(ctx, tx, q, "u.recorded_at", source, args)
		return "coalesce(" + key + ",'unknown')", err
	case "step":
		return "j.step", nil
	case "job":
		return "j.job", nil
	case "run":
		return "j.run", nil
	case "arm":
		arm, _ := s.arm(q, "j.run")
		return arm, nil
	default:
		return "''", nil
	}
}
func (s *Store) Usage(ctx context.Context, q Query) (UsagePage, error) {
	if err := q.CheckUsage(); err != nil {
		return UsagePage{}, err
	}
	source, args := s.usageSource(q)
	type usageCount struct {
		key  string
		runs int64
	}
	page := UsagePage{Items: []UsageGroup{}}
	var groups []string
	values := map[string]*accumulation{}
	runCounts := map[string]int64{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		group, err := s.usageGroup(ctx, tx, q, source, args)
		if err != nil {
			return err
		}
		counts, err := queryRows(ctx, tx, "SELECT "+group+",COUNT(DISTINCT j.run)"+source+" AND "+group+">=? GROUP BY 1 ORDER BY 1 LIMIT ?", append(append([]any{}, args...), q.After, q.Limit+1), func(rows *sql.Rows) (usageCount, error) {
			var count usageCount
			err := rows.Scan(&count.key, &count.runs)
			return count, err
		})
		if err != nil {
			return err
		}
		for _, count := range counts {
			groups = append(groups, count.key)
			runCounts[count.key] = count.runs
		}
		if len(groups) > q.Limit {
			page.Next = groups[q.Limit]
			groups = groups[:q.Limit]
		}
		if len(groups) == 0 {
			return nil
		}
		for _, key := range groups {
			values[key] = newAccumulation()
			args = append(args, key)
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+group+",u.report,u.recorded_at,u.pricing"+source+" AND "+group+" IN ("+placeholders(len(groups))+") ORDER BY u.sequence", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key, data string
			var at, pricing sql.NullString
			if err := rows.Scan(&key, &data, &at, &pricing); err != nil {
				return err
			}
			r, err := record(data, at, pricing)
			if err != nil {
				return err
			}
			if err := values[key].add(r); err != nil {
				return err
			}
		}
		return rows.Err()
	})
	if err != nil {
		return UsagePage{Items: []UsageGroup{}}, err
	}
	for _, key := range groups {
		page.Items = append(page.Items, UsageGroup{Key: key, RunCount: runCounts[key], Usage: values[key].result()})
	}
	return page, nil
}
func (s *Store) Summary(ctx context.Context, run, attempt string) (UsageSummary, error) {
	q := Query{Execution: attempt, Limit: 1}
	if run != "" {
		q.Runs = []string{run}
	}
	page, err := s.Usage(ctx, q)
	if err != nil {
		return UsageSummary{}, err
	}
	if len(page.Items) == 0 {
		return emptyUsage(), nil
	}
	return page.Items[0].Usage, nil
}
func (s *Store) UsageRecords(ctx context.Context, attempt string, after int64, limit int) ([]UsageRecord, int64, error) {
	if after < 0 || limit < 1 || limit > 200 {
		return nil, after, fmt.Errorf("invalid usage page")
	}
	next := after
	result, err := read(ctx, s.database, "SELECT sequence,report,recorded_at,pricing FROM "+s.usage+" WHERE job_run=? AND sequence>? ORDER BY sequence LIMIT ?", []any{attempt, after, limit}, func(rows *sql.Rows) (UsageRecord, error) {
		var data string
		var at, pricing sql.NullString
		if err := rows.Scan(&next, &data, &at, &pricing); err != nil {
			return UsageRecord{}, err
		}
		return record(data, at, pricing)
	})
	return result, next, err
}

// ExecutionSummaries reads one page's attempt totals without a query per attempt.
func (s *Store) ExecutionSummaries(ctx context.Context, ids []string) (map[string]UsageSummary, error) {
	if len(ids) > 200 {
		return nil, fmt.Errorf("at most 200 execution summaries per query")
	}
	totals := map[string]*accumulation{}
	args := []any{}
	for _, id := range ids {
		totals[id] = newAccumulation()
		args = append(args, id)
	}
	result := map[string]UsageSummary{}
	if len(ids) == 0 {
		return result, nil
	}
	query := "SELECT job_run,report,recorded_at,pricing FROM " + s.usage + " WHERE job_run IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ") ORDER BY sequence"
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, data string
			var at, pricing sql.NullString
			if err := rows.Scan(&id, &data, &at, &pricing); err != nil {
				return err
			}
			r, err := record(data, at, pricing)
			if err != nil {
				return err
			}
			if err := totals[id].add(r); err != nil {
				return err
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	for id, total := range totals {
		result[id] = total.result()
	}
	return result, nil
}
