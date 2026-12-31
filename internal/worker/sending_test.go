//go:build integration

package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// orderingTestLines forces several batches in the ordering test.
const orderingTestLines = 350

// batchNumbers returns batch numbers in delivery order.
func batchNumbers(batches []protocol.Batch) []int {
	numbers := make([]int, 0, len(batches))
	for _, batch := range batches {
		numbers = append(numbers, batch.Number)
	}
	return numbers
}

func TestBatch_SequentialNumbersAndAttempt(t *testing.T) {
	host := &testHost{}
	job := testJob(fmt.Sprintf("for i in $(seq 1 %d); do echo line $i; done", orderingTestLines))
	job.Attempt = 2

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	batches := host.logRequests()
	if len(batches) < 2 {
		t.Fatalf("%d output lines produced %d batches, want at least 2",
			orderingTestLines, len(batches))
	}
	want := make([]int, 0, len(batches))
	for index := range batches {
		want = append(want, index+1)
	}
	if got := batchNumbers(batches); !slices.Equal(got, want) {
		t.Errorf("batch numbers = %v, want %v", got, want)
	}
	for _, batch := range batches {
		if batch.Attempt != 2 {
			t.Fatalf("batch %d attempt = %d, want 2", batch.Number, batch.Attempt)
		}
	}
}

// retryingHost rejects initial requests and records attempts and accepted batches.
type retryingHost struct {
	noResources
	mu          sync.Mutex
	rejectCount int
	requests    []protocol.Batch
	accepted    []protocol.Batch
}

// noResources stands for a job that declares none and has no agent.
type noResources struct{}

func (noResources) Converse(context.Context, conversations.Batch) error { return nil }

func (noResources) ReportUsage(context.Context, protocol.UsageReport) error { return nil }

func (noResources) Resources(context.Context) (io.ReadCloser, error) {
	return nil, errors.New("this job declares no resource")
}

func (h *retryingHost) ReportOutcome(context.Context, protocol.Outcome) error { return nil }

func (h *retryingHost) Log(ctx context.Context, batch protocol.Batch) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests = append(h.requests, batch)
	if len(h.requests) <= h.rejectCount {
		return errors.New("temporary delivery failure")
	}
	h.accepted = append(h.accepted, batch)
	return nil
}

// Retries must preserve identity and content for host-side deduplication.
func TestBatch_RetryPreservesBatch(t *testing.T) {
	host := &retryingHost{rejectCount: 2}

	if err := runFixture(t.Context(), testJob("echo one"), host); err != nil {
		t.Fatalf("Run after transient delivery failures: %v", err)
	}

	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.requests) < 3 {
		t.Fatalf("delivery attempts = %d, want at least 3", len(host.requests))
	}
	first := host.requests[0]
	for _, batch := range host.requests[:3] {
		if batch.Number != first.Number {
			t.Errorf("original batch number = %d, retry number = %d",
				first.Number, batch.Number)
		}
		if !slices.EqualFunc(batch.Records, first.Records, sameRecord) {
			t.Errorf("batch %d retry records differ from original: retry count %d, original count %d",
				batch.Number, len(batch.Records), len(first.Records))
		}
	}
}

// sameRecord compares record identity and content, including timestamps and duration.
func sameRecord(a, b protocol.Record) bool {
	if (a.DurationMillis == nil) != (b.DurationMillis == nil) || a.DurationMillis != nil && *a.DurationMillis != *b.DurationMillis {
		return false
	}
	return a.Type == b.Type && a.Command == b.Command && a.Stream == b.Stream && a.Text == b.Text &&
		a.Attempt == b.Attempt && a.Started.Equal(b.Started) && a.At.Equal(b.At) &&
		slices.Equal(a.Commands, b.Commands)
}

// cancelFirstLogHost blocks the first batch until cancellation, then accepts calls made
// with a live context to exercise final delivery after shutdown.
type cancelFirstLogHost struct {
	noResources
	requestStarted chan struct{}

	mu           sync.Mutex
	requestCount int
	accepted     []protocol.Batch
}

func (h *cancelFirstLogHost) ReportOutcome(context.Context, protocol.Outcome) error { return nil }

