package worker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
)

// transcript delivers the conversation of one command. The numbers of the
// messages let the host recognise those it already has, so a batch that was not
// acknowledged is sent again with what followed it.
type transcript struct {
	recorder *recorder

	// sendMu permits one batch in flight.
	sendMu sync.Mutex

	mu sync.Mutex
	// batch holds what the host has not acknowledged.
	batch conversations.Batch
	bytes int64
	// changes counts the changes of batch, and sent those the host has.
	changes, sent int
	// failing is when the host began to fail, or zero when it answers.
	failing time.Time
	refused bool
}

func (w *recorder) newTranscript(command int) *transcript {
	t := &transcript{recorder: w, batch: conversations.Batch{Command: command, First: 1}}
	w.transcripts = append(w.transcripts, t)
	return t
}

// add keeps a message and delivers a full batch.
func (t *transcript) add(message conversations.Message) {
	full := false
	t.change(func(batch *conversations.Batch) {
		batch.Messages = append(batch.Messages, message)
		t.bytes += message.Size()
		full = t.bytes >= conversations.MaxBatchBytes || len(batch.Messages) >= conversations.MaxBatchMessages
	})
	if full {
		t.send(t.recorder.ctx)
	}
}

func (t *transcript) change(change func(*conversations.Batch)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.refused {
		change(&t.batch)
		t.changes++
	}
}

func (t *transcript) pending() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.changes > t.sent
}

// next returns a bounded batch and the count of changes the host has once it
// accepts it.
func (t *transcript) next() (batch conversations.Batch, changes int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	batch = t.batch
	count, bytes := 0, int64(0)
	for count < len(batch.Messages) && count < conversations.MaxBatchMessages && bytes < conversations.MaxBatchBytes {
		bytes += batch.Messages[count].Size()
		count++
	}
	if count < len(batch.Messages) {
		// The reason ends the conversation, so it goes with the last message.
		batch.Messages, batch.StopReason = batch.Messages[:count], ""
		return batch, t.sent
	}
	batch.Messages = slices.Clone(batch.Messages)
	return batch, t.changes
}

const (
	// deliveryTimeout bounds one delivery, which can hold the output of the
	// command.
	deliveryTimeout = 3 * time.Second
	// deliveryPatience is how long the host may fail before the conversation is
	// given up. A server that restarts comes back sooner, and a job does not wait
	// longer for its conversation.
	deliveryPatience = 2 * time.Minute
)

// send delivers one batch. What a failing host has not acknowledged is kept for
// the next delivery. The job goes on without its conversation when the host
// refuses it or fails for too long.
func (t *transcript) send(ctx context.Context) {
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	if !t.pending() {
		return
	}
	batch, changes := t.next()
	if batch.Messages == nil {
		batch.Messages = []conversations.Message{}
	}
	started := time.Now()
	delivery, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	err := CallWithRetries(delivery, "sending a conversation", t.recorder.maxRetryDelay, func() error { return t.recorder.host.Converse(delivery, batch) })
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil && !errors.Is(err, ErrPermanentRejection) {
		if t.failing.IsZero() {
			t.failing = started
		}
		if ctx.Err() != nil || time.Since(t.failing) < deliveryPatience {
			return
		}
	}
	if err != nil {
		t.refused, t.batch, t.sent = true, conversations.Batch{}, t.changes
		t.recorder.mu.Lock()
		defer t.recorder.mu.Unlock()
		fmt.Fprintln(t.recorder.errs, t.recorder.maskText(fmt.Sprintf("the conversation is no longer collected: %v", err)))
		return
	}
	t.failing = time.Time{}
	for _, message := range batch.Messages {
		t.bytes -= message.Size()
	}
	t.batch.Messages = slices.Clone(t.batch.Messages[len(batch.Messages):])
	t.batch.First += int64(len(batch.Messages))
	t.sent = changes
}

// sendTranscripts delivers one batch of each conversation.
func (w *recorder) sendTranscripts(ctx context.Context) {
	for _, one := range w.transcripts {
		one.send(ctx)
	}
}

// flushTranscripts delivers all that the conversations hold.
func (w *recorder) flushTranscripts(ctx context.Context) {
	for _, one := range w.transcripts {
		for one.pending() && ctx.Err() == nil {
			one.send(ctx)
		}
	}
}
