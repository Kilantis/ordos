//go:build integration

package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// startedAt is the fixed attempt timestamp supplied to test jobs.
var startedAt = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// testHost records batches and outcomes and injects host failures.
// Log and ReportOutcome reject cancelled contexts to exercise shutdown reporting.
type testHost struct {
	mu       sync.Mutex
	batches  []protocol.Batch
	accepted []protocol.Batch
	outcomes []protocol.Outcome
	// conversation holds the batches of agents. conversationFailure, when set,
	// says what answers each one.
	conversation        []conversations.Batch
	conversationFailure func() error
	// usage holds the reports received. usageFailure, when set, says what answers
	// each one.
	usage        []protocol.UsageReport
	usageFailure func() error
	// resources are the archives successive calls answer.
	resources [][]byte
	// batchesBeforeOutcome checks outcome ordering relative to log delivery.
	batchesBeforeOutcome int
	// Log returns logErr after failLogAfter successful calls.
	logErr       error
	failLogAfter int
	// The outage starts with the first Log or ReportOutcome call.
	outageDuration time.Duration
	outageStarted  time.Time
	recoveredAt    time.Time
}

func (h *testHost) Resources(context.Context) (io.ReadCloser, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.resources) == 0 {
		return nil, errors.New("the archive is unavailable")
	}
	archive := h.resources[0]
	h.resources = h.resources[1:]
	return io.NopCloser(bytes.NewReader(archive)), nil
}

func (h *testHost) Converse(ctx context.Context, batch conversations.Batch) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conversationFailure != nil {
		if err := h.conversationFailure(); err != nil {
			return err
		}
	}
	h.conversation = append(h.conversation, batch)
	return ctx.Err()
}

func (h *testHost) ReportUsage(ctx context.Context, report protocol.UsageReport) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.usage = append(h.usage, report)
	if h.usageFailure != nil {
		return h.usageFailure()
	}
	return nil
}

// ReportOutcome records the outcome and the number of preceding log requests.
func (h *testHost) ReportOutcome(ctx context.Context, result protocol.Outcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.outageError(); err != nil {
		return err
	}
	h.outcomes = append(h.outcomes, result)
	h.batchesBeforeOutcome = len(h.batches)
	return nil
}

// outcome requires exactly one reported outcome and returns it.
func outcome(t *testing.T, h *testHost) protocol.Outcome {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.outcomes) != 1 {
		t.Fatalf("reported outcomes = %d, want 1", len(h.outcomes))
	}
	return h.outcomes[0]
}

// commandStatus requires a command status rather than an execution failure.
func commandStatus(t *testing.T, h *testHost) int {
	t.Helper()
	result := outcome(t, h)
	if result.Status == nil {
		t.Fatalf("outcome has failure %q but no command status", result.Failed)
	}
	return *result.Status
}

// outageError injects the configured outage. The caller must hold mu.
func (h *testHost) outageError() error {
	if h.outageDuration <= 0 {
		return nil
	}
	if h.outageStarted.IsZero() {
		h.outageStarted = time.Now()
	}
	if time.Since(h.outageStarted) < h.outageDuration {
		return errors.New("dial tcp: connect: connection refused")
	}
	if h.recoveredAt.IsZero() {
		h.recoveredAt = time.Now()
	}
	return nil
}

func (h *testHost) Log(ctx context.Context, batch protocol.Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.outageError(); err != nil {
		return err
	}
	h.batches = append(h.batches, batch)
	if h.logErr != nil && len(h.batches) > h.failLogAfter {
		return h.logErr
	}
	h.accepted = append(h.accepted, batch)
	return nil
}

// records returns accepted records in delivery order.
func (h *testHost) records() []protocol.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var records []protocol.Record
	for _, batch := range h.accepted {
		records = append(records, batch.Records...)
	}
	return records
}

// logRequests returns requests, including rejected batches.
func (h *testHost) logRequests() []protocol.Batch {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.batches)
}

// recordSummary renders records without timing fields for readable assertions.
func recordSummary(records []protocol.Record) []string {
	lines := make([]string, 0, len(records))
	for _, record := range records {
		switch record.Type {
		case protocol.JobRecord:
			lines = append(lines, fmt.Sprintf("job attempt %d: %s", record.Attempt, strings.Join(record.Commands, " ; ")))
		case protocol.CommandRecord:
			lines = append(lines, fmt.Sprintf("command %d", record.Command))
		case protocol.OutputRecord:
			lines = append(lines, fmt.Sprintf("%s %d: %s", record.Stream, record.Command, record.Text))
		case protocol.CommandStatsRecord:
			lines = append(lines, fmt.Sprintf("command stats %d", record.Command))
		default:
			lines = append(lines, fmt.Sprintf("unknown record type %q: %+v", record.Type, record))
		}
	}
	return lines
}

