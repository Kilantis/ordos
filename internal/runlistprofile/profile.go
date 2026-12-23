// Package runlistprofile records opt-in timings for one GET /runs request.
package runlistprofile

import (
	"context"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

type Phase uint8

const (
	Untracked Phase = iota
	RunRows
	RunDecode
	PipelineRows
	PipelineAssemble
	phaseCount
)

type Trace struct {
	Read            db.ReadTiming
	HandlerStarted  time.Time
	HandlerFinished time.Time
	Store           time.Duration
	Limit           int
	Count           int

	durations [phaseCount]time.Duration
	previous  Phase
	at        time.Time
}

type traceKey struct{}

func WithTrace(ctx context.Context, trace *Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, trace)
}

func From(ctx context.Context) *Trace {
	trace, _ := ctx.Value(traceKey{}).(*Trace)
	return trace
}

// Mark ends the previous phase and starts the next. Untracked pauses the timer.
func (t *Trace) Mark(phase Phase) {
	if t == nil {
		return
	}
	now := time.Now()
	if t.previous != Untracked {
		t.durations[t.previous] += now.Sub(t.at)
	}
	t.previous, t.at = phase, now
}

func (t *Trace) Duration(phase Phase) time.Duration { return t.durations[phase] }
