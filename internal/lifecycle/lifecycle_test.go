package lifecycle

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRulesAreReadStrictly(t *testing.T) {
	const written = `[{"kind":"runs","elementClosedFor":"12h","runEndedFor":"30d"},{"kind":"files","sizeOver":"5GiB"},{"kind":"scratch","runEndedFor":"0s"}]`
	var rules Rules
	if err := json.Unmarshal([]byte(written), &rules); err != nil {
		t.Fatal(err)
	}
	want := Rules{{Kind: Runs, ElementClosedFor: new(Age(12 * time.Hour)), RunEndedFor: new(30 * day)}, {Kind: Files, SizeOver: new(Size(5 << 30))}, {Kind: Scratch, RunEndedFor: new(Age(0))}}
	if !reflect.DeepEqual(rules, want) {
		t.Fatalf("rules = %+v", rules)
	}
	if err := rules.Check(); err != nil {
		t.Fatal(err)
	}
	if again, err := json.Marshal(rules); err != nil || string(again) != written {
		t.Fatalf("written back as %s, %v", again, err)
	}
	// A list replaces the one in use, with no condition left from it.
	if err := json.Unmarshal([]byte(`[{"kind":"runs","runEndedFor":"1d"}]`), &rules); err != nil || len(rules) != 1 || rules[0].ElementClosedFor != nil {
		t.Fatalf("replaced by %+v, %v", rules, err)
	}
	for _, refused := range []string{
		`[{"kind":"runs","runEndedFor":"365d","runEndedFor":"0s"}]`,
		`[{"kind":"runs","runEndedFor":"365d","RunEndedFor":"0s"}]`,
		`[{"kind":"scratch","kind":"runs","runEndedFor":"0s"}]`,
		`[{"kind":"runs","runEndedFor":"30d","elementClosed":"1d"}]`, // Misspelled.
		`[{"kind":"runs","runEndedFor":"30"}]`, `[{"kind":"runs","runEndedFor":"-1d"}]`, `[{"kind":"runs","runEndedFor":"1h30m"}]`,
		`[{"kind":"runs","runEndedFor":"36501d"}]`, `[{"kind":"runs","runEndedFor":"999999999999999999d"}]`, `[{"kind":"runs","runEndedFor":30}]`,
		`[{"kind":"files","sizeOver":"5GB"}]`, `[{"kind":"files","sizeOver":"1025TiB"}]`,
	} {
		if err := json.Unmarshal([]byte(refused), &rules); err == nil {
			t.Errorf("%s was accepted as %+v", refused, rules)
		}
	}
}

func TestRulesAcceptTheConditionsOfTheirKind(t *testing.T) {
	age, size := new(day), new(Size(1))
	for name, tc := range map[string]struct {
		rule    Rule
		refusal string
	}{
		"unknown kind":           {Rule{Kind: "workflows", RunEndedFor: age}, `"workflows" is unknown`},
		"no condition":           {Rule{Kind: Runs}, "needs a condition: runEndedFor, elementOlderThan, elementClosedFor"},
		"foreign condition":      {Rule{Kind: Memory, EntryUnchangedFor: age, ElementClosedFor: age}, "accepts entryUnchangedFor, sizeOver, not elementClosedFor"},
		"unchanged for no time":  {Rule{Kind: Knowledge, EntryUnchangedFor: new(Age(0))}, "longer than zero"},
		"older than no time":     {Rule{Kind: Context, ElementOlderThan: new(Age(0))}, "longer than zero"},
		"closed a moment ago":    {Rule{Kind: Context, ElementClosedFor: new(Age(0))}, ""},
		"all scratch conditions": {Rule{Kind: Scratch, RunEndedFor: age, ElementOlderThan: age, ElementClosedFor: age, SizeOver: size}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := Rules{tc.rule}.Check()
			if tc.refusal == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.refusal) || !strings.Contains(err.Error(), "rules[0]") {
				t.Fatalf("err = %v", err)
			}
		})
	}
	rules := make(Rules, maxRules+1)
	for i := range rules {
		rules[i] = Rule{Kind: Runs, RunEndedFor: age}
	}
	if err := rules[:maxRules].Check(); err != nil {
		t.Errorf("%d rules: %v", maxRules, err)
	}
	if err := rules.Check(); !errors.Is(err, ErrInvalid) {
		t.Errorf("%d rules: %v", maxRules+1, err)
	}
}

func TestAmountsAreWrittenInTheirLargestUnit(t *testing.T) {
	for want, age := range map[string]Age{"0s": 0, "90s": 90 * Age(time.Second), "2m": 2 * Age(time.Minute), "36h": 36 * Age(time.Hour), "365d": 365 * day} {
		if got := age.String(); got != want {
			t.Errorf("age %s written %s", want, got)
		}
	}
	for want, size := range map[string]Size{"0B": 0, "1025B": 1025, "5GiB": 5 << 30, "1536MiB": 3 << 29, "1024TiB": maxSize} {
		var read Size
		if err := read.UnmarshalText([]byte(want)); size.String() != want || err != nil || read != size {
			t.Errorf("size %s written %s and read %d, %v", want, size, read, err)
		}
	}
}

func TestDefaultsAreValid(t *testing.T) {
	defaults := Defaults()
	if err := defaults.Check(); err != nil {
		t.Fatal(err)
	}
	changed := defaults.Clone()
	changed.Rules[0].Kind = Runs
	*changed.Rules[0].ElementClosedFor = 0
	if defaults.Rules[0].Kind != Context || *defaults.Rules[0].ElementClosedFor != 30*day {
		t.Error("a clone shares its rules")
	}
}