// testRetryCap stays above simulated outages so most tests do not hit the cap.
const testRetryCap = time.Minute

// testJob creates a job with discarded container output and standard test metadata.
func testJob(commands ...string) job {
	return job{Job: protocol.Job{Name: "build", Attempt: 1, Started: startedAt, Commands: commands, MaxRetryDelay: testRetryCap}, IO: IO{Out: io.Discard, Errs: io.Discard}}
}
func runFixture(ctx context.Context, job job, host Host) error {
	return Run(ctx, job.Job, job.IO, host)
}

func TestRun_InputFile(t *testing.T) {
	for _, content := range []string{"", "input from the container\n"} {
		name := "nil input"
		if content != "" {
			name = "caller-owned file"
		}
		t.Run(name, func(t *testing.T) {
			job := testJob("cat")
			if content != "" {
				path := filepath.Join(t.TempDir(), "stdin")
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				input, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { input.Close() })
				job.In = input
			}
			var out, errs bytes.Buffer
			job.Out = &out
			job.Errs = &errs
			host := &testHost{}
			if err := runFixture(t.Context(), job, host); err != nil {
				t.Fatal(err)
			}
			if got := commandStatus(t, host); got != 0 {
				t.Errorf("cat status = %d, want 0; stderr: %s", got, errs.String())
			}
			if got := out.String(); got != content {
				t.Errorf("cat output = %q, want %q", got, content)
			}
			if job.In != nil {
				if _, err := job.In.Stat(); err != nil {
					t.Errorf("caller-owned input was closed: %v", err)
				}
			}
		})
	}
}

// Accepting unexpected later calls makes a retry regression fail by count instead
// of leaving the worker stuck forever in final delivery.
type refusingLogHost struct {
	testHost
	logCalls int
}

func (h *refusingLogHost) Log(context.Context, protocol.Batch) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logCalls++
	if h.logCalls == 1 {
		return fmt.Errorf("token secret-value: %w", ErrPermanentRejection)
	}
	return nil
}

func TestRun_PermanentLogRefusal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []string
		status   int
		output   string
	}{
		{name: "later commands continue", commands: []string{"echo first", "echo second"}, output: "first\nsecond\n"},
		{name: "command failure preserved", commands: []string{"exit 7", "echo skipped"}, status: 7},
		{name: "final flush"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &refusingLogHost{}
			var out, errs bytes.Buffer
			job := testJob(tc.commands...)
			job.MaskValues = []string{"secret-value"}
			job.Out, job.Errs = &out, &errs
			done := make(chan error, 1)
			go func() { done <- runFixture(t.Context(), job, host) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("worker did not finish after permanent log refusal")
			}
			if host.logCalls != 1 {
				t.Errorf("log calls = %d, want 1", host.logCalls)
			}
			if got := commandStatus(t, &host.testHost); got != tc.status {
				t.Errorf("status = %d, want %d", got, tc.status)
			}
			if got := out.String(); got != tc.output {
				t.Errorf("output = %q, want %q", got, tc.output)
			}
			want := "job log delivery stopped: sending job log records: token redacted: request permanently rejected\n"
			if got := errs.String(); got != want {
				t.Errorf("diagnostic = %q, want %q", got, want)
			}
		})
	}
}

