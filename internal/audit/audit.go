// Package audit records who called the API and with what result. The activity
// of a run describes what its jobs did to each item; an audit record describes
// one request, whoever made it.
package audit

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

var ErrInvalid = errors.New("invalid audit request")

// Class groups the requests a project may choose to record.
type Class string

const (
	Reads  Class = "reads"
	Writes Class = "writes"
	// Refusals are the requests a caller may not make, whether they read or
	// write, and the writes of a job that are not retained.
	Refusals Class = "refusals"
)

// Classes lists the classes in the order they are written.
func Classes() []Class { return []Class{Reads, Writes, Refusals} }

func (c Class) Valid() bool { return slices.Contains(Classes(), c) }

// Record is one request of an authenticated caller.
type Record struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at" doc:"When the request ended."`
	Class     Class     `json:"class" enum:"reads,writes,refusals"`
	Principal string    `json:"principal" doc:"The caller, written as in a role assignment."`
	Proof     string    `json:"proof" doc:"How the caller was authenticated, such as session or job-token."`
	Operation string    `json:"operation" doc:"The operation's identifier in the OpenAPI document."`
	Method    string    `json:"method"`
	Path      string    `json:"path" doc:"The path below /api/v1, with file and entry keys decoded, and declared query options for writes and refused mutations."`
	Status    int       `json:"status" doc:"The HTTP status of the answer."`
	RunID     string    `json:"runId,omitempty" doc:"The run of a calling job."`
	JobRunID  string    `json:"jobRunId,omitempty" doc:"The calling job."`
	Objects   []string  `json:"objects,omitempty" doc:"The paths of what the request created or changed, when its own path does not name them."`
}

type requestKey struct{}

// Request collects what the handler of a request knows and its path and method
// do not say.
type Request struct {
	mu       sync.Mutex
	objects  []string
	readOnly bool
}

// Objects returns what the request changed, in the order it did.
func (r *Request) Objects() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.objects)
}

// ReadOnly reports whether the request only read.
func (r *Request) ReadOnly() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.readOnly
}

// Track returns a context in which Changed and OnlyRead describe the request.
func Track(ctx context.Context) (context.Context, *Request) {
	request := &Request{}
	return context.WithValue(ctx, requestKey{}, request), request
}

// Changed notes the path of an object the current request created or changed
// and that its own path does not name.
func Changed(ctx context.Context, path string) {
	if request, found := ctx.Value(requestKey{}).(*Request); found {
		request.mu.Lock()
		defer request.mu.Unlock()
		request.objects = append(request.objects, path)
	}
}

// OnlyRead notes that the current request changes nothing, such as a dry run.
func OnlyRead(ctx context.Context) {
	if request, found := ctx.Value(requestKey{}).(*Request); found {
		request.mu.Lock()
		defer request.mu.Unlock()
		request.readOnly = true
	}
}
