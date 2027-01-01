package protocol_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Exact JSON fixtures protect field names and omission rules shared by readers.
func TestRecord_JSON(t *testing.T) {
	started := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	durationMillis := int64(1500)
	cases := []struct {
		name   string
		record protocol.Record
		want   string
	}{
		{
			name: "job header",
			record: protocol.Record{
				Type:     protocol.JobRecord,
				Attempt:  2,
				Started:  started,
				Commands: []string{"go build ./...", "go test ./..."},
			},
			want: `{"type":"job","attempt":2,"started":"2026-03-04T05:06:07Z","commands":["go build ./...","go test ./..."]}`,
		},
		{
			name:   "command start",
			record: protocol.Record{Type: protocol.CommandRecord, Command: 1, At: started},
			want:   `{"type":"command","command":1,"at":"2026-03-04T05:06:07Z"}`,
		},
		{
			name:   "command output",
			record: protocol.Record{Type: protocol.OutputRecord, Command: 1, Stream: protocol.Err, Text: "no such file"},
			want:   `{"type":"output","command":1,"stream":"stderr","text":"no such file"}`,
		},
		{
			name:   "command statistics",
			record: protocol.Record{Type: protocol.CommandStatsRecord, Command: 1, DurationMillis: &durationMillis},
			want:   `{"type":"command stats","command":1,"durationMillis":1500}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := json.Marshal(c.record)
			if err != nil {
				t.Fatalf("marshal record: %v", err)
			}
			if got := string(encoded); got != c.want {
				t.Errorf("JSON = %s, want %s", got, c.want)
			}
		})
	}
}

// An explicit zero duration must remain distinguishable from missing statistics.
func TestRecord_ZeroDurationJSON(t *testing.T) {
	zero := int64(0)
	cases := []struct {
		name           string
		durationMillis *int64
		want           string
	}{
		{name: "zero duration", durationMillis: &zero, want: `{"type":"command stats","durationMillis":0}`},
		{name: "missing duration", want: `{"type":"command stats"}`},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := json.Marshal(protocol.Record{Type: protocol.CommandStatsRecord, DurationMillis: c.durationMillis})
			if err != nil {
				t.Fatalf("marshal record: %v", err)
			}
			if got := string(encoded); got != c.want {
				t.Errorf("JSON = %s, want %s", got, c.want)
			}
		})
	}
}

func TestBatch_JSON(t *testing.T) {
	batch := protocol.Batch{Attempt: 2, Number: 7, Records: []protocol.Record{
		{Type: protocol.OutputRecord, Command: 1, Stream: protocol.Out, Text: "one"},
	}}
	const want = `{"attempt":2,"number":7,"records":[{"type":"output","command":1,"stream":"stdout","text":"one"}]}`

	encoded, err := json.Marshal(batch)

	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}
	if got := string(encoded); got != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

// Missing status must not decode as success.
func TestOutcome_JSON(t *testing.T) {
	passed, failed := 0, 3
	cases := []struct {
		name    string
		outcome protocol.Outcome
		want    string
	}{
		{
			name:    "successful exit",
			outcome: protocol.Outcome{Status: &passed},
			want:    `{"status":0}`,
		},
		{
			name:    "nonzero exit",
			outcome: protocol.Outcome{Status: &failed},
			want:    `{"status":3}`,
		},
		{
			name:    "execution failure",
			outcome: protocol.Outcome{Failed: "pushing the artifact built: refused"},
			want:    `{"failed":"pushing the artifact built: refused"}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := json.Marshal(c.outcome)
			if err != nil {
				t.Fatalf("marshal outcome: %v", err)
			}
			if got := string(encoded); got != c.want {
				t.Errorf("JSON = %s, want %s", got, c.want)
			}
			var decoded protocol.Outcome
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("unmarshal outcome: %v", err)
			}
			if !reflect.DeepEqual(decoded, c.outcome) {
				t.Errorf("decoded outcome = %+v, want %+v", decoded, c.outcome)
			}
		})
	}
}