func (h *cancelFirstLogHost) Log(ctx context.Context, batch protocol.Batch) error {
	h.mu.Lock()
	h.requestCount++
	first := h.requestCount == 1
	h.mu.Unlock()
	if first {
		close(h.requestStarted)
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.accepted = append(h.accepted, batch)
	return nil
}

// A pending batch has already left the record buffer but still needs delivery.
func TestBatch_ShutdownRetriesPendingBatch(t *testing.T) {
	var errs bytes.Buffer
	host := &cancelFirstLogHost{requestStarted: make(chan struct{})}
	job := testJob("echo one; echo two")
	job.Errs = &errs
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan struct{})
	go func() {
		runFixture(ctx, job, host)
		close(done)
	}()
	select {
	case <-host.requestStarted:
	case <-time.After(handshakeTimeout):
		t.Fatalf("first batch was not sent within %s", handshakeTimeout)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(handshakeTimeout):
		t.Fatalf("Run did not return within %s of cancellation", handshakeTimeout)
	}

	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.accepted) != 1 {
		t.Fatalf("accepted batches = %d, want 1 pending batch delivered during shutdown", len(host.accepted))
	}
	if got := host.accepted[0].Number; got != 1 {
		t.Errorf("pending batch number = %d, want 1", got)
	}
	want := []string{
		"job attempt 1: echo one; echo two",
		"command 0",
		"stdout 0: one",
		"stdout 0: two",
		"command stats 0",
	}
	if got := recordSummary(host.accepted[0].Records); !slices.Equal(got, want) {
		t.Errorf("pending batch records = %q, want %q", got, want)
	}
	if got := errs.String(); strings.Contains(got, "were never sent") {
		t.Errorf("stderr reports unsent records after successful delivery: %q", got)
	}
}

// shutdownLines creates a shutdown backlog much larger than one batch.
const shutdownLines = 20000

// shutdownLineSuffix distinguishes generated lines from shell diagnostics.
const shutdownLineSuffix = "written while the job is being stopped"

// Final output must use normal-sized batches rather than one oversized request.
func TestBatch_ShutdownBacklogUsesBoundedBatches(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "running")
	host := &testHost{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := testJob(fmt.Sprintf(
		"trap 'for i in $(seq 1 %d); do echo the line number $i %s; done; exit 0' TERM; : > %s; while :; do sleep 0.05; done",
		shutdownLines, shutdownLineSuffix, started))

	done := make(chan struct{})
	go func() {
		runFixture(ctx, job, host)
		close(done)
	}()
	waitForMarker(t, started, "command startup")
	cancel()
	select {
	case <-done:
	case <-time.After(handshakeTimeout):
		t.Fatalf("Run did not return within %s of cancellation", handshakeTimeout)
	}

	batches := host.logRequests()
	biggest, lines := 0, 0
	for _, batch := range batches {
		if len(batch.Records) > biggest {
			biggest = len(batch.Records)
		}
		for _, record := range batch.Records {
			if record.Type == protocol.OutputRecord && strings.HasSuffix(record.Text, shutdownLineSuffix) {
				lines++
			}
		}
	}
	if want := shutdownLines / 100; biggest > want {
		t.Errorf("shutdown backlog of %d lines produced a batch of %d records, want at most %d",
			shutdownLines, biggest, want)
	}
	if want := shutdownLines / 1000; len(batches) < want {
		t.Errorf("batches = %d for %d shutdown lines, want at least %d", len(batches), shutdownLines, want)
	}
	if lines != shutdownLines {
		t.Errorf("delivered shutdown lines = %d, want %d",
			lines, shutdownLines)
	}
}

// hostOutageDuration spans several retry delays while keeping the test brief.
const hostOutageDuration = time.Second

func TestBatch_HostOutagePreservesLog(t *testing.T) {
	const lines = 300
	host := &testHost{outageDuration: hostOutageDuration}
	job := testJob(fmt.Sprintf("for i in $(seq 1 %d); do echo line $i; done", lines))

	began := time.Now()
	err := runFixture(t.Context(), job, host)
	spent := time.Since(began)

	if err != nil {
		t.Fatalf("Run with %s host outage: %v", hostOutageDuration, err)
	}
	if got := commandStatus(t, host); got != 0 {
		t.Errorf("exit status = %d, want 0 after host recovery", got)
	}
	if spent < hostOutageDuration {
		t.Errorf("Run duration = %s, want at least outage duration %s", spent.Round(time.Millisecond), hostOutageDuration)
	}
	outputLines := 0
	for _, record := range host.records() {
		if record.Type == protocol.OutputRecord {
			outputLines++
		}
	}
	if outputLines != lines {
		t.Errorf("delivered output lines = %d, want %d",
			outputLines, lines)
	}
}