func TestRun_CommandLogBlocks(t *testing.T) {
	host := &testHost{}

	if err := runFixture(t.Context(), testJob("echo one; echo two", "true", "echo three >&2"), host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{
		"job attempt 1: echo one; echo two ; true ; echo three >&2",
		"command 0",
		"stdout 0: one",
		"stdout 0: two",
		"command stats 0",
		"command 1",
		"command stats 1",
		"command 2",
		"stderr 2: three",
		"command stats 2",
	}
	if got := recordSummary(host.records()); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

func TestRun_CommandDurationMilliseconds(t *testing.T) {
	host := &testHost{}

	if err := runFixture(t.Context(), testJob("sleep 0.05"), host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, record := range host.records() {
		if record.Type != protocol.CommandStatsRecord {
			continue
		}
		if record.DurationMillis == nil {
			t.Fatal("command statistics lack duration")
		}
		if *record.DurationMillis < 50 {
			t.Errorf("command duration = %dms, want at least 50ms", *record.DurationMillis)
		}
		// Catch a unit error while allowing scheduler overhead above 50 ms.
		if *record.DurationMillis > shutdownTimeout.Milliseconds() {
			t.Errorf("command duration = %dms, want at most %s for 50ms sleep",
				*record.DurationMillis, shutdownTimeout)
		}
		return
	}
	t.Error("missing command statistics")
}

func TestRun_RawContainerOutput(t *testing.T) {
	var out, errs bytes.Buffer
	job := testJob("echo one; printf two", "echo three >&2")
	job.Out, job.Errs = &out, &errs

	if err := runFixture(t.Context(), job, &testHost{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got, want := out.String(), "one\ntwo"; got != want {
		t.Errorf("container stdout = %q, want %q", got, want)
	}
	if got, want := errs.String(), "three\n"; got != want {
		t.Errorf("container stderr = %q, want %q", got, want)
	}
}

func TestRun_CommandTimestampUTC(t *testing.T) {
	host := &testHost{}

	if err := runFixture(t.Context(), testJob("true"), host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, record := range host.records() {
		if record.Type != protocol.CommandRecord {
			continue
		}
		if record.At.Location() != time.UTC {
			t.Errorf("command start = %s in %s, want UTC", record.At, record.At.Location())
		}
		return
	}
	t.Error("missing command start record")
}

func TestRun_MasksLogButPreservesRawOutput(t *testing.T) {
	var out bytes.Buffer
	host := &testHost{}
	job := testJob("echo s3cret")
	job.MaskValues = []string{"s3cret"}
	job.Out = &out

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{
		"job attempt 1: echo redacted",
		"command 0",
		"stdout 0: redacted",
		"command stats 0",
	}
	if got := recordSummary(host.records()); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
	if got, want := out.String(), "s3cret\n"; got != want {
		t.Errorf("container stdout = %q, want %q", got, want)
	}
}

// serviceAccountSecret includes standalone braces that must remain unmasked.
const serviceAccountSecret = "{\n  \"type\": \"service_account\",\n  \"key\": \"k\"\n}"

// printServiceAccountSecret emits the credential one line at a time.
const printServiceAccountSecret = `printf '%s\n' '{' '  "type": "service_account",' '  "key": "k"' '}'`

// Whole-value matching alone would leak multiline credentials split into records.
// Standalone braces remain visible to avoid masking ordinary shell syntax.
func TestRun_MasksMultilineValuesPerRecord(t *testing.T) {
	var out bytes.Buffer
	host := &testHost{}
	job := testJob(printServiceAccountSecret)
	job.MaskValues = []string{serviceAccountSecret}
	job.Out = &out

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{
		`job attempt 1: printf '%s\n' '{' '  redacted' '  redacted' '}'`,
		"command 0",
		"stdout 0: {",
		"stdout 0:   redacted",
		"stdout 0:   redacted",
		"stdout 0: }",
		"command stats 0",
	}
	if got := recordSummary(host.records()); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
	if got, want := out.String(), serviceAccountSecret+"\n"; got != want {
		t.Errorf("container stdout = %q, want %q", got, want)
	}
}

func TestRun_SplitsLongUnterminatedLine(t *testing.T) {
	extraBytes := 10
	host := &testHost{}
	job := testJob(fmt.Sprintf("head -c %d /dev/zero | tr '\\0' 'x'", protocol.MaxLineBytes+extraBytes))

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var lineSizes []int
	for _, record := range host.records() {
		if record.Type == protocol.OutputRecord {
			lineSizes = append(lineSizes, len(record.Text))
		}
	}
	if want := []int{protocol.MaxLineBytes, extraBytes}; !slices.Equal(lineSizes, want) {
		t.Errorf("%d-byte unterminated line produced record sizes %v, want %v",
			protocol.MaxLineBytes+extraBytes, lineSizes, want)
	}
}

// brokenStream simulates closed container stdout.
type brokenStream struct{}

func (brokenStream) Write([]byte) (int, error) {
	return 0, errors.New("write /dev/stdout: broken pipe")
}

// Continue draining after a destination failure, otherwise a full pipe blocks
// the command even though its log could still be delivered.
func TestRun_BrokenOutputDoesNotBlockCommand(t *testing.T) {
	// Exceed pipe capacity so stopping reads would reliably block the writer.
	outputBytes := 8 * protocol.MaxLineBytes
	host := &testHost{}
	job := testJob(fmt.Sprintf("head -c %d /dev/zero | tr '\\0' 'x'", outputBytes))
	job.Out = brokenStream{}

	done := make(chan error, 1)
	go func() { done <- runFixture(t.Context(), job, host) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run with broken container stdout: %v", err)
		}
	case <-time.After(drainTimeout):
		t.Fatalf("Run did not return within %s with broken container stdout",
			drainTimeout)
	}

	loggedBytes := 0
	for _, record := range host.records() {
		if record.Type == protocol.OutputRecord {
			loggedBytes += len(record.Text)
		}
	}
	if loggedBytes != outputBytes {
		t.Errorf("logged output bytes = %d, want all %d despite broken container stdout",
			loggedBytes, outputBytes)
	}
	if got := commandStatus(t, host); got != 0 {
		t.Errorf("exit status = %d, want 0", got)
	}
}

// countingBrokenStream counts writes to a permanently failed destination.
type countingBrokenStream struct {
	mu     sync.Mutex
	writes int
}

func (s *countingBrokenStream) Write([]byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	return 0, errors.New("write /dev/stdout: broken pipe")
}

func (s *countingBrokenStream) writeCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writes
}

func TestRun_DisablesBrokenOutputAcrossCommands(t *testing.T) {
	stream := &countingBrokenStream{}
	host := &testHost{}
	job := testJob("echo one", "echo two", "echo three")
	job.Out = stream

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run with broken container stdout: %v", err)
	}

	if got := stream.writeCalls(); got != 1 {
		t.Errorf("writes to broken stream = %d, want 1 across all commands", got)
	}
	want := []string{"stdout 0: one", "stdout 1: two", "stdout 2: three"}
	got := []string{}
	for _, line := range recordSummary(host.records()) {
		if strings.HasPrefix(line, "stdout ") {
			got = append(got, line)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("logged output = %q, want %q despite broken container stdout", got, want)
	}
}

// Each stream preserves order; ordering between stdout and stderr is unspecified.
func TestRun_PreservesOrderWithinEachStream(t *testing.T) {
	const each = 200
	host := &testHost{}
	job := testJob(fmt.Sprintf("for i in $(seq 1 %d); do echo out $i; echo err $i >&2; done", each))

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	log := recordSummary(host.records())
	if len(log) != 2+2*each+1 {
		t.Fatalf("%d output lines produced %d records, want %d lines plus job header, command start and statistics",
			2*each, len(log), 2*each)
	}
	if log[1] != "command 0" || log[len(log)-1] != "command stats 0" {
		t.Errorf("output boundary records = %q, want command start and statistics",
			[]string{log[1], log[len(log)-1]})
	}
	var out, errs []string
	for _, record := range host.records() {
		if record.Type != protocol.OutputRecord {
			continue
		}
		switch record.Stream {
		case protocol.Out:
			out = append(out, record.Text)
		case protocol.Err:
			errs = append(errs, record.Text)
		}
	}
	for _, stream := range []struct {
		stream protocol.Stream
		prefix string
		lines  []string
	}{{protocol.Out, "out", out}, {protocol.Err, "err", errs}} {
		want := make([]string, 0, each)
		for at := 1; at <= each; at++ {
			want = append(want, fmt.Sprintf("%s %d", stream.prefix, at))
		}
		if !slices.Equal(stream.lines, want) {
			t.Errorf("%d %s lines produced %d logged lines: got %v, want %v",
				each, stream.stream, len(stream.lines), stream.lines, want)
		}
	}
}

// A shared destination must receive serialized writes from both copy goroutines.
func TestRun_SerializesSharedOutputWriter(t *testing.T) {
	const each = 200
	var both bytes.Buffer
	job := testJob(fmt.Sprintf("for i in $(seq 1 %d); do echo aaaaaaaaaa; echo bbbbbbbbbb >&2; done", each))
	job.Out, job.Errs = &both, &both

	if err := runFixture(t.Context(), job, &testHost{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	lines := strings.Fields(both.String())
	want := make([]string, 0, 2*each)
	for range each {
		want = append(want, strings.Repeat("a", 10), strings.Repeat("b", 10))
	}
	slices.Sort(lines)
	slices.Sort(want)
	if !slices.Equal(lines, want) {
		t.Errorf("shared writer output differs: got %d lines, want %d complete lines",
			len(lines), 2*each)
	}
}

// markerCommand records its name before exiting with status.
func markerCommand(dir, name string, status int) string {
	return fmt.Sprintf("echo %s >> %s; exit %d", name, filepath.Join(dir, "ran"), status)
}

// commandMarkers reads the command execution trace.
func commandMarkers(t *testing.T, dir string) []string {
	t.Helper()
	trace, err := os.ReadFile(filepath.Join(dir, "ran"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read command trace: %v", err)
	}
	return strings.Fields(string(trace))
}

// Exit codes, including 75, are reported unchanged; execution does not decide retries.
func TestRun_StopsAtFirstCommandFailure(t *testing.T) {
	cases := []struct {
		name     string
		commands []struct {
			name   string
			status int
		}
		commandMarkers []string
		status         int
	}{
		{
			name: "all commands succeed",
			commands: []struct {
				name   string
				status int
			}{{name: "one"}, {name: "two"}},
			commandMarkers: []string{"one", "two"},
		},
		{
			name: "second command fails",
			commands: []struct {
				name   string
				status int
			}{{name: "one"}, {name: "two", status: 3}, {name: "three"}},
			commandMarkers: []string{"one", "two"},
			status:         3,
		},
		{
			name: "exit 75 is reported without worker retry",
			commands: []struct {
				name   string
				status int
			}{{name: "one", status: 75}, {name: "two"}},
			commandMarkers: []string{"one"},
			status:         75,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			commands := make([]string, 0, len(c.commands))
			for _, command := range c.commands {
				commands = append(commands, "("+markerCommand(dir, command.name, command.status)+")")
			}

			host := &testHost{}
			if err := runFixture(t.Context(), testJob(commands...), host); err != nil {
				t.Fatalf("Run with commands %v: %v", c.commands, err)
			}

			if got := commandStatus(t, host); got != c.status {
				t.Errorf("commands %v produced status %d, want %d", c.commands, got, c.status)
			}
			if got := commandMarkers(t, dir); !slices.Equal(got, c.commandMarkers) {
				t.Errorf("commands %v produced trace %q, want %q", c.commands, got, c.commandMarkers)
			}
		})
	}
}

func TestRun_EmptyJob(t *testing.T) {
	host := &testHost{}

	if err := runFixture(t.Context(), testJob(), host); err != nil {
		t.Fatalf("Run empty job: %v", err)
	}

	if got := commandStatus(t, host); got != 0 {
		t.Errorf("empty job status = %d, want 0", got)
	}
	if want := []string{"job attempt 1: "}; !slices.Equal(recordSummary(host.records()), want) {
		t.Errorf("empty job records = %q, want %q", recordSummary(host.records()), want)
	}
}

func TestRun_CommandStartupFailure(t *testing.T) {
	// Hide sh to fail startup before any command runs.
	t.Setenv("PATH", "")
	var errs bytes.Buffer
	host := &testHost{}
	job := testJob("go build ./...")
	job.Errs = &errs

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run without shell executable: %v", err)
	}

	if got := outcome(t, host); got.Status != nil || got.Failed == "" {
		t.Errorf("missing shell outcome = %+v, want worker failure without script exit status", got)
	}
	if got := errs.String(); !strings.HasPrefix(got, "job build: command go build ./...: ") || !strings.HasSuffix(got, "\n") {
		t.Errorf("startup diagnostic = %q, want job and command names plus trailing newline", got)
	}
	log := recordSummary(host.records())
	if len(log) != 4 || !strings.HasPrefix(log[2], "stderr 0: job build: command go build ./...: ") {
		t.Fatalf("records = %q, want startup diagnostic before command statistics", log)
	}
	if log[3] != "command stats 0" {
		t.Errorf("last record = %q, want command statistics", log[3])
	}
}

func TestRun_CancelledBeforeStartup(t *testing.T) {
	dir := t.TempDir()
	ctx, stop := context.WithCancel(t.Context())
	stop()

	host := &testHost{}
	if err := runFixture(ctx, testJob(markerCommand(dir, "one", 0), markerCommand(dir, "two", 0)), host); err != nil {
		t.Fatalf("Run with cancelled context: %v", err)
	}

	if got := commandStatus(t, host); got != 1 {
		t.Errorf("cancelled job status = %d, want 1", got)
	}
	if got := commandMarkers(t, dir); len(got) != 0 {
		t.Errorf("commands started after cancellation: %q", got)
	}
}

// handshakeTimeout bounds test handshakes so failures report their cause
// before the package-wide timeout.
const handshakeTimeout = 30 * time.Second

// waitForMarker reports the expected event on timeout.
func waitForMarker(t *testing.T, path, what string) {
	t.Helper()
	until := time.Now().Add(handshakeTimeout)
	for time.Now().Before(until) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", handshakeTimeout, what)
}

// shutdownTimeout allows scheduling slack while detecting a worker that
// waits indefinitely for descendants after command cancellation.
const shutdownTimeout = 5 * time.Second

func TestRun_CancellationSignalsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	started, stopped := filepath.Join(dir, "running"), filepath.Join(dir, "stopped")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	// The nested shell records SIGTERM receipt. A trailing command prevents
	// exec optimization from replacing the parent shell. Use short sleeps
	// because a shell can defer traps while waiting for a foreground child;
	// a sleep started just after cancellation would otherwise delay the trap.
	job := testJob(fmt.Sprintf(`sh -c 'trap ": > %s; exit 0" TERM; : > %s; while :; do sleep 0.05; done'; :`,
		stopped, started))

	done := make(chan struct{})
	go func() {
		runFixture(ctx, job, &testHost{})
		close(done)
	}()
	waitForMarker(t, started, "child shell startup")
	stop()
	select {
	case <-done:
	case <-time.After(shutdownTimeout):
		t.Fatalf("Run did not return within %s of cancellation",
			shutdownTimeout)
	}
	waitForMarker(t, stopped, "child shell SIGTERM handler")
}

// drainTimeout allows scheduler slack while detecting blocked pipe draining.
const drainTimeout = 5 * time.Second

// Descendants may keep running, but their later output must not delay the next
// command or enter its log. The worker reports that output collection stopped.
func TestRun_DescendantOutputStopsAtCommandExit(t *testing.T) {
	dir := t.TempDir()
	// A marker handshake makes the descendant write after the first command
	// exits but before the next command writes. It also proves the descendant
	// survived rather than being killed by a broken pipe.
	goAhead, wrote := filepath.Join(dir, "go-ahead"), filepath.Join(dir, "wrote")
	firstCommand := fmt.Sprintf("echo parent output; (while [ ! -f %s ]; do sleep 0.01; done; echo descendant output; : > %s) &",
		goAhead, wrote)
	secondCommand := fmt.Sprintf(": > %s; while [ ! -f %s ]; do sleep 0.01; done; echo next command output",
		goAhead, wrote)
	host := &testHost{}

	done := make(chan error, 1)
	go func() { done <- runFixture(t.Context(), testJob(firstCommand, secondCommand), host) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run with surviving descendant: %v", err)
		}
	case <-time.After(drainTimeout):
		t.Fatalf("Run did not return within %s with surviving descendant",
			drainTimeout)
	}

	want := []string{
		fmt.Sprintf("job attempt 1: %s ; %s", firstCommand, secondCommand),
		"command 0",
		"stdout 0: parent output",
		fmt.Sprintf("stderr 0: job build: command %s: descendants still hold output pipes; further output will not be logged", firstCommand),
		"command stats 0",
		"command 1",
		"stdout 1: next command output",
		"command stats 1",
	}
	if got := recordSummary(host.records()); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
	if got := commandStatus(t, host); got != 0 {
		t.Errorf("exit status = %d, want 0", got)
	}
}

// descendantLines exceeds pipe capacity and keeps the descendant writing
// throughout the final drain. Its last line identifies an unbounded drain.
const descendantLines = 500000

// slowWriter lets the descendant refill the pipe faster than it is drained.
type slowWriter struct{}

// streamWriteDelay creates backpressure; assertions do not depend on its exact value.
const streamWriteDelay = 5 * time.Millisecond

func (slowWriter) Write(p []byte) (int, error) {
	time.Sleep(streamWriteDelay)
	return len(p), nil
}

// A continuously refilled pipe must still have a bounded final drain.
func TestRun_ContinuousDescendantOutputDoesNotBlockDrain(t *testing.T) {
	host := &testHost{}
	// Give the descendant time to fill the pipe before the command exits.
	command := fmt.Sprintf("seq 1 %d & sleep 0.05; echo parent output", descendantLines)
	job := testJob(command, "echo next command output")
	job.Out = slowWriter{}

	done := make(chan error, 1)
	go func() { done <- runFixture(t.Context(), job, host) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run with continuously writing descendant: %v", err)
		}
	case <-time.After(drainTimeout):
		t.Fatalf("Run did not return within %s with continuously writing descendant",
			drainTimeout)
	}

	records := host.records()
	got, want := recordSummary(records), []string{"command 1", "stdout 1: next command output", "command stats 1"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("record suffix = %q, want %q", got[max(0, len(got)-len(want)):], want)
	}
	last := fmt.Sprint(descendantLines)
	for index, record := range records {
		if record.Type == protocol.OutputRecord && record.Text == last {
			t.Fatalf("record %d contains descendant's final line; final pipe drain should be bounded",
				index)
		}
	}
	if got := commandStatus(t, host); got != 0 {
		t.Errorf("exit status = %d, want 0", got)
	}
}

// Command failure is reported as an exit status; Run returns no validation error.
func TestRun_CommandStatusReportedOnlyToHost(t *testing.T) {
	cases := []struct {
		name    string
		command string
		status  int
	}{
		{name: "success", command: "true"},
		{name: "nonzero exit", command: "exit 3", status: 3},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			host := &testHost{}

			err := runFixture(t.Context(), testJob(c.command), host)

			if err != nil {
				t.Fatalf("Run returned worker error for command result: %v", err)
			}
			if got := commandStatus(t, host); got != c.status {
				t.Errorf("reported status = %d, want %d", got, c.status)
			}
			got := outcome(t, host)
			if got.Failed != "" {
				t.Errorf("outcome contains both exit status and failure %q", got.Failed)
			}
		})
	}
}