// Arbitrary usage categories and explicit zero counts survive a round trip.
func TestUsage_JSON(t *testing.T) {
	cases := []struct {
		name  string
		usage protocol.Usage
		want  string
	}{
		{
			name:  "arbitrary categories and zero counts",
			usage: protocol.Usage{Counts: map[string]float64{"seconds": 1.25, "warnings": 0}},
			want:  `{"counts":{"seconds":1.25,"warnings":0}}`,
		},
		{
			name:  "token counts",
			usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "opus", Counts: map[string]int64{"input": 3, "output": 0}}},
			want:  `{"tokens":{"model":"opus","counts":{"input":3,"output":0}}}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := json.Marshal(c.usage)
			if err != nil {
				t.Fatalf("marshal usage: %v", err)
			}
			if got := string(encoded); got != c.want {
				t.Errorf("JSON = %s, want %s", got, c.want)
			}
			var decoded protocol.Usage
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("unmarshal usage: %v", err)
			}
			if !reflect.DeepEqual(decoded, c.usage) {
				t.Errorf("decoded usage = %+v, want %+v", decoded, c.usage)
			}
		})
	}
}

// The manifest wire representation contains only job configuration.
func TestJob_JSON(t *testing.T) {
	began := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	cases := []struct {
		name string
		job  protocol.Job
		want string
	}{
		{
			name: "job commands",
			job: protocol.Job{
				Context:       corpus.JobContext{RunID: "run-one", Languages: corpus.DefaultLanguages()},
				Name:          "build",
				Attempt:       2,
				Started:       began,
				Commands:      []string{"go build ./..."},
				MaxRetryDelay: 5 * time.Minute,
				MaskValues:    []string{"s3cret"},
			},
			want: `{"context":{"runId":"run-one","element":"","workflow":"","languages":{"exchange":"en","documentation":"en","additional":[]},"access":{}},"name":"build","attempt":2,"started":"2026-03-04T05:06:07Z","commands":["go build ./..."],` +
				`"maxRetryDelay":300000000000,"maskValues":["s3cret"]}`,
		},
		{
			name: "empty job",
			job:  protocol.Job{Name: "build", Attempt: 1, Started: began, MaxRetryDelay: time.Minute},
			want: `{"context":{"runId":"","element":"","workflow":"","languages":{"exchange":"","documentation":"","additional":null},"access":{}},"name":"build","attempt":1,"started":"2026-03-04T05:06:07Z","maxRetryDelay":60000000000}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := json.Marshal(c.job)
			if err != nil {
				t.Fatalf("marshal job: %v", err)
			}
			if got := string(encoded); got != c.want {
				t.Errorf("JSON = %s, want %s", got, c.want)
			}

			var read protocol.Job
			if err := json.Unmarshal(encoded, &read); err != nil {
				t.Fatalf("unmarshal job: %v", err)
			}
			if !reflect.DeepEqual(read, c.job) {
				t.Errorf("decoded job = %+v, want %+v", read, c.job)
			}
		})
	}
}

func TestBatchCheck_InvalidRecords(t *testing.T) {
	const commands = 2
	negativeDuration := int64(-1)
	header := protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"one", "two"}}
	output := protocol.Record{Type: protocol.OutputRecord, Command: 1, Stream: protocol.Err, Text: "one"}
	cases := []struct {
		name  string
		batch protocol.Batch
		want  string
	}{
		{
			name:  "missing attempt",
			batch: protocol.Batch{Number: 1, Records: []protocol.Record{header}},
			want:  "batch.attempt must be positive",
		},
		{
			name:  "missing batch number",
			batch: protocol.Batch{Attempt: 1, Records: []protocol.Record{header}},
			want:  "batch.number must be positive",
		},
		{
			name:  "empty batch",
			batch: protocol.Batch{Attempt: 1, Number: 1},
			want:  "must contain at least one record",
		},
		{
			name:  "repeated job header",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{output, header}},
			want:  "allowed only as the first log record",
		},
		{
			name:  "missing job header",
			batch: protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{output}},
			want:  "first log record must be \"job\"",
		},
		{
			name: "negative command index",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.CommandRecord, Command: -1}}},
			want: "index must be in [0, 2)",
		},
		{
			name: "unknown record type",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: "whatever", Command: 0}}},
			want: "field type: want",
		},
		{
			name: "unknown output stream",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.OutputRecord, Command: 0, Stream: "elsewhere"}}},
			want: "field stream: want \"stdout\" or \"stderr\"",
		},
		{
			name: "wrong command count",
			batch: protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{
				{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"one", "two", "three"}}}},
			want: "field commands: expected 2 commands, got 3",
		},
		{
			name: "negative command duration",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.CommandStatsRecord, Command: 0, DurationMillis: &negativeDuration}}},
			want: "field durationMillis: command 0 duration must be nonnegative, got -1ms",
		},
		{
			name: "duplicate command statistics",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.CommandStatsRecord, Command: 0},
				{Type: protocol.CommandStatsRecord, Command: 0}}},
			want: "commands must close once",
		},
		{
			name: "out-of-order command statistics",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.CommandStatsRecord, Command: 1},
				{Type: protocol.CommandStatsRecord, Command: 0}}},
			want: "in execution order",
		},
		{
			name: "attempt mismatch",
			batch: protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{
				{Type: protocol.JobRecord, Attempt: 9999, Commands: []string{"one", "two"}}}},
			want: "attempt must match batch attempt 1, got 9999",
		},
		{
			name: "oversized output record",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.OutputRecord, Command: 0, Stream: protocol.Out,
					Text: strings.Repeat("z", protocol.MaxLineBytes+1)}}},
			want: "field text: exceeds 32768 bytes",
		},
		{
			name: "command index past end",
			batch: protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{
				{Type: protocol.CommandRecord, Command: commands}}},
			want: "index must be in [0, 2)",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.batch.Check(commands)

			if err == nil {
				t.Fatal("invalid batch returned no error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want substring %q", err, c.want)
			}
		})
	}
}

