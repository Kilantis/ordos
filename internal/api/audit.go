package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/audit"
	"github.com/danielgtaylor/huma/v2"
)

// Audit keeps the records of requests and lists them.
type Audit interface {
	Recorder() audit.Recorder
	List(context.Context, audit.Filter) (audit.Page, error)
}

// auditKey stores in an operation's metadata the class of its requests when
// neither its permission nor its method tells it, or unaudited.
const auditKey = "ordos.audit"

// unaudited marks requests a program repeats while nothing happens, and those
// a worker makes to run its job.
const unaudited audit.Class = ""

func auditedAs(class audit.Class) map[string]any { return map[string]any{auditKey: class} }

// tracking is what handlers and stores noted about a request.
type tracking struct {
	calls   *activity.Tracked
	request *audit.Request
	save    audit.Recorder
}

func track(ctx huma.Context, store Audit) (huma.Context, tracking) {
	inner, calls := activity.Track(ctx.Context())
	inner, request := audit.Track(inner)
	tracked := tracking{calls: calls, request: request}
	if store != nil && ctx.Operation().Metadata[auditKey] != unaudited {
		tracked.save = store.Recorder()
	}
	return huma.WithContext(ctx, inner), tracked
}

// callerRecord starts the record of a caller of the standard API.
func callerRecord(caller access.Caller) audit.Record {
	if caller.Proof == access.ByJobToken {
		record := jobRecord(caller.Job)
		record.Principal = caller.ID
		return record
	}
	principal := caller.ID
	if caller.Proof == access.ByServiceToken {
		principal = access.AccountPrincipal(access.BindingService, caller.ID)
	}
	return audit.Record{Principal: principal, Proof: string(caller.Proof)}
}

// jobRecord starts the record of a job that uses its context.
func jobRecord(job access.Job) audit.Record {
	return audit.Record{Principal: access.WorkflowPrincipal(job.Workflow, job.Name), Proof: string(access.ByJobToken), RunID: job.Run, JobRunID: job.Execution}
}

// auditRequest completes the record of an answered request and keeps it.
func auditRequest(ctx huma.Context, o Options, record audit.Record, tracked tracking) {
	op := ctx.Operation()
	class, fixed := op.Metadata[auditKey].(audit.Class)
	if tracked.save == nil {
		return
	}
	record.Status = ctx.Status()
	if record.Status == 0 {
		// The handler panicked before it answered.
		record.Status = http.StatusInternalServerError
	}
	permission, protected := op.Metadata[permissionKey].(access.Permission)
	switch {
	case record.Status == http.StatusForbidden || tracked.calls.Unretained():
		record.Class = audit.Refusals
	case tracked.request.ReadOnly():
		record.Class = audit.Reads
	case fixed:
		record.Class = class
	case protected && !permission.Changes(), ctx.Method() == http.MethodGet, ctx.Method() == http.MethodHead:
		record.Class = audit.Reads
	default:
		record.Class = audit.Writes
	}
	record.Operation, record.Method, record.Path = op.OperationID, ctx.Method(), readablePath(ctx)
	// Even a rejected request can carry credentials or search terms in
	// undeclared parameters. Keep only the operation's declared write options.
	if ctx.URL().RawQuery != "" && record.Class != audit.Reads && record.Method != http.MethodGet && record.Method != http.MethodHead {
		query := url.Values{}
		for _, param := range op.Parameters {
			if param.In == "query" {
				if value := ctx.Query(param.Name); value != "" {
					query.Set(param.Name, value)
				}
			}
		}
		if len(query) > 0 {
			record.Path += "?" + query.Encode()
		}
	}
	record.Objects = tracked.request.Objects()
	record.At = o.Now()
	// The client may be gone.
	if err := tracked.save(context.WithoutCancel(ctx.Context()), record); err != nil {
		o.Log.LogAttrs(ctx.Context(), slog.LevelError, "keeping an audit record failed",
			slog.Any("record", record), slog.Any("because", err))
	}
}

type signInKey struct{}

// Public sign-in routes learn the caller only after authentication succeeds.
func (s *Server) auditSignIn(ctx huma.Context, next func(huma.Context)) {
	ctx, tracked := track(ctx, s.opts.Audit)
	var caller access.Caller
	next(huma.WithValue(ctx, signInKey{}, &caller))
	if caller.ID != "" && ctx.Status() == http.StatusOK {
		auditRequest(ctx, s.opts, callerRecord(caller), tracked)
	}
}

func signedIn(ctx context.Context, account string, proof access.Proof) {
	caller := ctx.Value(signInKey{}).(*access.Caller)
	caller.ID, caller.Proof = account, proof
}

type auditInput struct {
	Class     audit.Class `query:"class" enum:"reads,writes,refusals"`
	Principal string      `query:"principal" maxLength:"2048" doc:"The caller, written as in a role assignment."`
	Operation string      `query:"operation" maxLength:"200" doc:"The operation's identifier in the OpenAPI document."`
	Run       string      `query:"run" maxLength:"200" doc:"Select the requests of the jobs of this run."`
	JobRun    string      `query:"jobRun" maxLength:"200"`
	Text      string      `query:"text" maxLength:"512" doc:"Match part of the path or of the path of a changed object, in any case."`
	From      time.Time   `query:"from" doc:"Inclusive RFC3339 timestamp."`
	To        time.Time   `query:"to" doc:"Exclusive RFC3339 timestamp."`
	PageSize  int         `query:"pageSize" default:"50" minimum:"1" maximum:"1000"`
	PageToken string      `query:"pageToken" doc:"The nextPageToken of the previous page of the same list."`
}

func (s *Server) mountAudit(group huma.API) {
	if s.opts.Audit == nil {
		return
	}
	mount(group, access.AuditList, huma.Operation{
		OperationID: "list-audit", Summary: "List the recorded requests",
		Description: "Return the requests authenticated callers made, newest first. The settings choose which classes are recorded: reads, writes and refusals.",
		Method:      http.MethodGet, Path: "/audit", Errors: refusals,
	}, s.listAudit)
}

func (s *Server) listAudit(ctx context.Context, in *auditInput) (*bodyOutput[pageOf[audit.Record]], error) {
	// The page size may change between pages.
	query := *in
	query.PageToken, query.PageSize = "", 0
	binding := queryDigest(query)
	position, err := decodeCursor(in.PageToken, binding)
	if err != nil {
		return nil, err
	}
	filter := audit.Filter{Class: in.Class, Principal: in.Principal, Operation: in.Operation, RunID: in.Run, JobRunID: in.JobRun, Text: in.Text, From: in.From, To: in.To, Limit: in.PageSize}
	if position != "" {
		if filter.Before, err = strconv.ParseInt(position, 10, 64); err != nil || filter.Before < 1 {
			return nil, Refuse(InvalidArgument, "pageToken is not a page of this list")
		}
	}
	page, err := s.opts.Audit.List(ctx, filter)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list the audit", err)
	}
	result := pageOf[audit.Record]{Items: page.Records}
	if page.Next > 0 {
		result.NextPageToken = encodeCursor(binding, strconv.FormatInt(page.Next, 10))
	}
	return body(result), nil
}
