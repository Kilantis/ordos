package acp

import (
	"encoding/json"
	"maps"
	"math"
	"slices"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// UnknownModel names the model of tokens whose agent does not say which model
// it uses.
const UnknownModel = "unknown"

// tokens is what the agent reported of its consumption, in the messages that
// ACP drafts for it: https://agentclientprotocol.com/rfds/token-usage. An agent
// sends the tokens of each call to a model, a running total, or both.
type tokens struct {
	// selected is the model of the session, for tokens that name none.
	selected string
	// calls are those that name a model, and unnamed the others.
	calls, unnamed split
	callTotal      int64
	// total is the running total, and models the part of it that names a model.
	total  count
	models split
}

// count is a number of tokens. The input includes those read from the cache and
// those written to it. The total can hold more than the input and the output, when
// the agent does not say which they are.
type count struct{ total, input, read, written, output int64 }

func (c count) plus(more count) count {
	return count{c.total + more.total, c.input + more.input, c.read + more.read, c.written + more.written, c.output + more.output}
}

// minus leaves out the tokens of part. When the two do not say as much of their
// tokens, only the total of the rest is known.
func (c count) minus(part count) count {
	rest := count{c.total - part.total, c.input - part.input, c.read - part.read, c.written - part.written, c.output - part.output}
	if rest.input < 0 || rest.output < 0 || rest.input+rest.output > rest.total {
		return count{total: max(rest.total, 0)}
	}
	rest.read = min(max(rest.read, 0), rest.input)
	rest.written = min(max(rest.written, 0), rest.input-rest.read)
	return rest
}

func (c count) unclassified() int64 { return c.total - c.input - c.output }

// categories are those of ordosw tokens, whose input leaves out what is written to
// the cache. Tokens that are not said to be input or output have their own.
func (c count) categories() map[string]int64 {
	counts := map[string]int64{"input": c.input - c.written, "output": c.output}
	if c.read > 0 {
		counts["cached-input"] = c.read
	}
	if c.written > 0 {
		counts["cache-write"] = c.written
	}
	if rest := c.unclassified(); rest > 0 {
		counts["unclassified"] = rest
	}
	return counts
}

// split holds the tokens of each model.
type split map[string]count

func (s split) add(model string, more count) { s[model] = s[model].plus(more) }

// join combines named and unnamed calls.
func (s split) join(more split) split {
	all := maps.Clone(s)
	for model, one := range more {
		all.add(model, one)
	}
	return all
}

// best takes the larger total per model and prefers more detail on ties.
func (s split) best(other split) split {
	all := maps.Clone(s)
	for model, one := range other {
		if known := all[model]; one.total > known.total || one.total == known.total && one.unclassified() < known.unclassified() {
			all[model] = one
		}
	}
	return all
}

func (s split) exceeds(remaining int64) bool {
	for _, one := range s {
		if one.total > remaining {
			return true
		}
		remaining -= one.total
	}
	return false
}

func (s split) sum() (all count) {
	for _, one := range s {
		all = all.plus(one)
	}
	return all
}

// usage holds the counts of a message. A nil one was not sent.
type usage struct {
	Total   *int64 `json:"totalTokens"`
	Input   *int64 `json:"inputTokens"`
	Output  *int64 `json:"outputTokens"`
	Read    *int64 `json:"cachedReadTokens"`
	Written *int64 `json:"cachedWriteTokens"`
}

// count returns false for numbers that are missing or contradict each other. The
// total gives the input or the output when one of them is missing.
func (u usage) count() (count, bool) {
	if u.Total == nil {
		return count{}, false
	}
	c := count{total: *u.Total}
	switch {
	case u.Input != nil && u.Output != nil:
		c.input, c.output = *u.Input, *u.Output
		if c.input+c.output != c.total {
			return count{}, false
		}
	case u.Input != nil:
		c.input, c.output = *u.Input, c.total-*u.Input
	case u.Output != nil:
		c.input, c.output = c.total-*u.Output, *u.Output
	}
	if u.Input != nil || u.Output != nil {
		if u.Read != nil {
			c.read = *u.Read
		}
		if u.Written != nil {
			c.written = *u.Written
		}
	}
	return c, min(c.total, c.input, c.output, c.read, c.written) >= 0 && c.read <= c.input && c.written <= c.input-c.read
}

// option is a setting of the session.
type option struct {
	Category string          `json:"category"`
	Value    json.RawMessage `json:"currentValue"`
}

// selectModel keeps the model of the session's settings.
func (t *Turn) selectModel(options []option) {
	for _, one := range options {
		var model string
		if one.Category == "model" && json.Unmarshal(one.Value, &model) == nil {
			t.tokens.selected = model
			return
		}
	}
}

// model is the name to report.
func (t *Turn) model(name string) string {
	if name = t.name(name); name == "" || len(name) > protocol.MaxModelBytes {
		return UnknownModel
	}
	return name
}

// addCall counts the tokens of a call to a model. The model of the session says
// nothing of the one a subagent uses.
func (t *Turn) addCall(session string, update json.RawMessage) {
	var received struct {
		Model string `json:"model"`
		Usage usage  `json:"usage"`
	}
	if json.Unmarshal(update, &received) != nil {
		return
	}
	used, ok := received.Usage.count()
	if !ok || used.total > math.MaxInt64-t.tokens.callTotal {
		return
	}
	t.tokens.callTotal += used.total
	switch {
	case received.Model != "":
		t.tokens.calls.add(t.model(received.Model), used)
	case session == t.session:
		t.tokens.unnamed.add(t.model(t.tokens.selected), used)
	default:
		t.tokens.unnamed.add(UnknownModel, used)
	}
}

// setTotal replaces the running total of the session. An update without a total
// leaves it, and a null one clears it.
func (t *Turn) setTotal(update json.RawMessage) {
	var received struct {
		Total json.RawMessage `json:"cumulativeUsage"`
	}
	if json.Unmarshal(update, &received) != nil || len(received.Total) == 0 {
		return
	}
	var total *struct {
		usage
		Models []struct {
			Model string `json:"model"`
			Usage usage  `json:"usage"`
		} `json:"models"`
	}
	if json.Unmarshal(received.Total, &total) != nil {
		return
	}
	if total == nil {
		t.tokens.total, t.tokens.models = count{}, nil
		return
	}
	all, ok := total.count()
	if !ok {
		return
	}
	t.tokens.total, t.tokens.models = all, split{}
	remaining := all.total
	for _, one := range total.Models {
		if used, ok := one.Usage.count(); ok {
			// A contradictory breakdown must not inflate the session total.
			if used.total > remaining {
				t.tokens.models = nil
				return
			}
			remaining -= used.total
			t.tokens.models.add(t.model(one.Model), used)
		}
	}
}

// Tokens returns what the turn consumed, by model. The session has no earlier
// turn, so its total is that of the turn. The total also counts calls that the
// agent does not report one by one, but an agent can stop before it sends it.
func (t *Turn) Tokens() []protocol.TokenUsage {
	consumed, total := t.tokens.calls.join(t.tokens.unnamed), t.tokens.total
	if total.total > 0 && total.total >= consumed.sum().total {
		if len(t.tokens.models) > 0 {
			// The models of the calls complete those of the total, unless the
			// agent gives the same model two names.
			consumed = t.tokens.models.best(t.tokens.calls)
			if consumed.exceeds(total.total) {
				consumed = maps.Clone(t.tokens.models)
			}
		} else if consumed.sum().unclassified() > total.unclassified() {
			// The total says more than the calls that name no model.
			consumed = maps.Clone(t.tokens.calls)
		}
		if rest := total.minus(consumed.sum()); rest.total > 0 {
			consumed.add(t.model(t.tokens.selected), rest)
		}
	}
	var all []protocol.TokenUsage
	for _, model := range slices.Sorted(maps.Keys(consumed)) {
		if consumed[model].total > 0 {
			all = append(all, protocol.TokenUsage{Model: model, Counts: consumed[model].categories()})
		}
	}
	return all
}