// Report the outcome before flushing final logs, including jobs without commands.
func TestRun_OutcomeBeforeFinalLogs(t *testing.T) {
	host := &testHost{}

	if err := runFixture(t.Context(), testJob(), host); err != nil {
		t.Fatalf("Run empty job: %v", err)
	}

	records := host.records()
	if len(records) == 0 {
		t.Fatal("empty job produced no opening log record")
	}
	if host.batchesBeforeOutcome != 0 {
		t.Errorf("batches sent before outcome = %d, want 0", host.batchesBeforeOutcome)
	}
}

func TestRun_StartupDiagnosticMaskedEverywhere(t *testing.T) {
	const secret = "sk-live-4417"
	t.Setenv("PATH", "")
	var errs bytes.Buffer
	host := &testHost{}
	job := testJob("deploy --token=" + secret)
	job.MaskValues = []string{secret}
	job.Errs = &errs

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run without shell executable: %v", err)
	}

	if got := errs.String(); strings.Contains(got, secret) {
		t.Errorf("container stderr = %q, want secret %q replaced with %q", got, secret, Redacted)
	}
	if got := errs.String(); !strings.Contains(got, Redacted) {
		t.Errorf("container stderr = %q, want redaction marker %q", got, Redacted)
	}
	for _, line := range recordSummary(host.records()) {
		if strings.Contains(line, secret) {
			t.Errorf("record = %q, want secret %q replaced with %q", line, secret, Redacted)
		}
	}
}

