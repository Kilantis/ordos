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

// objectCleanupOnce runs one maintenance sweep over unused objects, unused
// knowledge entry and memory revisions and cache eviction. A nil store (as in a test
// server) skips its sweep.
func (s *server) objectCleanupOnce(ctx context.Context) {
	if s.objects != nil {
		removed, err := s.objects.CollectUnused(ctx, 100)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused objects failed", "reason", err)
		} else if removed > 0 {
			s.log.Info("removed unused objects", "count", removed)
		}
	}
	if s.memories != nil {
		removed, err := s.memories.CollectUnusedRevisions(ctx, 100)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused memory revisions failed", "reason", err)
		} else if removed > 0 {
			s.log.Info("removed unused memory revisions", "count", removed)
		}
	}
	if s.knowledge != nil {
		removed, err := s.knowledge.CollectUnusedRevisions(ctx, 100)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning unused knowledge entry revisions failed", "reason", err)
		} else if removed > 0 {
			s.log.Info("removed unused knowledge entry revisions", "count", removed)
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
