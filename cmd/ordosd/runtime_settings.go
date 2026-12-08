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
}

func (r *runtimeSettings) Get(ctx context.Context) (configuration.Settings, error) {
	return r.current.Load().Clone(), nil
}
func (r *runtimeSettings) Patch(ctx context.Context, patch configuration.Patch) (configuration.Settings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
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
func (s *server) objectMetadataLimit() int64 {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().MaxObjectMetadataBytes()
	}
	return configuration.Defaults().MaxObjectMetadataBytes()
}
func (s *server) logLimit() int64 {
	if s.runtimeSettings != nil {
		return s.runtimeSettings.current.Load().MaxRunLogBytes()
	}
	return configuration.Defaults().MaxRunLogBytes()
}
