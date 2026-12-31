package acp

import (
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// used leaves out the categories that are zero, except the input and the output.
func used(model string, input, cached, output, unclassified int64) protocol.TokenUsage {
	counts := map[string]int64{"input": input, "output": output}
	if cached > 0 {
		counts["cached-input"] = cached
	}
	if unclassified > 0 {
		counts["unclassified"] = unclassified
	}
	return protocol.TokenUsage{Model: model, Counts: counts}
}

func TestTurn_AsksForTokens(t *testing.T) {
	for _, asked := range []bool{false, true} {
		var first string
		Start(Options{Tokens: asked, Send: func(line []byte) { first = string(line) }, Mask: func(text string) string { return text }, Message: func(conversations.Message) {}})
		want := `"clientCapabilities":{}`
		if asked {
			want = `"clientCapabilities":{"session":{"tokenUsage":{}}}`
		}
		if !strings.Contains(first, want) {
			t.Errorf("tokens %t: %s misses %s", asked, first, want)
		}
	}
}

func TestTurn_Tokens(t *testing.T) {
	const (
		call  = `{"sessionUpdate":"token_usage","model":"big","usage":{"totalTokens":110,"inputTokens":100,"outputTokens":10,"cachedReadTokens":60}}`
		plain = `{"sessionUpdate":"token_usage","usage":{"totalTokens":5,"inputTokens":4,"outputTokens":1,"cachedReadTokens":0}}`
		total = `{"sessionUpdate":"usage_update","used":1,"size":2,"cumulativeUsage":{"totalTokens":330,"inputTokens":300,"outputTokens":30,"cachedReadTokens":180,"models":[
			{"model":"big","usage":{"totalTokens":220,"inputTokens":200,"outputTokens":20,"cachedReadTokens":120}},
			{"model":"small","usage":{"totalTokens":88,"inputTokens":80,"outputTokens":8,"cachedReadTokens":50}}]}}`
		noTotal = `{"sessionUpdate":"usage_update","used":1,"size":2}`
	)
	one := func(usage string) string {
		return `{"sessionUpdate":"token_usage","model":"big","usage":` + usage + `}`
	}
	sum := func(usage string) string {
		return `{"sessionUpdate":"usage_update","used":1,"size":2,"cumulativeUsage":` + usage + `}`
	}
	split := []protocol.TokenUsage{used("big", 200, 120, 20, 0), used("selected", 20, 10, 2, 0), used("small", 80, 50, 8, 0)}
	for name, test := range map[string]struct {
		updates []string
		want    []protocol.TokenUsage
	}{
		"overflowing call":                 {[]string{call, one(`{"totalTokens":9223372036854775807}`)}, []protocol.TokenUsage{used("big", 100, 60, 10, 0)}},
		"oversized model breakdown":        {[]string{sum(`{"totalTokens":5,"inputTokens":4,"outputTokens":1,"models":[{"model":"big","usage":{"totalTokens":8}}]}`)}, []protocol.TokenUsage{used("selected", 4, 0, 1, 0)}},
		"invalid update after valid total": {[]string{total, sum(`{"totalTokens":-1}`)}, split},
		"nothing":                          {[]string{noTotal}, nil},
		"calls":                            {[]string{call, call}, []protocol.TokenUsage{used("big", 200, 120, 20, 0)}},
		"call, no model":                   {[]string{plain}, []protocol.TokenUsage{used("selected", 4, 0, 1, 0)}},
		"another model selected": {[]string{
			`{"sessionUpdate":"config_option_update","configOptions":[{"category":"mode","currentValue":"plan"},{"category":"model","currentValue":"other"}]}`, plain,
		}, []protocol.TokenUsage{used("other", 4, 0, 1, 0)}},
		"total includes the calls":  {[]string{call, total, call}, split},
		"total behind the calls":    {[]string{total, call, call, call, call}, []protocol.TokenUsage{used("big", 400, 240, 40, 0)}},
		"total without models":      {[]string{call, sum(`{"totalTokens":110,"inputTokens":100,"outputTokens":10,"cachedReadTokens":60}`)}, []protocol.TokenUsage{used("big", 100, 60, 10, 0)}},
		"more than the calls":       {[]string{call, sum(`{"totalTokens":165,"inputTokens":150,"outputTokens":15,"cachedReadTokens":80}`)}, []protocol.TokenUsage{used("big", 100, 60, 10, 0), used("selected", 50, 20, 5, 0)}},
		"total left as it is":       {[]string{total, noTotal}, split},
		"cleared total":             {[]string{total, sum(`null`)}, nil},
		"input from the total":      {[]string{one(`{"totalTokens":7,"outputTokens":2,"cachedReadTokens":3}`)}, []protocol.TokenUsage{used("big", 5, 3, 2, 0)}},
		"only a total":              {[]string{one(`{"totalTokens":7}`), one(`{"totalTokens":5,"inputTokens":4,"outputTokens":1}`)}, []protocol.TokenUsage{used("big", 4, 0, 1, 7)}},
		"only a total, with models": {[]string{sum(`{"totalTokens":9,"models":[{"model":"big","usage":{"totalTokens":5,"inputTokens":4,"outputTokens":1}}]}`)}, []protocol.TokenUsage{used("big", 4, 0, 1, 0), used("selected", 0, 0, 0, 4)}},
		"split total, plain calls":  {[]string{one(`{"totalTokens":100}`), sum(`{"totalTokens":150,"inputTokens":120,"outputTokens":30}`)}, []protocol.TokenUsage{used("big", 0, 0, 0, 100), used("selected", 0, 0, 0, 50)}},
		"same total, more precise":  {[]string{`{"sessionUpdate":"token_usage","usage":{"totalTokens":100}}`, sum(`{"totalTokens":100,"inputTokens":80,"outputTokens":20,"models":[{"model":"small","usage":{"totalTokens":100,"inputTokens":80,"outputTokens":20}}]}`)}, []protocol.TokenUsage{used("small", 80, 0, 20, 0)}},
		"same model, more precise":  {[]string{one(`{"totalTokens":100}`), sum(`{"totalTokens":100,"models":[{"model":"big","usage":{"totalTokens":100,"inputTokens":80,"outputTokens":20}}]}`)}, []protocol.TokenUsage{used("big", 80, 0, 20, 0)}},
		"models of the calls too":   {[]string{call, sum(`{"totalTokens":160,"inputTokens":140,"outputTokens":20,"models":[{"model":"small","usage":{"totalTokens":50,"inputTokens":40,"outputTokens":10}}]}`)}, []protocol.TokenUsage{used("big", 100, 60, 10, 0), used("small", 40, 0, 10, 0)}},
		"same total, less precise":  {[]string{plain, sum(`{"totalTokens":5}`)}, []protocol.TokenUsage{used("selected", 4, 0, 1, 0)}},
		"plain calls, split total":  {[]string{`{"sessionUpdate":"token_usage","usage":{"totalTokens":100}}`, sum(`{"totalTokens":100,"inputTokens":80,"outputTokens":20}`)}, []protocol.TokenUsage{used("selected", 80, 0, 20, 0)}},
		"combined names overflow":   {[]string{call, sum(`{"totalTokens":9223372036854775807,"models":[{"model":"alias","usage":{"totalTokens":9223372036854775807}}]}`)}, []protocol.TokenUsage{used("alias", 0, 0, 0, 9223372036854775807)}},
		"a model with two names":    {[]string{call, sum(`{"totalTokens":110,"inputTokens":100,"outputTokens":10,"models":[{"model":"big-2026","usage":{"totalTokens":110,"inputTokens":100,"outputTokens":10}}]}`)}, []protocol.TokenUsage{used("big-2026", 100, 0, 10, 0)}},
		"written to the cache": {[]string{one(`{"totalTokens":110,"inputTokens":100,"outputTokens":10,"cachedReadTokens":60,"cachedWriteTokens":30}`), sum(`{"totalTokens":220,"inputTokens":200,"outputTokens":20,"cachedReadTokens":120,"cachedWriteTokens":60}`)}, []protocol.TokenUsage{
			{Model: "big", Counts: map[string]int64{"input": 70, "cached-input": 60, "cache-write": 30, "output": 10}},
			{Model: "selected", Counts: map[string]int64{"input": 70, "cached-input": 60, "cache-write": 30, "output": 10}}}},
		"more cached than the input": {[]string{one(`{"totalTokens":110,"inputTokens":100,"outputTokens":10,"cachedReadTokens":60,"cachedWriteTokens":50}`)}, nil},
		"cached outside the input":   {[]string{one(`{"totalTokens":7,"inputTokens":5,"outputTokens":2,"cachedReadTokens":9}`)}, nil},
		"negative":                   {[]string{one(`{"totalTokens":7,"inputTokens":9,"outputTokens":-2}`), one(`{"totalTokens":7,"inputTokens":9}`)}, nil},
		"contradictory total":        {[]string{one(`{"totalTokens":99,"inputTokens":5,"outputTokens":2}`)}, nil},
		"no total":                   {[]string{one(`{"inputTokens":5,"outputTokens":2}`)}, nil},
		"not numbers":                {[]string{one(`{"totalTokens":"7"}`), sum(`[]`)}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := play(t)
			p.receive(`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{"sessionId":"s","configOptions":[{"id":"m","category":"model","currentValue":"selected"}]}}`)
			p.updates(test.updates...)
			if got := p.Tokens(); !reflect.DeepEqual(got, test.want) {
				t.Errorf("tokens = %v, want %v", got, test.want)
			}
		})
	}
}

