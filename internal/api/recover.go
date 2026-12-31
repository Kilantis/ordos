package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"
)

// recovering logs panics with method, path and stack, and writes a structured
// failure if the response has not started. Router-level registration also covers
// unmatched routes. Re-panic http.ErrAbortHandler to preserve net/http's explicit
// request-abort behavior rather than replacing it with a response.
func recovering(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response := &responseWriter{ResponseWriter: w, received: time.Now()}
			defer func() {
				panicValue := recover()
				if panicValue == nil {
					return
				}
				if panicValue == http.ErrAbortHandler {
					panic(panicValue)
				}
				log.LogAttrs(r.Context(), slog.LevelError, "request handler panicked",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Any("raised", panicValue),
					slog.String("stack", string(debug.Stack())))
				writePanicResponse(response)
			}()
			next.ServeHTTP(response, r)
		})
	}
}

// writePanicResponse hides the panic value, which may contain internal details. Once a
// response starts, neither its status nor partial body can be safely replaced;
// appending a JSON failure would corrupt the original response.
func writePanicResponse(w *responseWriter) {
	if w.started {
		panic(http.ErrAbortHandler)
	}
	// A handler may have prepared archive headers before failing to open its
	// body. Those headers must not describe or cache the replacement JSON.
	for _, name := range []string{"Set-Cookie", "Location", "Content-Length", "Content-Encoding", "Content-Disposition", "Content-Range", "ETag", "Last-Modified", "Trailer"} {
		w.Header().Del(name)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeFailure(w, Refuse(Internal, "request failed; see server logs"))
}

// writeFailure writes errors outside the typed-handler path, including router
// rejections and recovered panics.
func writeFailure(w http.ResponseWriter, refused *Failure) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(refused.status)
	// A response-write failure cannot be repaired by writing another response.
	_ = json.NewEncoder(w).Encode(refused)
}

// responseWriter tracks response commitment so recovery can avoid a second
// response. The Server-Timing header it adds gives the time the server took
// before answering, which browsers show apart from the network time.
type responseWriter struct {
	http.ResponseWriter
	received time.Time
	started  bool
}

// start records that the response has started and stamps its server time.
func (w *responseWriter) start() {
	if w.started {
		return
	}
	w.started = true
	elapsed := float64(time.Since(w.received).Microseconds()) / 1000
	w.Header().Set("Server-Timing", "app;dur="+strconv.FormatFloat(elapsed, 'f', 1, 64))
}

// WriteHeader records that the response has started.
func (w *responseWriter) WriteHeader(status int) {
	if status >= http.StatusOK {
		w.start()
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write starts the response if headers have not been sent explicitly.
func (w *responseWriter) Write(buffer []byte) (int, error) {
	w.start()
	return w.ResponseWriter.Write(buffer)
}

// FlushError commits headers even when no body bytes have been written yet.
func (w *responseWriter) FlushError() error {
	w.start()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach underlying capabilities such as Flush.
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
