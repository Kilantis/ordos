package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Empty buffers must not consume a batch number used for delivery deduplication.
func TestRecorder_EmptyBuffer(t *testing.T) {
	recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, &batchCountingHost{})

	if batch, available := recorder.nextBatch(); available {
		t.Errorf("empty buffer produced batch %d with %d records",
			batch.Number, len(batch.Records))
	}
	recorder.addRecord(protocol.Record{Type: protocol.OutputRecord, Text: "a line"})
	if _, available := recorder.nextBatch(); !available {
		t.Error("nonempty buffer produced no batch")
	}
}

// batchCountingHost accepts and counts batches; other Host methods are unused.
type batchCountingHost struct {
	Host
	batches atomic.Int64
}

func (h *batchCountingHost) Log(context.Context, protocol.Batch) error {
	h.batches.Add(1)
	return nil
}

func TestRecorder_PeriodicFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &batchCountingHost{}
		recorder := newRecorder(t.Context(), job{Job: protocol.Job{LogFlushInterval: 5 * time.Second}}, host)
		stop := recorder.startPeriodicFlush()
		defer stop()
		synctest.Wait()
		recorder.addRecord(protocol.Record{Type: protocol.OutputRecord, Text: "one line"})
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if host.batches.Load() != 0 {
			t.Fatal("configured interval was ignored")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if host.batches.Load() != 1 || recorder.hasRecords() {
			t.Fatalf("sparse output: batches=%d, buffered=%v", host.batches.Load(), recorder.hasRecords())
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if host.batches.Load() != 1 {
			t.Fatal("empty timer ticks sent batches")
		}
	})
}

type blockedLogHost struct {
	Host
	started chan protocol.Batch
}

func (h *blockedLogHost) Log(ctx context.Context, batch protocol.Batch) error {
	h.started <- batch
	<-ctx.Done()
	return ctx.Err()
}

func TestRecorder_StopPeriodicFlushPreservesPendingBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &blockedLogHost{started: make(chan protocol.Batch, 1)}
		recorder := newRecorder(t.Context(), job{}, host)
		stop := recorder.startPeriodicFlush()
		defer stop()
		recorder.addRecord(protocol.Record{Type: protocol.OutputRecord, Text: "one line"})
		batch := <-host.started
		stop()
		pending, found := recorder.undelivered()
		if !found || pending.Number != batch.Number || len(pending.Records) != 1 || pending.Records[0].Text != "one line" {
			t.Fatalf("cancelled delivery lost pending batch: %+v", pending)
		}
		accepted := &batchCountingHost{}
		recorder.host = accepted
		recorder.close()
		if accepted.batches.Load() != 1 || recorder.hasRecords() {
			t.Fatal("final delivery did not recover pending batch")
		}
	})
}

// outputRecord creates an output record with the requested text size.
func outputRecord(textBytes int) protocol.Record {
	return protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Text: strings.Repeat("x", textBytes)}
}

func TestRecorder_BatchThresholds(t *testing.T) {
	cases := []struct {
		name      string
		records   int
		textBytes int
		want      bool
	}{
		{name: "below record threshold", records: maxBatchRecords - 1},
		{name: "at record threshold", records: maxBatchRecords, want: true},
		{name: "below byte threshold", records: 1, textBytes: protocol.MaxBatchBytes - 1},
		{name: "at byte threshold", records: 1, textBytes: protocol.MaxBatchBytes, want: true},
		{name: "byte threshold across two records", records: 2, textBytes: protocol.MaxBatchBytes / 2, want: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, nil)
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			for range c.records {
				recorder.appendRecord(outputRecord(c.textBytes))
			}

			if got := recorder.batchFull(); got != c.want {
				t.Errorf("batchFull with %d records of %d bytes = %v, want %v",
					c.records, c.textBytes, got, c.want)
			}
		})
	}
}

// Taking a batch must retain the remaining buffer's size accounting.
func TestRecorder_NextBatchPreservesRemainingSize(t *testing.T) {
	cases := []struct {
		name      string
		records   int
		textBytes int
		takes     int
		// leavesEnough expects another full batch in the remaining buffer.
		leavesEnough bool
	}{
		{name: "one leftover record", records: maxBatchRecords + 1, takes: maxBatchRecords},
		{name: "two record-limited batches", records: 2 * maxBatchRecords, takes: maxBatchRecords, leavesEnough: true},
		{name: "half a batch of text remains", records: 3, textBytes: protocol.MaxBatchBytes / 2, takes: 2},
		{name: "full batch of text remains", records: 4, textBytes: protocol.MaxBatchBytes / 2, takes: 2, leavesEnough: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, nil)
			recorder.mu.Lock()
			for range c.records {
				recorder.appendRecord(outputRecord(c.textBytes))
			}
			recorder.mu.Unlock()

			batch, available := recorder.nextBatch()

			if !available || len(batch.Records) != c.takes {
				t.Fatalf("buffer with %d records of %d bytes produced %d records, want %d",
					c.records, c.textBytes, len(batch.Records), c.takes)
			}
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			if got := recorder.batchFull(); got != c.leavesEnough {
				t.Errorf("remaining buffer batchFull = %v, want %v",
					got, c.leavesEnough)
			}
		})
	}
}

