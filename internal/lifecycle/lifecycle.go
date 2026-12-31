// Package lifecycle holds the rules that delete what a project no longer
// needs, and finds what they match.
package lifecycle

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var ErrInvalid = errors.New("invalid lifecycle")

// Kind is what a rule deletes.
type Kind string

const (
	// Context is what the runs of an element left to it: its versions of
	// memories and files, and the outputs of its finished runs.
	Context Kind = "context"
	// Memory, Knowledge and Files are global entries and files.
	Memory    Kind = "memory"
	Knowledge Kind = "knowledge"
	Files     Kind = "files"
	// Scratch is the scratch files of one run.
	Scratch Kind = "scratch"
	// Runs and Trials are runs with all that belongs to them.
	Runs   Kind = "runs"
	Trials Kind = "trials"
	// Logs are the logs of the jobs of one run.
	Logs Kind = "logs"
	// Conversations are those that have ended.
	Conversations Kind = "conversations"
	// Unretained is what the jobs of one run sent without the right to keep it.
	Unretained Kind = "unretained"
	Audit      Kind = "audit"
)

// conditions lists what each kind can be selected on.
var conditions = map[Kind][]string{
	Context:       {elementOlderThan, elementClosedFor},
	Memory:        {entryUnchangedFor, sizeOver},
	Knowledge:     {entryUnchangedFor, sizeOver},
	Files:         {entryUnchangedFor, sizeOver},
	Scratch:       {runEndedFor, elementOlderThan, elementClosedFor, sizeOver},
	Runs:          {runEndedFor, elementOlderThan, elementClosedFor},
	Trials:        {runEndedFor},
	Logs:          {runEndedFor, elementOlderThan, elementClosedFor},
	Conversations: {entryUnchangedFor, elementOlderThan, elementClosedFor, sizeOver},
	Unretained:    {runEndedFor, elementOlderThan, elementClosedFor},
	Audit:         {entryUnchangedFor},
}

const (
	elementOlderThan  = "elementOlderThan"
	elementClosedFor  = "elementClosedFor"
	entryUnchangedFor = "entryUnchangedFor"
	runEndedFor       = "runEndedFor"
	sizeOver          = "sizeOver"
)

// Rule deletes the items of a kind that meet all its conditions.
type Rule struct {
	Kind              Kind  `json:"kind" enum:"context,memory,knowledge,files,scratch,runs,trials,logs,conversations,unretained,audit"`
	ElementOlderThan  *Age  `json:"elementOlderThan,omitempty" doc:"Time since ordos has known the element."`
	ElementClosedFor  *Age  `json:"elementClosedFor,omitempty" doc:"Time since the element was closed. An open element does not match."`
	EntryUnchangedFor *Age  `json:"entryUnchangedFor,omitempty" doc:"Time since the entry, the file or the record was last written, or since the last message of the conversation."`
	RunEndedFor       *Age  `json:"runEndedFor,omitempty" doc:"Time since the run ended."`
	SizeOver          *Size `json:"sizeOver,omitempty" doc:"Size of the content: of the entry with its files, of the file, of the conversation, or of all the scratch files of the run."`
}

func (r Rule) given() []string {
	var names []string
	for _, one := range []struct {
		name  string
		given bool
	}{
		{elementOlderThan, r.ElementOlderThan != nil}, {elementClosedFor, r.ElementClosedFor != nil},
		{entryUnchangedFor, r.EntryUnchangedFor != nil}, {runEndedFor, r.RunEndedFor != nil}, {sizeOver, r.SizeOver != nil},
	} {
		if one.given {
			names = append(names, one.name)
		}
	}
	return names
}

func (r Rule) check() error {
	accepted, known := conditions[r.Kind]
	if !known {
		return fmt.Errorf("the kind %q is unknown", r.Kind)
	}
	given := r.given()
	if len(given) == 0 {
		return fmt.Errorf("a rule on %s needs a condition: %s", r.Kind, strings.Join(accepted, ", "))
	}
	for _, name := range given {
		if !slices.Contains(accepted, name) {
			return fmt.Errorf("a rule on %s accepts %s, not %s", r.Kind, strings.Join(accepted, ", "), name)
		}
	}
	// Zero would delete an entry as soon as it is written.
	if r.ElementOlderThan != nil && *r.ElementOlderThan == 0 || r.EntryUnchangedFor != nil && *r.EntryUnchangedFor == 0 {
		return errors.New("elementOlderThan and entryUnchangedFor must be longer than zero")
	}
	return nil
}

// Rules are read as a whole: a list replaces the one it is read into.
type Rules []Rule