func TestRun_StartupDiagnosticSizeLimit(t *testing.T) {
	// Hide sh to force a diagnostic containing the long command text.
	t.Setenv("PATH", "")
	var errs bytes.Buffer
	host := &testHost{}
	job := testJob("deploy " + strings.Repeat("a", protocol.MaxLineBytes))
	job.Errs = &errs

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run without shell executable: %v", err)
	}

	// Container output adds one newline beyond the bounded diagnostic text.
	if got := len(errs.String()); got > protocol.MaxLineBytes+1 {
		t.Errorf("container diagnostic size = %d, want at most %d bytes including newline",
			got, protocol.MaxLineBytes+1)
	}
	if got := errs.String(); !strings.Contains(got, "truncated (") {
		t.Errorf("container stderr suffix = %q, want truncation notice",
			got[max(0, len(got)-60):])
	}
}

func TestRun_MissingRetryCapRejectedBeforeWork(t *testing.T) {
	dir := t.TempDir()
	host := &testHost{}
	job := testJob(markerCommand(dir, "one", 0))
	job.MaxRetryDelay = 0

	err := runFixture(t.Context(), job, host)

	if err == nil {
		t.Fatal("missing retry cap returned no error")
	}
	if want := "job build: maxRetryDelay must be positive"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want substring %q", err, want)
	}
	if got := commandMarkers(t, dir); len(got) != 0 {
		t.Errorf("invalid job started commands: %q", got)
	}
	if len(host.records()) != 0 || len(host.outcomes) != 0 {
		t.Errorf("invalid job emitted %d records and %d outcomes, want none",
			len(host.records()), len(host.outcomes))
	}
}

