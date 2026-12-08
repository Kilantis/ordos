package protocol

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxLineBytes bounds buffered output when a command does not write a newline.
// Longer lines are split across records; incoming records enforce the same limit.
// The 32 KiB policy balances memory use against splitting long diagnostics and
// must fit within MaxBatchBytes. The opening job record has a separate batch
// size check because it contains all commands rather than one output line.
const MaxLineBytes = 32 << 10

// TruncateDiagnostic limits operator-facing text and adds a truncation notice so a
// shortened diagnostic cannot be mistaken for the complete message.
func TruncateDiagnostic(text string) string {
	// Bound the decoded JSON text, not invalid bytes that JSON would expand
	// into replacement characters after our size check.
	text = strings.ToValidUTF8(text, "\ufffd")
	if len(text) <= MaxLineBytes {
		return text
	}
	notice := fmt.Sprintf(" …truncated (%d B)", len(text)-MaxLineBytes)
	end := MaxLineBytes - len(notice)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + notice
}

// RecordType identifies a log record's schema.
type RecordType string

const (
	// JobRecord is the first and only job header, containing the attempt number,
	// start time and command list so the log can be read independently of the run.
	JobRecord RecordType = "job"
	// CommandRecord opens a command block by index into the header's command list.
	// A block may span multiple batches.
	CommandRecord RecordType = "command"
	// OutputRecord contains a command's output line and its stream.
	OutputRecord RecordType = "output"
	// CommandStatsRecord closes a command block with its duration.
	CommandStatsRecord RecordType = "command stats"
)

// Stream identifies a command's output stream.
type Stream string

const (
	// Out is the standard output of a job's container.
	Out Stream = "stdout"
	// Err is the standard error of a job's container.
	Err Stream = "stderr"
)

// Record is a log entry. Only fields defined for its Type may be populated.
type Record struct {
	// Type identifies the record's schema.
	Type RecordType `json:"type"`

	// Attempt is the one-based attempt number, present only in the job header.
	Attempt int `json:"attempt,omitempty"`
	// Started is the attempt start time, present only in the job header.
	Started time.Time `json:"started,omitzero"`
	// Commands lists the commands in execution order, only in the job header.
	Commands []string `json:"commands,omitempty"`

	// Command is the zero-based index into the job header's Commands.
	Command int `json:"command,omitempty"`
	// At is the command start time, present only in CommandRecord records.
	At time.Time `json:"at,omitzero"`
	// DurationMillis is the command duration, only in CommandStatsRecord.
	// A pointer distinguishes a sub-millisecond duration from missing statistics.
	DurationMillis *int64 `json:"durationMillis,omitempty"`
	// ExitCode is absent if the worker could not obtain a command result.
	ExitCode *int `json:"exitCode,omitempty"`

	// Stream identifies the source of an OutputRecord.
	Stream Stream `json:"stream,omitempty"`
	// Text contains output without its trailing newline, with job values masked.
	// It is present only in OutputRecord records.
	Text string `json:"text,omitempty"`
}

// Check validates an untrusted batch against the record schema and the job's
// known command count. The transport must separately verify that the attempt
// matches the authenticated job; this package has no access to job tokens.
func (batch Batch) Check(commands int) error {
	// Commands finish once and in order within a batch. Output records may
	// repeat when delivery is retried; consumers already handle those repeats.
	lastClosedCommand := -1
	if batch.Attempt < 1 {
		return fmt.Errorf("batch.attempt must be positive, got %d", batch.Attempt)
	}
	// Check the number explicitly so an invalid number reports that field,
	// rather than an unrelated error about the missing opening record.
	if batch.Number < 1 {
		return fmt.Errorf("batch.number must be positive, got %d", batch.Number)
	}
	if len(batch.Records) == 0 {
		return fmt.Errorf("batch %d must contain at least one record", batch.Number)
	}
	for index, record := range batch.Records {
		if err := record.checkShape(commands, batch.Number == 1 && index == 0); err != nil {
			return fmt.Errorf("batch %d record %d: %w", batch.Number, index, err)
		}
		// The transport authenticates the batch's attempt; the header must
		// agree so the log cannot describe a different attempt.
		if record.Type == JobRecord && record.Attempt != batch.Attempt {
			return fmt.Errorf("batch %d record %d: attempt must match batch attempt %d, got %d",
				batch.Number, index, batch.Attempt, record.Attempt)
		}
		if record.Type != CommandStatsRecord {
			continue
		}
		if record.Command <= lastClosedCommand {
			return fmt.Errorf("batch %d record %d: commands must close once in execution order, got command %d after %d",
				batch.Number, index, record.Command, lastClosedCommand)
		}
		lastClosedCommand = record.Command
	}
	return nil
}