func (r *Rules) UnmarshalJSON(data []byte) error {
	// A misspelled condition must not leave a rule that deletes more.
	// Decoding into a slice in use would keep the conditions a rule omits.
	var fresh []Rule
	if err := jsonv2.Unmarshal(data, &fresh, jsonv2.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*r = fresh
	return nil
}

func (r Rules) MarshalJSON() ([]byte, error) {
	return json.Marshal(append([]Rule{}, r...))
}

const maxRules = 100

func (r Rules) Check() error {
	if len(r) > maxRules {
		return fmt.Errorf("%w: at most %d rules", ErrInvalid, maxRules)
	}
	for at, rule := range r {
		if err := rule.check(); err != nil {
			return fmt.Errorf("%w: rules[%d]: %v", ErrInvalid, at, err)
		}
	}
	return nil
}

// Limits bound what is kept at once.
type Limits struct {
	Memory        EntryLimit        `json:"memory"`
	Knowledge     EntryLimit        `json:"knowledge"`
	Scratch       ScratchLimit      `json:"scratch"`
	Conversations ConversationLimit `json:"conversations"`
}

type EntryLimit struct {
	EntryKiB int `json:"entryKiB" minimum:"1" maximum:"65536" doc:"Maximum size of an entry's content, in KiB."`
}

type ScratchLimit struct {
	RunGiB int `json:"runGiB" minimum:"1" maximum:"1048576" doc:"Maximum size of all the scratch files of a run, in GiB."`
}

type ConversationLimit struct {
	ConversationMiB int `json:"conversationMiB" minimum:"1" maximum:"64" doc:"Maximum size of a conversation, in MiB. What an agent says beyond it is left out."`
}

const (
	// maxEntryKiB bounds what one request holds in memory.
	maxEntryKiB = 64 << 10
	maxRunGiB   = 1 << 20
	// maxConversationMiB bounds what an upload holds in memory.
	maxConversationMiB = 64
)

func (l Limits) check() error {
	for _, field := range []struct {
		name           string
		value, maximum int
	}{{"memory.entryKiB", l.Memory.EntryKiB, maxEntryKiB}, {"knowledge.entryKiB", l.Knowledge.EntryKiB, maxEntryKiB}, {"scratch.runGiB", l.Scratch.RunGiB, maxRunGiB}, {"conversations.conversationMiB", l.Conversations.ConversationMiB, maxConversationMiB}} {
		if field.value < 1 || field.value > field.maximum {
			return fmt.Errorf("%w: limits.%s must be between 1 and %d", ErrInvalid, field.name, field.maximum)
		}
	}
	return nil
}

type Settings struct {
	Rules  Rules  `json:"rules" maxItems:"100" doc:"What ordos deletes. An item that no rule matches is kept. Times are whole numbers of days, hours, minutes or seconds, such as 30d or 12h, and sizes are such as 500MiB or 5GiB."`
	Limits Limits `json:"limits"`
}

const day = Age(24 * time.Hour)

func Defaults() Settings {
	return Settings{
		Rules: Rules{
			{Kind: Context, ElementClosedFor: new(30 * day)},
			{Kind: Scratch, RunEndedFor: new(Age(0))},
			{Kind: Trials, RunEndedFor: new(30 * day)},
			{Kind: Unretained, RunEndedFor: new(30 * day)},
			{Kind: Audit, EntryUnchangedFor: new(365 * day)},
		},
		Limits: Limits{Memory: EntryLimit{EntryKiB: 64}, Knowledge: EntryLimit{EntryKiB: 1024}, Scratch: ScratchLimit{RunGiB: 10}, Conversations: ConversationLimit{ConversationMiB: 16}},
	}
}

func (s Settings) Check() error {
	if err := s.Rules.Check(); err != nil {
		return err
	}
	return s.Limits.check()
}

func copyValue[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}

// Clone copies the conditions too, so edits cannot change the active rules.
func (rules Rules) Clone() Rules {
	result := slices.Clone(rules)
	for i := range result {
		r := &result[i]
		r.ElementOlderThan = copyValue(r.ElementOlderThan)
		r.ElementClosedFor = copyValue(r.ElementClosedFor)
		r.EntryUnchangedFor = copyValue(r.EntryUnchangedFor)
		r.RunEndedFor = copyValue(r.RunEndedFor)
		r.SizeOver = copyValue(r.SizeOver)
	}
	return result
}

func (s Settings) Clone() Settings {
	s.Rules = s.Rules.Clone()
	return s
}

// Age is a time written as a whole number of days, hours, minutes or seconds,
// such as 30d.
type Age time.Duration

var ages = []struct {
	unit   string
	length Age
}{{"d", day}, {"h", Age(time.Hour)}, {"m", Age(time.Minute)}, {"s", Age(time.Second)}}

var amount = regexp.MustCompile(`^([0-9]{1,18})([A-Za-z]+)$`)

func (a Age) String() string {
	for _, one := range ages {
		if a != 0 && a%one.length == 0 {
			return strconv.FormatInt(int64(a/one.length), 10) + one.unit
		}
	}
	return "0s"
}

func (a Age) MarshalText() ([]byte, error) { return []byte(a.String()), nil }

func (a *Age) UnmarshalText(text []byte) error {
	if parts := amount.FindSubmatch(text); parts != nil {
		count, err := strconv.ParseInt(string(parts[1]), 10, 64)
		for _, one := range ages {
			if err == nil && one.unit == string(parts[2]) && count <= int64(maxAge/one.length) {
				*a = Age(count) * one.length
				return nil
			}
		}
	}
	return fmt.Errorf("want a time such as 30d, 12h or 45m, of at most 100 years, got %q", text)
}

const maxAge = 36500 * day

// Size is a number of bytes written with its unit, such as 5GiB.
type Size int64

var sizes = []struct {
	unit  string
	bytes Size
}{{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}}

func (s Size) String() string {
	for _, one := range sizes {
		if s != 0 && s%one.bytes == 0 {
			return strconv.FormatInt(int64(s/one.bytes), 10) + one.unit
		}
	}
	return "0B"
}

func (s Size) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

func (s *Size) UnmarshalText(text []byte) error {
	if parts := amount.FindSubmatch(text); parts != nil {
		count, err := strconv.ParseInt(string(parts[1]), 10, 64)
		for _, one := range sizes {
			if err == nil && one.unit == string(parts[2]) && count <= int64(maxSize/one.bytes) {
				*s = Size(count) * one.bytes
				return nil
			}
		}
	}
	return fmt.Errorf("want a size such as 500MiB or 5GiB, of at most 1024TiB, got %q", text)
}

const maxSize Size = 1 << 50