// Invalid UTF-8 must be rejected before regexp compilation can quote secrets.
func TestRun_InvalidUTF8SecretRejectedWithoutDisclosure(t *testing.T) {
	dir := t.TempDir()
	host := &testHost{}
	job := testJob(markerCommand(dir, "one", 0))
	// Binary YAML values can decode directly to non-UTF-8 bytes.
	job.MaskValues = []string{"the-jobs-own-token", "\xde\xad\xbe\xef\x01\x02"}

	err := runFixture(t.Context(), job, host)

	if err == nil {
		t.Fatal("invalid UTF-8 secret returned no error")
	}
	if want := "job build: maskValues[1]"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want substring %q", err, want)
	}
	for _, value := range job.MaskValues {
		if strings.Contains(err.Error(), value) {
			t.Error("validation error exposes a secret value")
		}
	}
	if got := commandMarkers(t, dir); len(got) != 0 {
		t.Errorf("invalid job started commands: %q", got)
	}
	if len(host.records()) != 0 || len(host.outcomes) != 0 {
		t.Errorf("invalid job emitted %d records and %d outcomes, want none",
			len(host.records()), len(host.outcomes))
	}
}

// With no commands, the first host request is the outcome report, isolating
// recovery during completion from earlier log-delivery retries.
func TestRun_OutcomeWaitsForHostRecovery(t *testing.T) {
	host := &testHost{outageDuration: hostOutageDuration}
	job := testJob()

	began := time.Now()
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run with %s outcome delivery outage: %v", hostOutageDuration, err)
	}
	spent := time.Since(began)

	if got := commandStatus(t, host); got != 0 {
		t.Errorf("exit status = %d, want 0 after host recovery", got)
	}
	if spent < hostOutageDuration {
		t.Errorf("Run duration = %s, want at least outage duration %s", spent.Round(time.Millisecond), hostOutageDuration)
	}
}