func TestTurn_CountsTheCallsOfSubagents(t *testing.T) {
	p := play(t)
	p.receive(`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{"sessionId":"s","configOptions":[{"category":"model","currentValue":"selected"}]}}`,
		`{"method":"session/update","params":{"sessionId":"child","update":{"sessionUpdate":"token_usage","usage":{"totalTokens":5,"inputTokens":4,"outputTokens":1}}}}`,
		`{"method":"session/update","params":{"sessionId":"child","update":{"sessionUpdate":"token_usage","model":"small","usage":{"totalTokens":5,"inputTokens":4,"outputTokens":1}}}}`,
		`{"method":"session/update","params":{"sessionId":"child","update":{"sessionUpdate":"usage_update","used":1,"size":2,"cumulativeUsage":{"totalTokens":50,"inputTokens":40,"outputTokens":10}}}}`)
	want := []protocol.TokenUsage{used("small", 4, 0, 1, 0), used(UnknownModel, 4, 0, 1, 0)}
	if got := p.Tokens(); !reflect.DeepEqual(got, want) {
		t.Errorf("tokens = %v, want %v", got, want)
	}
	p.updates(`{"sessionUpdate":"usage_update","used":1,"size":2,"cumulativeUsage":{"totalTokens":10}}`)
	if got := p.Tokens(); !reflect.DeepEqual(got, want) {
		t.Errorf("with a total, tokens = %v, want %v", got, want)
	}
}

func TestTurn_ModelNames(t *testing.T) {
	p := open(t)
	long := strings.Repeat("m", protocol.MaxModelBytes+1)
	for given, want := range map[string]string{"": UnknownModel, " a\nb ": "a b", secret + "-model": "***-model", long: UnknownModel} {
		if got := p.model(given); got != want {
			t.Errorf("model(%q) = %q, want %q", given, got, want)
		}
	}
}