func TestRecorder_WorkerRecordsTriggerSending(t *testing.T) {
	cases := []struct {
		name      string
		addRecord func(*recorder)
	}{
		{name: "command start record", addRecord: func(w *recorder) { w.addRecord(protocol.Record{Type: protocol.CommandRecord}) }},
		{name: "worker diagnostic", addRecord: func(w *recorder) { w.writeDiagnostic(io.Discard, 0, "job build: command true could not start") }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			host := &batchCountingHost{}
			recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, host)
			for range maxBatchRecords - 1 {
				recorder.addRecord(outputRecord(1))
			}
			if host.batches.Load() != 0 {
				t.Fatalf("sent %d batches below record threshold, want 0", host.batches.Load())
			}

			c.addRecord(recorder)

			if host.batches.Load() != 1 {
				t.Errorf("sent %d batches at record threshold, want 1", host.batches.Load())
			}
		})
	}
}

func TestRecorder_MultilineDiagnostic(t *testing.T) {
	recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, &batchCountingHost{})

	recorder.writeDiagnostic(io.Discard, 0, "job build: make all\nmake test: descendants retain output pipes")

	want := []string{"job build: make all", "make test: descendants retain output pipes"}
	got := make([]string, 0, len(recorder.records))
	for _, record := range recorder.records {
		got = append(got, record.Text)
	}
	if !slices.Equal(got, want) {
		t.Errorf("diagnostic records = %q, want %q", got, want)
	}
}

func TestCallWithRetries_PermanentRejection(t *testing.T) {
	attempts := 0
	err := CallWithRetries(context.Background(), "reporting outcome", time.Second, func() error {
		attempts++
		return fmt.Errorf("HTTP 401 Unauthorized: %w", ErrPermanentRejection)
	})

	if err == nil {
		t.Fatal("CallWithRetries returned nil for a permanent rejection")
	}
	if attempts != 1 {
		t.Errorf("call count = %d, want 1", attempts)
	}
	if !strings.Contains(err.Error(), "reporting outcome") {
		t.Errorf("error does not identify the operation: %v", err)
	}
	if !errors.Is(err, ErrPermanentRejection) {
		t.Errorf("error does not preserve ErrPermanentRejection: %v", err)
	}
}

func TestCallWithRetries_TransientFailure(t *testing.T) {
	attempts := 0
	err := CallWithRetries(context.Background(), "reporting outcome", time.Second, func() error {
		if attempts++; attempts < 3 {
			return errors.New("dial tcp: connect: connection refused")
		}
		return nil
	})

	if err != nil {
		t.Fatalf("CallWithRetries failed after the host recovered: %v", err)
	}
	if attempts != 3 {
		t.Errorf("call count = %d, want 3", attempts)
	}
}

func TestCallWithRetries_ShortCapAppliesFromFirstRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const retryCap = 10 * time.Millisecond
		var calls []time.Time
		err := CallWithRetries(t.Context(), "reporting outcome", retryCap, func() error {
			calls = append(calls, time.Now())
			if len(calls) < 3 {
				return errors.New("temporary outage")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 3 {
			t.Fatalf("calls = %d, want 3", len(calls))
		}
		for i := 1; i < len(calls); i++ {
			if delay := calls[i].Sub(calls[i-1]); delay != retryCap {
				t.Errorf("retry %d waited %s, want %s", i, delay, retryCap)
			}
		}
	})
}

func TestRecorderMasksAcrossRecordBoundary(t *testing.T) {
	for _, end := range []string{"", "\n"} {
		for _, secret := range []string{"private-credential", "private-" + strings.Repeat("x", protocol.MaxLineBytes) + "-credential"} {
			host := &capturedLog{}
			rec := newRecorder(t.Context(), job{Job: protocol.Job{MaskValues: []string{secret}}}, host)
			stream := rec.streamFor(io.Discard, 0, protocol.Out)
			for _, part := range []string{strings.Repeat("a", protocol.MaxLineBytes-8) + "private-", secret[8:] + "visible" + end} {
				if _, err := io.WriteString(stream, part); err != nil {
					t.Fatal(err)
				}
			}
			stream.flushPartialLine()
			rec.close()
			got := host.text.String()
			if strings.Contains(got, "private") || strings.Contains(got, "credential") || strings.Contains(got, "xxx") || !strings.HasSuffix(got, "visible") || !strings.Contains(got, Redacted) {
				t.Error("split credential not fully masked or unrelated text lost")
			}
		}
	}
}

type capturedLog struct {
	Host
	text strings.Builder
}

func (h *capturedLog) Log(_ context.Context, b protocol.Batch) error {
	for _, r := range b.Records {
		h.text.WriteString(r.Text)
	}
	return nil
}