func TestRun_TruncatesMaskExpansionWithNotice(t *testing.T) {
	// Replacing each one-byte secret with Redacted expands text eightfold.
	const secret = "x"
	host := &testHost{}
	job := testJob("printf '" + strings.Repeat(secret, protocol.MaxLineBytes) + "\\n'")
	job.MaskValues = []string{secret}

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run with repeated secret output: %v", err)
	}

	outputRecords := 0
	for _, record := range host.records() {
		if record.Type != protocol.OutputRecord {
			continue
		}
		outputRecords++
		if strings.Contains(record.Text, secret) {
			t.Errorf("output record contains the secret: %q", record.Text)
		}
		if len(record.Text) > protocol.MaxLineBytes {
			t.Errorf("output record size = %d, want at most %d bytes",
				len(record.Text), protocol.MaxLineBytes)
		}
		if !strings.Contains(record.Text, "truncated (") {
			t.Errorf("expanded output suffix = %q, want truncation notice",
				record.Text[max(0, len(record.Text)-60):])
		}
	}
	if outputRecords != 1 {
		t.Errorf("output records = %d, want one masked and truncated line", outputRecords)
	}
}

// The header cannot span batches, so reject an oversized command list before work.
func TestRun_CommandListSizeRejectedBeforeWork(t *testing.T) {
	dir := t.TempDir()
	host := &testHost{}
	// Each command fits individually; only their combined header is oversized.
	commands := make([]string, 0, oversizedHeaderCommands)
	for range oversizedHeaderCommands {
		commands = append(commands, strings.Repeat("a", protocol.MaxLineBytes/4))
	}
	job := testJob(append([]string{markerCommand(dir, "one", 0)}, commands...)...)

	err := runFixture(t.Context(), job, host)

	if err == nil {
		t.Fatal("oversized command header returned no error")
	}
	if !strings.Contains(err.Error(), "job build: command header exceeds") {
		t.Errorf("error = %q, want command header size validation", err)
	}
	if got := commandMarkers(t, dir); len(got) != 0 {
		t.Errorf("invalid job started commands: %q", got)
	}
	if len(host.logRequests()) != 0 {
		t.Errorf("invalid job sent %d batches, want none", len(host.logRequests()))
	}
}