// checkShape validates a record's fields, command index and size. opens marks
// the first record of the first batch, the only position allowed for a job
// header. Its command count is checked against the host's count, not the job's
// claim. Incoming records use the same size bounds as worker-generated records.
func (r Record) checkShape(commands int, opens bool) error {
	switch r.Type {
	case JobRecord:
		if !opens {
			return fmt.Errorf("field type: %q is allowed only as the first log record", JobRecord)
		}
	case CommandRecord, OutputRecord, CommandStatsRecord:
		if opens {
			return fmt.Errorf("field type: first log record must be %q, got %q", JobRecord, r.Type)
		}
	default:
		return fmt.Errorf("field type: want %q, %q, %q or %q, got %q", JobRecord, CommandRecord, OutputRecord, CommandStatsRecord, r.Type)
	}
	if err := r.checkAllowedFields(); err != nil {
		return err
	}
	if r.Type == JobRecord {
		if len(r.Commands) != commands {
			return fmt.Errorf("field commands: expected %d commands, got %d", commands, len(r.Commands))
		}
		if size := RecordTextBytes(r); size > MaxBatchBytes {
			return fmt.Errorf("field commands: total size exceeds %d bytes, got %d",
				MaxBatchBytes, size)
		}
		return nil
	}
	if r.Command < 0 || r.Command >= commands {
		return fmt.Errorf("field command: index must be in [0, %d), got %d", commands, r.Command)
	}
	if r.Type == OutputRecord && r.Stream != Out && r.Stream != Err {
		return fmt.Errorf("field stream: want %q or %q, got %q", Out, Err, r.Stream)
	}
	if len(r.Text) > MaxLineBytes {
		return fmt.Errorf("field text: exceeds %d bytes, got %d", MaxLineBytes, len(r.Text))
	}
	if r.DurationMillis != nil && *r.DurationMillis < 0 {
		return fmt.Errorf("field durationMillis: command %d duration must be nonnegative, got %dms", r.Command, *r.DurationMillis)
	}
	return nil
}

// checkAllowedFields rejects fields not defined for the record type. Add each
// new Record field to this table, otherwise it would be accepted on every type.
// Zero values count as absent, matching their omission in the JSON encoding.
func (r Record) checkAllowedFields() error {
	for _, rule := range []struct {
		field        string
		present      bool
		allowedTypes []RecordType
		description  string
	}{
		{"attempt", r.Attempt != 0, []RecordType{JobRecord}, "job headers"},
		{"started", !r.Started.IsZero(), []RecordType{JobRecord}, "job headers"},
		{"commands", len(r.Commands) != 0, []RecordType{JobRecord}, "job headers"},
		{"command", r.Command != 0, []RecordType{CommandRecord, OutputRecord, CommandStatsRecord}, "command, output or command stats records"},
		{"at", !r.At.IsZero(), []RecordType{CommandRecord}, "command records"},
		{"exitCode", r.ExitCode != nil, []RecordType{CommandStatsRecord}, "command stats records"},
		{"durationMillis", r.DurationMillis != nil, []RecordType{CommandStatsRecord}, "command stats records"},
		{"stream", r.Stream != "", []RecordType{OutputRecord}, "output records"},
		{"text", r.Text != "", []RecordType{OutputRecord}, "output records"},
	} {
		if rule.present && !slices.Contains(rule.allowedTypes, r.Type) {
			return fmt.Errorf("field %s: allowed only on %s, not %q", rule.field, rule.description, r.Type)
		}
	}
	return nil
}

// MaxBatchBytes is the batch text threshold and maximum text size of a single
// record. Batches include the record that crosses the threshold, so their text
// can approach twice this size. JSON escaping can expand bytes sixfold; the
// 32 KiB threshold leaves room for that expansion within the 1 MiB request limit.
// The job header must also fit because records are never split across batches.
const MaxBatchBytes = 32 << 10

// RecordTextBytes counts text bytes for batching, excluding JSON encoding overhead.
func RecordTextBytes(record Record) int {
	textBytes := len(record.Text)
	for _, command := range record.Commands {
		textBytes += len(command)
	}
	return textBytes
}