// backoffHost records request times and rejects enough requests to measure backoff.
type backoffHost struct {
	noResources
	mu             sync.Mutex
	requestTimes   []time.Time
	sampleCount    int
	sampleComplete chan struct{}
}

// Log recovers after the measured requests so the worker can complete shutdown.
func (h *backoffHost) Log(context.Context, protocol.Batch) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requestTimes = append(h.requestTimes, time.Now())
	switch {
	case len(h.requestTimes) < h.sampleCount:
		return errors.New("dial tcp: connect: connection refused")
	case len(h.requestTimes) == h.sampleCount:
		close(h.sampleComplete)
		return errors.New("dial tcp: connect: connection refused")
	}
	return nil
}

func (h *backoffHost) ReportOutcome(context.Context, protocol.Outcome) error { return nil }

// retryIntervals excludes final shutdown requests from the backoff measurement.
func (h *backoffHost) retryIntervals() []time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	times := h.requestTimes
	if len(times) > h.sampleCount {
		times = times[:h.sampleCount]
	}
	intervals := make([]time.Duration, 0, len(times))
	for index := 1; index < len(times); index++ {
		intervals = append(intervals, times[index].Sub(times[index-1]))
	}
	return intervals
}

// measuredRequests gives three delays (100, 200 and 400 ms) for a sub-second sample.
const measuredRequests = 4

func TestBatch_ExponentialBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &backoffHost{sampleCount: measuredRequests, sampleComplete: make(chan struct{})}
		recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1, MaxRetryDelay: time.Second}}, host)
		recorder.addRecord(protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "one"})
		recorder.flush()
		want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}
		if got := host.retryIntervals(); !slices.Equal(got, want) {
			t.Fatalf("retry delays=%v want=%v", got, want)
		}
		if recorder.hasRecords() {
			t.Fatal("acknowledged batch remains pending")
		}
	})
}

// Cancellation must not cancel final outcome and log delivery during an outage.
// The runtime, rather than a second worker timer, bounds shutdown grace.
func TestBatch_ShutdownWaitsForHostRecovery(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "running")
	host := &testHost{outageDuration: hostOutageDuration}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := testJob(fmt.Sprintf("echo the command is running; : > %s; while :; do sleep 0.05; done", started))

	done := make(chan struct{})
	go func() {
		runFixture(ctx, job, host)
		close(done)
	}()
	waitForMarker(t, started, "command startup")
	began := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(handshakeTimeout):
		t.Fatalf("Run did not return within %s of cancellation and host recovery",
			handshakeTimeout)
	}
	spent := time.Since(began)

	if spent < hostOutageDuration {
		t.Errorf("shutdown duration = %s, want at least outage duration %s",
			spent.Round(time.Millisecond), hostOutageDuration)
	}
	if got := commandStatus(t, host); got != 1 {
		t.Errorf("cancelled job status = %d, want 1 for command without exit status", got)
	}
	if got := recordSummary(host.records()); !slices.Contains(got, "stdout 0: the command is running") {
		t.Errorf("delivered records = %q, missing output written before cancellation", got)
	}
}

// linesOnEachStream forces both output goroutines to trigger multiple batches.
const linesOnEachStream = 4000

// delayedHost delays acknowledgements to expose overlapping requests and their order.
type delayedHost struct {
	noResources
	// delay leaves a window for another request to overlap the first.
	delay time.Duration

	mu                           sync.Mutex
	batchNumbers                 []int // Arrival order.
	activeRequests, peakRequests int
}

func (h *delayedHost) ReportOutcome(ctx context.Context, _ protocol.Outcome) error { return ctx.Err() }

// Log measures concurrency while delaying acknowledgement.
func (h *delayedHost) Log(ctx context.Context, batch protocol.Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	h.batchNumbers = append(h.batchNumbers, batch.Number)
	h.activeRequests++
	if h.activeRequests > h.peakRequests {
		h.peakRequests = h.activeRequests
	}
	h.mu.Unlock()
	time.Sleep(h.delay)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.activeRequests--
	return nil
}