// Exercise every field on a record type that does not permit it.
func TestBatchCheck_UnexpectedFields(t *testing.T) {
	const commands = 2
	began := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	durationMillis := int64(1500)
	cases := []struct {
		name   string
		record protocol.Record
		want   string
	}{
		{"attempt on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Attempt: 2}, "field attempt:"},
		{"started on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Started: began}, "field started:"},
		{"commands on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Commands: []string{"one", "two"}}, "field commands:"},
		{"at on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, At: began}, "field at:"},
		{"duration on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, DurationMillis: &durationMillis}, "field durationMillis:"},
		{"exit code on output", protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, ExitCode: new(int)}, "field exitCode:"},
		{"command on job header", protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"one", "two"}, Command: 1}, "field command:"},
		{"stream on job header", protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"one", "two"}, Stream: protocol.Out}, "field stream:"},
		{"text on job header", protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"one", "two"}, Text: "one"}, "field text:"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Use a valid batch position so only the unexpected field is invalid.
			batch := protocol.Batch{Attempt: 1, Number: 2, Records: []protocol.Record{c.record}}
			if c.record.Type == protocol.JobRecord {
				batch.Number = 1
			}

			err := batch.Check(commands)

			if err == nil {
				t.Fatal("unexpected record field returned no error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want substring %q", err, c.want)
			}
		})
	}
}

// Reject conflicting result fields without echoing the potentially large failure.
func TestOutcomeCheck_ConflictingFieldsHaveBoundedError(t *testing.T) {
	failed := 3
	outcome := protocol.Outcome{Status: &failed, Failed: strings.Repeat("x", protocol.MaxLineBytes)}

	err := outcome.Check()

	if err == nil {
		t.Fatal("conflicting outcome fields returned no error")
	}
	if len(err.Error()) >= len(outcome.Failed) {
		t.Errorf("error length = %d bytes, want less than failure length %d",
			len(err.Error()), len(outcome.Failed))
	}
}

func TestOutcomeCheck_ResultFields(t *testing.T) {
	passed, failed := 0, 3
	cases := []struct {
		name    string
		outcome protocol.Outcome
		want    string
	}{
		{
			name:    "conflicting result fields",
			outcome: protocol.Outcome{Status: &failed, Failed: "the artifact sources: no such scope"},
			want:    "status 3 and 35 failure bytes",
		},
		{
			name:    "missing result fields",
			outcome: protocol.Outcome{},
			want:    "got neither",
		},
		{
			name:    "oversized failure",
			outcome: protocol.Outcome{Failed: strings.Repeat("x", protocol.MaxLineBytes+1)},
			want:    "outcome.failed exceeds",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.outcome.Check()

			if err == nil {
				t.Fatal("invalid outcome returned no error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want substring %q", err, c.want)
			}
		})
	}
	for _, c := range []struct {
		name    string
		outcome protocol.Outcome
	}{
		{"exit status", protocol.Outcome{Status: &passed}},
		{"execution failure", protocol.Outcome{Failed: "the artifact sources: no such scope"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := c.outcome.Check(); err != nil {
				t.Errorf("valid outcome: %v", err)
			}
		})
	}
}

func TestCommandExitCodeEncoding(t *testing.T) {
	zero := 0
	encoded, err := json.Marshal(protocol.Record{Type: protocol.CommandStatsRecord, ExitCode: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"type":"command stats","exitCode":0}` {
		t.Fatalf("record = %s", encoded)
	}
}
