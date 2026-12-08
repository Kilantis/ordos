package main

import (
	"context"
	"io"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

// cachePort provides job access to ordos’s archive cache.
type cachePort struct{ server *server }

// OpenCache checks the attempt’s state and cache permissions.
func (p *cachePort) OpenCache(ctx context.Context, job access.Job, write bool) error {
	attempt, err := p.server.workflows.GetJobRun(ctx, job.Execution)
	if err != nil {
		return err
	}
	if attempt.Status.State.IsTerminal() {
		return api.Refuse(api.Forbidden, "the job has ended")
	}
	allowed := attempt.Spec.Job.Access.Read.Cache
	if write {
		allowed = attempt.Spec.Job.Access.Write.Cache
	}
	if !allowed {
		return api.Refuse(api.Forbidden, "this job cannot access the cache")
	}
	return nil
}

func (p *cachePort) Get(ctx context.Context, key string) (io.ReadCloser, int64, bool, error) {
	return p.server.cache.Get(ctx, key)
}

func (p *cachePort) Put(ctx context.Context, key string, content io.Reader, size int64, allowMissing bool) error {
	return p.server.cache.Put(ctx, key, content, size, allowMissing)
}