func TestBatch_ConcurrentStreamsDeliverInOrder(t *testing.T) {
	host := &delayedHost{delay: 2 * time.Millisecond}
	job := testJob(fmt.Sprintf("seq 1 %d >&2 & seq 1 %d; wait", linesOnEachStream, linesOnEachStream))

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run: %v", err)
	}

	host.mu.Lock()
	defer host.mu.Unlock()
	if want := linesOnEachStream / 100; len(host.batchNumbers) < want {
		t.Fatalf("%d lines per stream produced %d batches, want at least %d",
			linesOnEachStream, len(host.batchNumbers), want)
	}
	if host.peakRequests > 1 {
		t.Errorf("peak concurrent deliveries = %d, want at most 1", host.peakRequests)
	}
	for index := 1; index < len(host.batchNumbers); index++ {
		if host.batchNumbers[index] < host.batchNumbers[index-1] {
			t.Fatalf("batch numbers arrived out of order: %v",
				host.batchNumbers)
		}
	}
}

// deliveryMarkerHost creates a marker file after accepting a batch so the command can
// wait for delivery before producing its final line.
type deliveryMarkerHost struct {
	*testHost
	markerPath  string
	waitForText string
}

func (h deliveryMarkerHost) Log(ctx context.Context, batch protocol.Batch) error {
	if err := h.testHost.Log(ctx, batch); err != nil {
		return err
	}
	if h.waitForText != "" && !slices.ContainsFunc(batch.Records, func(record protocol.Record) bool {
		return record.Type == protocol.OutputRecord && record.Text == h.waitForText
	}) {
		return nil
	}
	return os.WriteFile(h.markerPath, nil, 0o644)
}

func TestBatch_SparseOutputArrivesBeforeCommandExit(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "delivered")
	host := deliveryMarkerHost{testHost: &testHost{}, markerPath: marker, waitForText: "one line"}
	job := testJob(fmt.Sprintf("echo 'one line'; for i in $(seq 1 200); do if [ -f %s ]; then exit 0; fi; sleep 0.05; done; exit 1", marker))
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if code := commandStatus(t, host.testHost); code != 0 {
		t.Fatalf("command ended before its line was delivered: status %d", code)
	}
}

// The marker handshake proves the text threshold flushes during the command,
// before its final line and before the record-count threshold is reached.
func TestBatch_TextThresholdFlushesBeforeCommandExit(t *testing.T) {
	dir := t.TempDir()
	markerPath := filepath.Join(dir, "taken")
	host := deliveryMarkerHost{testHost: &testHost{}, markerPath: markerPath}
	job := testJob(fmt.Sprintf(
		"for i in 1 2 3; do head -c %d /dev/zero | tr '\\0' x; echo; done; for i in $(seq 1 100); do if [ -f %s ]; then break; fi; sleep 0.05; done; [ -f %s ] || exit 1; echo after waiting for the host",
		protocol.MaxLineBytes, markerPath, markerPath))

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run with maximum-size output records: %v", err)
	}
	if got := commandStatus(t, host.testHost); got != 0 {
		t.Fatalf("command exited with %d before observing a delivered batch", got)
	}

	batches := host.logRequests()
	if len(batches) < 2 {
		t.Fatalf("three %d-byte lines produced %d batches, want at least 2",
			protocol.MaxLineBytes, len(batches))
	}
	if got := recordSummary(batches[0].Records); slices.Contains(got, "stdout 0: after waiting for the host") {
		t.Errorf("first batch includes post-handshake output %q; text threshold should flush before that line",
			got[len(got)-1])
	}
}

// markerGatedHost rejects batches until the first marker exists, then records whether
// a second marker already exists at delivery. A timeout breaks handshake deadlocks.
type markerGatedHost struct {
	*testHost
	readyMarker, nextCommandMarker string

	mu                 sync.Mutex
	firstRequestAt     time.Time
	nextCommandStarted []bool // Second marker's state at each accepted batch.
}

func (h *markerGatedHost) Log(ctx context.Context, batch protocol.Batch) error {
	h.mu.Lock()
	if h.firstRequestAt.IsZero() {
		h.firstRequestAt = time.Now()
	}
	withinTimeout := time.Since(h.firstRequestAt) < handshakeTimeout
	h.mu.Unlock()
	if _, err := os.Stat(h.readyMarker); err != nil && withinTimeout {
		return errors.New("delivery blocked until marker exists")
	}
	_, markerErr := os.Stat(h.nextCommandMarker)
	if err := h.testHost.Log(ctx, batch); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextCommandStarted = append(h.nextCommandStarted, markerErr == nil)
	return nil
}

