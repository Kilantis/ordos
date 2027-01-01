package main

import (
	"context"
	"time"
)

func (s *server) runObjectCleanup(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.objectCleanupOnce(ctx)
			}
		}
	}()
	return done
}

// cleanupPage bounds the unused files and revisions examined per sweep.
const cleanupPage = 1000

// objectCleanupOnce runs one maintenance sweep: what the lifecycle rules match,
// then unused files, unused memory and knowledge revisions and cache eviction.
// A nil store (as in a test server) skips its sweep.
func (s *server) objectCleanupOnce(ctx context.Context) {
	if s.items != nil {
		s.applyLifecycle(ctx)
	}
	if s.objects != nil {
		removed, err := s.objects.CollectUnused(ctx, cleanupPage)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused files failed", "reason", err)
		} else if removed > 0 {
			s.log.Info("removed unused files", "count", removed)
		}
	}
	if s.corpus != nil {
		dropped, err := s.corpus.CollectUnusedRevisions(ctx, cleanupPage)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused memory and knowledge revisions failed", "reason", err)
		} else if dropped > 0 {
			s.log.Info("removed unused memory and knowledge revisions", "count", dropped)
		}
	}
	if s.cache != nil {
		operational := s.operational()
		removed, err := s.cache.CollectUnused(ctx, operational.MaxCacheBytes(), operational.CacheMaxAge.AsDuration(), 100)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused cache archives failed", "reason", err)
		} else if removed > 0 {
			s.log.Info("removed unused cache archives", "count", removed)
		}
	}
}
