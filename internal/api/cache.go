package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/blobstore"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// ResourceCache authorizes jobs and stores replaceable cache archives.
type ResourceCache interface {
	// OpenCache returns the identity from the authorized attempt. The attempt named by
	// job.Execution must exist and not have ended, and its captured Access
	// grant must include cache read (write=false) or cache write (write=true).
	OpenCache(ctx context.Context, job access.Job, write bool) (access.Job, error)
	// Get opens the archive stored under key. found is false, with a nil
	// reader and no error, when nothing has ever been pushed under key.
	Get(ctx context.Context, key string) (content io.ReadCloser, size int64, found bool, err error)
	// Put atomically replaces whatever was previously stored under key.
	// Fails with blobstore.ErrNotFound unless the key already exists, or
	// allowMissing is set to create it. What the job of a trial sends is
	// accepted and not kept.
	Put(ctx context.Context, job access.Job, key string, content io.Reader, size int64, allowMissing bool) error
}

type cacheKeyInput struct {
	JobRunID string `path:"jobRun" doc:"Job run ID matching the job token."`
	Key      string `path:"key" minLength:"1" maxLength:"1024" doc:"Caller-composed cache key."`
}

// cacheWriteInput declares its own path fields rather than embedding
// cacheKeyInput: huma does not bind path parameters through a promoted field
// on a type that also implements Resolve.
type cacheWriteInput struct {
	JobRunID     string `path:"jobRun" doc:"Job run ID matching the job token."`
	Key          string `path:"key" minLength:"1" maxLength:"1024" doc:"Caller-composed cache key."`
	AllowMissing bool   `query:"allowMissing"`
	body         io.ReadCloser
	size         int64
}

func (in *cacheWriteInput) Resolve(ctx huma.Context) []error {
	req, _ := humachi.Unwrap(ctx)
	in.body, in.size = req.Body, req.ContentLength
	return nil
}

// mountCache registers the job-facing cache routes. Cache may be absent from
// a deployment, same as Objects.
func (s *Server) mountCache(group huma.API) {
	if s.opts.Cache == nil {
		return
	}
	huma.Register(group, huma.Operation{
		OperationID: "job-read-cache",
		Summary:     "Download a cache archive",
		Description: "Download the whole archive stored under a job-composed cache key. A key nothing has been pushed under, or since evicted, is a clean miss (404), not a server error.",
		Method:      http.MethodGet,
		Path:        "/{jobRun}/cache/{key}",
		Errors:      refusals,
		Responses:   map[string]*huma.Response{"200": {Description: "Archive bytes.", Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}},
	}, s.readCacheContent)
	huma.Register(group, huma.Operation{
		OperationID:   "job-write-cache",
		Summary:       "Publish a cache archive",
		Description:   "Trial uploads are discarded. For published runs this fails with 404 unless the key already exists, or allowMissing=true is given to create it. Concurrent pushes to the same key leave exactly one complete archive (last writer wins); there is no version precondition or conflict rejection.",
		Method:        http.MethodPut,
		Path:          "/{jobRun}/cache/{key}",
		MaxBodyBytes:  -1,
		DefaultStatus: http.StatusNoContent,
		Errors:        append([]int{http.StatusRequestEntityTooLarge}, refusals...),
		RequestBody:   &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}},
	}, s.writeCacheContent)
}

// cacheAuthorize checks the calling job’s cache permission.
func (s *Server) cacheAuthorize(ctx context.Context, write bool) (access.Job, error) {
	job, ok := JobOf(ctx)
	if !ok {
		return access.Job{}, Refuse(Forbidden, "a job is required")
	}
	return s.opts.Cache.OpenCache(ctx, job, write)
}

func (s *Server) readCacheContent(ctx context.Context, in *cacheKeyInput) (*huma.StreamResponse, error) {
	if _, err := s.cacheAuthorize(ctx, false); err != nil {
		return nil, s.cacheError(ctx, err)
	}
	body, size, found, err := s.opts.Cache.Get(ctx, in.Key)
	if err != nil {
		return nil, s.cacheError(ctx, err)
	}
	if !found {
		return nil, Refuse(NotFound, "cache entry not found")
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		defer body.Close()
		out.SetHeader("Content-Type", "application/octet-stream")
		out.SetHeader("Cache-Control", "no-store")
		out.SetHeader("Content-Length", strconv.FormatInt(size, 10))
		out.SetHeader("X-Content-Type-Options", "nosniff")
		out.SetStatus(http.StatusOK)
		if _, err := io.Copy(out.BodyWriter(), body); err != nil {
			s.opts.Log.Warn("cache download interrupted", "error", err)
			panic(http.ErrAbortHandler)
		}
	}}, nil
}

func (s *Server) writeCacheContent(ctx context.Context, in *cacheWriteInput) (*emptyResponse, error) {
	job, err := s.cacheAuthorize(ctx, true)
	if err != nil {
		return nil, s.cacheError(ctx, err)
	}
	limit := s.artifactLimit()
	if in.size > limit {
		return nil, failureOf(http.StatusRequestEntityTooLarge, "archive exceeds the configured storage size limit")
	}
	body := &uploadBody{ReadCloser: http.MaxBytesReader(nil, in.body, limit)}
	err = s.opts.Cache.Put(ctx, job, in.Key, body, in.size, in.AllowMissing)
	if body.tooLarge {
		return nil, failureOf(http.StatusRequestEntityTooLarge, "archive exceeds the configured storage size limit")
	}
	if err != nil {
		return nil, s.cacheError(ctx, err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) cacheError(ctx context.Context, err error) error {
	if errors.Is(err, blobstore.ErrNotFound) {
		return Refuse(NotFound, "cache entry not found")
	}
	return translateError(ctx, s.opts.Log, "access cache", err)
}