// backlogLines produces several batches while fitting in a pipe, allowing the
// command to create its completion marker even while delivery is blocked.
const backlogLines = 1000

func TestBatch_FlushesBeforeNextCommand(t *testing.T) {
	dir := t.TempDir()
	readyMarker, nextCommandMarker := filepath.Join(dir, "over"), filepath.Join(dir, "after")
	host := &markerGatedHost{testHost: &testHost{}, readyMarker: readyMarker, nextCommandMarker: nextCommandMarker}
	job := testJob(fmt.Sprintf("for i in $(seq 1 %d); do echo line $i; done; : > %s", backlogLines, readyMarker), ": > "+nextCommandMarker)

	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatalf("Run with delayed log delivery: %v", err)
	}

	host.testHost.mu.Lock()
	batches := slices.Clone(host.testHost.accepted)
	host.testHost.mu.Unlock()
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(batches) < 3 {
		t.Fatalf("accepted batches = %d for %d buffered lines, want at least 3",
			len(batches), backlogLines)
	}
	for index, batch := range batches {
		for _, record := range batch.Records {
			if record.Type != protocol.CommandStatsRecord || record.Command != 0 {
				continue
			}
			if host.nextCommandStarted[index] {
				t.Errorf("batch %d delivered first-command statistics after second command started",
					batch.Number)
			}
			return
		}
	}
	t.Error("delivered batches lack first-command statistics")
}

func TestTranscript_SurvivesAnOutageAndGivesUpAfterALongOne(t *testing.T) {
	for name, test := range map[string]struct{ outage, takes time.Duration }{
		"restart": {30 * time.Second, 30 * time.Second},
		"broken":  {time.Hour, deliveryPatience},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var errs bytes.Buffer
				started := time.Now()
				host := &testHost{conversationFailure: func() error {
					if time.Since(started) < test.outage {
						return errors.New("unavailable")
					}
					return nil
				}}
				w := newRecorder(t.Context(), job{IO: IO{Errs: &errs}, MaxRetryDelay: time.Second}, host)
				transcript := w.newTranscript(0)
				transcript.add(conversations.Message{Role: conversations.Agent, Text: "Done"})
				w.endOnStatus(0)
				if took := time.Since(started); took < test.takes || took > test.takes+time.Second {
					t.Errorf("delivery took %s", took)
				}
				delivered := len(host.conversation) == 1 && len(host.conversation[0].Messages) == 1
				if givenUp := strings.Contains(errs.String(), "no longer collected"); delivered == givenUp || givenUp != (name == "broken") {
					t.Errorf("delivered %t, stderr %q", delivered, errs.String())
				}
				if transcript.pending() || commandStatus(t, host) != 0 {
					t.Error("the job did not end")
				}
			})
		})
	}
}

func TestReportTokens_SurvivesAnOutageAndGivesUpAfterALongOne(t *testing.T) {
	for name, test := range map[string]struct {
		outage, stopAfter, takes time.Duration
		failures                 int
	}{
		"restart": {outage: 30 * time.Second, takes: 30 * time.Second},
		"broken":  {outage: time.Hour, takes: deliveryPatience, failures: 2},
		"stopped": {outage: time.Hour, stopAfter: 10 * time.Second, takes: 10*time.Second + deliveryTimeout, failures: 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if test.stopAfter > 0 {
					time.AfterFunc(test.stopAfter, stop)
				}
				started := time.Now()
				host := &testHost{usageFailure: func() error {
					if time.Since(started) < test.outage {
						return errors.New("unavailable")
					}
					return nil
				}}
				w := newRecorder(ctx, job{MaxRetryDelay: time.Second}, host)
				failures := w.reportTokens([]protocol.TokenUsage{{Model: "big"}, {Model: "small"}})
				if len(failures) != test.failures {
					t.Errorf("failures = %v, want %d", failures, test.failures)
				}
				if took := time.Since(started); took < test.takes || took > test.takes+time.Second {
					t.Errorf("reporting took %s, want %s", took, test.takes)
				}
			})
		})
	}
}