// oversizedHeaderCommands exceeds the batch threshold with commands
// individually well below the line limit.
const oversizedHeaderCommands = 10

func TestRun_CommandListSizeCheckedAfterMasking(t *testing.T) {
	dir := t.TempDir()
	host := &testHost{}
	// Two short commands expand eightfold under masking, exceeding one header.
	const secret = "x"
	command := strings.Repeat(secret, protocol.MaxLineBytes/8)
	job := testJob(markerCommand(dir, "one", 0), command, command)
	job.MaskValues = []string{secret}

	err := runFixture(t.Context(), job, host)

	if err == nil {
		t.Fatal("command header enlarged beyond limit by masking returned no error")
	}
	if !strings.Contains(err.Error(), "job build: command header exceeds") {
		t.Errorf("error = %q, want command header size validation", err)
	}
	if got := commandMarkers(t, dir); len(got) != 0 {
		t.Errorf("invalid job started commands: %q", got)
	}
}

func TestRun_GeneratedBatchesPassValidation(t *testing.T) {
	host := &testHost{}
	job := testJob("echo one", "echo two >&2; printf 'unterminated line'")

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	batches := host.logRequests()
	if len(batches) == 0 {
		t.Fatal("Run delivered no log batches")
	}
	for _, batch := range batches {
		if err := batch.Check(len(job.Commands)); err != nil {
			t.Errorf("generated batch %d failed validation: %v", batch.Number, err)
		}
	}
}

func TestRun_CommandExitCode(t *testing.T) {
	for _, code := range []int{0, 7} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			host := &testHost{}
			if err := runFixture(t.Context(), testJob(fmt.Sprintf("exit %d", code)), host); err != nil {
				t.Fatal(err)
			}
			for _, record := range host.records() {
				if record.Type == protocol.CommandStatsRecord {
					if record.ExitCode == nil || *record.ExitCode != code {
						t.Fatalf("exit code = %v, want %d", record.ExitCode, code)
					}
					return
				}
			}
			t.Fatal("missing command statistics")
		})
	}
}
