package main

import (
	"context"
	"sync"
	"sync/atomic"

	"code.kilantis.com/ordos/internal/configuration"
	configurationstore "code.kilantis.com/ordos/internal/configuration/store"
	"code.kilantis.com/ordos/internal/runner"
)

// runtimeSettings serializes persistence and local application of operator edits.
type runtimeSettings struct {
	mu      sync.Mutex
	current atomic.Pointer[configuration.Settings]
	store   *configurationstore.Store
	server  *server
	// A replacement must stop the current sweep before committing new rules.
	cancelSweep context.CancelFunc
}

func (r *runtimeSettings) Get(ctx context.Context) (configuration.Settings, error) {
	return r.current.Load().Clone(), nil
}
func (r *runtimeSettings) Patch(ctx context.Context, patch configuration.Patch) (configuration.Settings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if patch.Lifecycle != nil && patch.Lifecycle.Rules != nil && r.cancelSweep != nil {
		r.cancelSweep()
	}
	next, err := r.store.Patch(ctx, patch)
	if err != nil {
		return configuration.Settings{}, err
	}
	r.server.engine.Configure(next.WorkflowConfig())
	if err := runner.ConfigureCleanupTimeout(r.server.runner, next.CleanupTimeout.AsDuration()); err != nil {
		return configuration.Settings{}, err
	}
	r.current.Store(&next)
	r.server.wake()
	return next.Clone(), nil
}

func (s *server) operational() configuration.Settings {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().Clone()
	}
	return configuration.Defaults()
}

func (s *server) artifactLimit() int64 {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().MaxArtifactBytes()
	}
	return configuration.Defaults().MaxArtifactBytes()
}
func (s *server) fileLabelsLimit() int64 {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().MaxFileLabelsBytes()
	}
	return configuration.Defaults().MaxFileLabelsBytes()
}
func (s *server) logLimit() int64 {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().MaxRunLogBytes()
	}
	return configuration.Defaults().MaxRunLogBytes()
}

// beginSweep registers the single maintenance worker while reading its settings,
// so a replacement cannot race the start of a sweep.
func (r *runtimeSettings) beginSweep(ctx context.Context) (context.Context, context.CancelFunc, *configuration.Settings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	r.cancelSweep = cancel
	return ctx, cancel, r.current.Load()
}
