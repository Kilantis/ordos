package api

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"code.kilantis.com/ordos/internal/runlistprofile"
)

var runListProfileID atomic.Uint64

// serveProfiledRunList measures the router through the completed response.
// The ID links client latency to server timings without logging request data.
func (s *Server) serveProfiledRunList(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	trace := &runlistprofile.Trace{}
	id := runListProfileID.Add(1)
	w.Header().Set("X-Ordos-Run-Profile", strconv.FormatUint(id, 10))
	s.router.ServeHTTP(w, r.WithContext(runlistprofile.WithTrace(r.Context(), trace)))
	finished := time.Now()
	if trace.HandlerFinished.IsZero() {
		return
	}
	s.opts.Log.Info("run list timing",
		"id", id, "limit", trace.Limit, "count", trace.Count,
		"total_ns", finished.Sub(started).Nanoseconds(),
		"before_handler_ns", trace.HandlerStarted.Sub(started).Nanoseconds(),
		"handler_ns", trace.HandlerFinished.Sub(trace.HandlerStarted).Nanoseconds(),
		"after_handler_ns", finished.Sub(trace.HandlerFinished).Nanoseconds(),
		"store_ns", trace.Store.Nanoseconds(),
		"pool_acquire_ns", trace.Read.Acquire.Nanoseconds(),
		"begin_ns", trace.Read.Begin.Nanoseconds(),
		"commit_ns", trace.Read.Commit.Nanoseconds(),
		"run_sql_ns", trace.Duration(runlistprofile.RunRows).Nanoseconds(),
		"run_decode_ns", trace.Duration(runlistprofile.RunDecode).Nanoseconds(),
		"pipeline_sql_ns", trace.Duration(runlistprofile.PipelineRows).Nanoseconds(),
		"pipeline_assemble_ns", trace.Duration(runlistprofile.PipelineAssemble).Nanoseconds())
}
