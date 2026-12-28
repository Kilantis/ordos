package api

import (
	"context"
	"io"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// Ports expose the operations required by routes. They reuse workflow types
// except where a generic job declaration would leak unnecessary implementation
// details into the API. Worker messages reuse execution's wire types to avoid
// maintaining a second definition of records produced by the worker.

// Engine provides operator-facing workflow operations.
type Engine interface {
	// CreateRun uses the workflow's default priority when the request omits it.
	// Aggregation preserves the matching queued run's parameters.
	CreateRun(ctx context.Context, request workflow.RunRequest) (workflow.Run, error)
	GetRun(ctx context.Context, id string) (workflow.Run, error)
	ListRuns(ctx context.Context, q workflow.RunQuery) (workflow.Page[workflow.Run], error)
	CancelRun(ctx context.Context, id string) error
	ResumeRun(ctx context.Context, id string) error
	PauseRun(ctx context.Context, id string) error

	// ListAttempts omits the engine's generic job declaration from each attempt.
	ListAttempts(ctx context.Context, q workflow.JobRunQuery) (workflow.Page[JobRun], error)
	// ListRunHistory pages in append order. Timestamps can repeat and cannot
	// identify cursor positions. Do not load the entire history to return a page.
	ListRunHistory(ctx context.Context, runID string, q workflow.HistoryQuery) (workflow.Page[workflow.HistoryEntry], error)
	// StopStep stops the current step and ends the run as failed after draining.
	// Nil grace uses the run's captured setting. Explicit zero uses the runtime minimum.
	StopStep(ctx context.Context, runID, step string, grace *time.Duration) error

	PauseWorkflow(ctx context.Context, id string) error
	ResumeWorkflow(ctx context.Context, id string) error
	CancelWorkflowRuns(ctx context.Context, workflowID string) error

	GetStatus(ctx context.Context) (workflow.EngineStatus, error)
}

// Project controls admission of new work.
type Project interface {
	// Standby stops admission. Force also stops active work instead of draining it.
	Standby(ctx context.Context, force bool) error
	// Resume reopens admission without resetting counters or timestamps.
	Resume(ctx context.Context) error
}

// Logs reads job output from database rows or an archived object. Implementations
// choose by archive availability, not job completion, so failed archiving does
// not make a completed job's database log unreadable.
type Logs interface {
	ReadLog(ctx context.Context, executionID string, q LogQuery) (LogPage, error)
}

// TriggerCalls pages received trigger calls by cursor. Newly arriving calls
// must not shift page boundaries or duplicate rows, and implementations must
// not load all history.
type TriggerCalls interface {
	ListTriggerCalls(ctx context.Context, q TriggerCallQuery) (TriggerCallPage, error)
	GetTriggerCall(ctx context.Context, id string) (TriggerCall, error)
}

// Health reports component availability. A failed check is a down component,
// allowing the health endpoint to answer even when dependencies are unavailable.
type Health interface {
	Components(ctx context.Context) []Component
}

// Workers supplies ordosw binaries downloaded by containers during bootstrap.
type Workers interface {
	// ReadWorker returns installed binary bytes, which callers must not modify.
	// Unsupported architectures return an InvalidArgument Failure naming available
	// architectures so bootstrap scripts can report an actionable error.
	ReadWorker(ctx context.Context, arch string) ([]byte, error)
}

// CA supplies this project's generated root certificate. Read returns false
// when there is none to distribute: https is disabled, or the certificate in
// use came from the operator, whose trust is the operator's to distribute.
type CA interface {
	Read(ctx context.Context) (pem []byte, found bool)
}

// Jobs provides worker operations scoped to the execution named by its token.
type Jobs interface {
	// IdentifyJob makes a running job a caller of the standard API, with the
	// roles of its workflow and its own. It refuses a job that has ended. The
	// caller's Job is what the server knows of the execution.
	IdentifyJob(context.Context, access.Job) (access.Caller, error)
	// RecordCall adds a standard API request to the activity of the job's run.
	RecordCall(context.Context, access.Job, activity.Call) error
	// ReadSecret, ReadParameter and ReadVariable return a value the job's
	// declaration names, either injected or listed under access.read.
	ReadSecret(ctx context.Context, executionID, name string) (string, error)
	ReadParameter(ctx context.Context, executionID, name string) (string, error)
	ReadVariable(ctx context.Context, executionID, name string) (string, error)
	// Context returns run identity, captured languages and grants without reading knowledge entries.
	Context(ctx context.Context, executionID string) (corpus.JobContext, error)
	// Brief returns what ordos tells the agents of the job about it, or about its
	// whole workflow.
	Brief(ctx context.Context, executionID string, workflow bool) (string, error)
	// RenewToken authenticates a separate refresh credential, without an access token.
	RenewToken(ctx context.Context, executionID, refreshToken string) (protocol.JobToken, error)
	// Manifest returns job instructions and records the worker's first contact.
	Manifest(ctx context.Context, executionID string) (protocol.Job, error)
	// Resources returns a function that writes the archive of the resources the
	// job declares.
	Resources(ctx context.Context, executionID string) (func(io.Writer) error, error)
	// AcceptRecords validates against the stored attempt, records worker contact
	// and stores the batch idempotently. Terminal attempts may send late logs
	// until confirmed container completion closes their log.
	AcceptRecords(ctx context.Context, executionID string, batch protocol.Batch) error
	// SetAction accepts step output idempotently. Workers retry lost responses;
	// duplicate calls must not affect a later step.
	SetAction(ctx context.Context, executionID string, action Action) error
	// RecordOutcome records a validated outcome with exactly one of status or failed.
	// A repeated report is refused so the worker can stop retrying after a
	// lost response. Recording the outcome does not mark the attempt complete:
	// its container must stop first, and final log batches remain accepted.
	RecordOutcome(ctx context.Context, executionID string, outcome protocol.Outcome) error
}

// Authenticator identifies an operator and returns roles, proof type and origin.
// The API supplies the Authorization bearer credential and Origin header;
// credential storage and role resolution belong to the implementation.
//
// Unknown callers must return an error, not an empty Caller that would be
// mistaken for an authenticated caller lacking permission. A Failure is returned
// to the client with its retry metadata; other errors are logged and sanitized as
// internal failures, since dependency errors may disclose backend addresses.
type Authenticator interface {
	Identify(ctx context.Context, presented, origin string) (access.Caller, error)
}

// Action is the step output submitted by ordosw output action: transition name, optional
// next element identifier and body.
type Action = protocol.Action

// Manifest reuses execution's job instructions to keep producer and consumer aligned.
type Manifest = protocol.Job

// JobRun is an attempt without the engine's generic job declaration.
// Number counts attempts from one within a step entry. Re-entering a step resets
// attempt numbering, so StepEntry distinguishes otherwise identical job/number
// pairs. Entry values identify passages; their numeric distance has no meaning.
type JobRun struct {
	ID        string
	RunID     string
	StepName  string
	JobName   string
	StepEntry int
	Number    int
	Status    workflow.JobRunStatus
}

// LogQuery requests records at an absolute offset, clipped to retained history.
type LogQuery struct {
	After int
	Limit int
}

// LogPage contains a page of job log records.
type LogPage struct {
	// Records are in append order.
	Records []protocol.Record
	// First is the absolute offset of the first retained record.
	First int
	// Next is the absolute record offset to use as After for the next request.
	Next int
	// Closed means no new batches are accepted, even if archival is pending.
	Closed bool
	// Archived means the log is stored as an object and no more records will arrive.
	Archived bool
	// Removed means the lifecycle deleted the log.
	Removed bool
}

// TriggerCallQuery selects a page of received trigger calls.
type TriggerCallQuery struct {
	Search string
	Result string
	Limit  int
	Cursor string
}

// TriggerCallPage contains received trigger calls and an optional continuation cursor.
type TriggerCallPage struct {
	Items []TriggerCall
	// Next is empty at the end of the listing.
	Next string
}

// TriggerCall describes a received webhook request and its trigger results.
type TriggerCall struct {
	ID string    `json:"id" doc:"Received request ID."`
	At time.Time `json:"at" doc:"Request arrival time."`
	// Path and Headers describe the request after proof-header removal; Body
	// retains the original payload bytes.
	Endpoint  string              `json:"endpoint" doc:"Configured endpoint path that received the request; for an entry change, the ID of the entries trigger definition."`
	Path      string              `json:"path" doc:"Request path matched by the endpoint; empty for an entry change."`
	Headers   map[string][]string `json:"headers,omitempty" doc:"Recorded request headers after proof-header removal."`
	Body      []byte              `json:"body,omitempty" doc:"Original request body bytes."`
	Fault     string              `json:"fault,omitempty" doc:"Payload parsing failure, if any."`
	Triggered []TriggerOutcome    `json:"triggered" doc:"Trigger results in name order, one per subscribing workflow when matched. Empty if payload parsing failed."`
}

// TriggerOutcome records one trigger's evaluation and run request.
type TriggerOutcome struct {
	Trigger  string   `json:"trigger,omitempty" doc:"Endpoint trigger name. Absent from calls recorded before named triggers."`
	Workflow string   `json:"workflow" doc:"Subscribing workflow; empty for a nonmatch or a trigger without subscribers."`
	Matched  bool     `json:"matched" doc:"Whether the trigger condition matched."`
	Element  *Element `json:"element,omitempty" doc:"Selected element, present after successful identifier evaluation."`
	Step     string   `json:"step,omitempty" doc:"Requested starting step; omission selects the workflow default."`
	Event    string   `json:"event,omitempty" doc:"Requested event name, if any."`
	Run      string   `json:"run,omitempty" doc:"Created, aggregated or previously registered run ID, if available."`
	Fault    string   `json:"fault,omitempty" doc:"Trigger or run request failure. May coexist with a run ID when a later operation failed."`
}

// Component exposes only a component name and availability on the public health
// endpoint. Backend addresses, bucket names and paths must remain private.
type Component struct {
	Name string `json:"name" doc:"The component: db, storage, or a runner."`
	Up   bool   `json:"up" doc:"Whether the component is available. Runtime unavailability suspends new launches."`
}
