// Package workflow schedules workflow runs within an ordos project's job capacity.
// It persists progress through Store and passes opaque job specifications to
// Runtime. Callers drive scheduling with RunScheduler; the engine starts no timer.
package workflow

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Config sets project-wide scheduling capacity and time limits.
type Config struct {
	// MaxConcurrentJobs limits concurrent jobs outside the reserved slot.
	MaxConcurrentJobs int
	// StopGracePeriod is the time allowed for graceful shutdown before a job is killed.
	StopGracePeriod Duration
	// Limits bounds the duration of each execution stage.
	Limits         Limits
	TechnicalRetry RetryPolicy
}

// Engine advances workflow runs. Concurrent calls are safe: scheduling state
// lives in the store, whose conditional writes and indexes resolve races.
type Engine[J any] struct {
	runtime  Runtime[J]
	store    Store[J]
	cfg      Config
	configMu sync.RWMutex
	// now supplies all persisted timestamps and can be replaced in tests.
	now func() time.Time
}

// New returns an engine using runtime, store, and the supplied configuration.
func New[J any](runtime Runtime[J], store Store[J], cfg Config) *Engine[J] {
	return &Engine[J]{runtime: runtime, store: store, cfg: cfg, now: time.Now}
}

// Configure applies capacity immediately. Started runs and attempts retain the
// limits and grace captured in their store at admission to execution.
func (e *Engine[J]) Configure(cfg Config) { e.configMu.Lock(); e.cfg = cfg; e.configMu.Unlock() }
func (e *Engine[J]) config() Config       { e.configMu.RLock(); defer e.configMu.RUnlock(); return e.cfg }

func (e *Engine[J]) JobRunConfig(ctx context.Context, id string) (Config, error) {
	cfg, found, err := e.store.GetJobRunConfig(ctx, id)
	if err != nil {
		return Config{}, err
	}
	if !found {
		cfg = e.config()
	}
	return cfg, nil
}

func (e *Engine[J]) runConfig(ctx context.Context, id string) (Config, error) {
	cfg, found, err := e.store.GetRunConfig(ctx, id)
	if err != nil {
		return Config{}, err
	}
	if !found {
		cfg = e.config()
	}
	return cfg, nil
}

// EngineStatus describes project-wide scheduling state.
type EngineStatus struct {
	Paused      bool
	Capacity    int
	JobsRunning int
	RunsRunning int
	RunsQueued  int
}

// Pause stops the scheduler from starting ordinary work. Running jobs and
// workflows that use the reserved slot are unaffected.
func (e *Engine[J]) Pause(ctx context.Context) error {
	if err := e.store.SetPaused(ctx, true, e.now()); err != nil {
		return fmt.Errorf("pausing the engine: %w", err)
	}
	return nil
}

// Resume allows the engine to start work again.
func (e *Engine[J]) Resume(ctx context.Context) error {
	if err := e.store.SetPaused(ctx, false, e.now()); err != nil {
		return fmt.Errorf("resuming the engine: %w", err)
	}
	return nil
}

// GetStatus returns the pause state, capacity, and active and queued counts.
func (e *Engine[J]) GetStatus(ctx context.Context) (EngineStatus, error) {
	paused, err := e.store.IsPaused(ctx)
	if err != nil {
		return EngineStatus{}, fmt.Errorf("reading whether the engine is paused: %w", err)
	}
	// A slot remains occupied from the creating state until a terminal state.
	takenSlots, err := e.store.ListTakenSlots(ctx)
	if err != nil {
		return EngineStatus{}, fmt.Errorf("reading occupied job slots: %w", err)
	}
	runCounts, err := e.store.CountRuns(ctx, []RunState{RunRunning, RunQueued})
	if err != nil {
		return EngineStatus{}, fmt.Errorf("counting the runs: %w", err)
	}
	return EngineStatus{
		Paused:      paused,
		Capacity:    e.config().MaxConcurrentJobs,
		JobsRunning: len(takenSlots),
		RunsRunning: runCounts[RunRunning],
		RunsQueued:  runCounts[RunQueued],
	}, nil
}

// ListRunHistory returns a page of a run's history.
func (e *Engine[J]) ListRunHistory(ctx context.Context, runID string, q HistoryQuery) (Page[HistoryEntry], error) {
	if err := checkLimit(q.Limit); err != nil {
		return Page[HistoryEntry]{}, err
	}
	page, err := e.store.ListHistory(ctx, runID, q)
	if err != nil {
		return Page[HistoryEntry]{}, fmt.Errorf("reading the history of the run %s: %w", runID, err)
	}
	return page, nil
}

// newID generates a random run or attempt identifier, independent of mutable
// project names. rand.Text supplies at least 128 bits of randomness, making
// collisions unlikely without coordination between servers. Lowercase output
// is suitable for runtimes that use the identifier as a hostname.
func newID() string { return strings.ToLower(rand.Text()) }
