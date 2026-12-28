package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/danielgtaylor/huma/v2"
)

// Standard HTTP locations for credentials and browser origin.
const (
	authorizationHeader = "Authorization"
	originHeader        = "Origin"
	bearerScheme        = "Bearer "
)

// contextKey prevents other packages from colliding with authenticated values.
type contextKey int

const (
	callerKey contextKey = iota
	jobKey
	// trialKey is set when the run a request names is a trial.
	trialKey
)

// CallerOf returns the authenticated operator attached by the user API guard.
func CallerOf(ctx context.Context) (access.Caller, bool) {
	caller, found := ctx.Value(callerKey).(access.Caller)
	return caller, found
}

// JobOf returns claims attached by the worker API guard.
func JobOf(ctx context.Context) (access.Job, bool) {
	job, found := ctx.Value(jobKey).(access.Job)
	return job, found
}

// identify authenticates a person, a service account, a federated identity or a
// running job. An error other than a Failure is unexpected.
func identify(ctx huma.Context, o Options) (access.Caller, error) {
	presented := bearerOf(ctx.Header(authorizationHeader))
	if job, err := o.Signer.Parse(presented, o.Now()); err == nil {
		return o.Jobs.IdentifyJob(ctx.Context(), job)
	}
	if o.Authentication != nil && presented == "" {
		return identifySession(ctx, o)
	}
	caller, err := access.Caller{}, error(Refuse(Forbidden, "invalid or expired credentials"))
	if o.Authenticator != nil {
		caller, err = o.Authenticator.Identify(ctx.Context(), presented, ctx.Header(originHeader))
		if errors.Is(err, access.ErrCredentials) {
			err = Refuse(Forbidden, "invalid or expired credentials")
		}
	}
	if err != nil && o.CLIAccess != nil {
		account, session, parseErr := o.Signer.ParseCLI(presented, o.Now())
		if parseErr == nil {
			caller, err = o.CLIAccess.AuthenticateCLI(ctx.Context(), account, session, o.Now())
			if errors.Is(err, access.ErrCredentials) {
				err = Refuse(Forbidden, "invalid or expired CLI credential")
			}
		}
	}
	if err != nil && o.Authentication != nil {
		account, session, parseErr := o.Signer.ParseService(presented, o.Now())
		if parseErr == nil {
			caller, err = o.Authentication.AuthenticateService(ctx.Context(), account, session, o.Now())
			caller.Origin = ctx.Header(originHeader)
			if errors.Is(err, access.ErrCredentials) {
				err = Refuse(Forbidden, "invalid or expired service credential")
			}
		}
	}
	return caller, err
}

// identifySession authenticates the browser session of a request's cookie.
func identifySession(ctx huma.Context, o Options) (access.Caller, error) {
	ctx.SetHeader("Cache-Control", "no-store")
	request := &http.Request{Header: http.Header{"Cookie": []string{ctx.Header("Cookie")}}}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		return access.Caller{}, Refuse(Forbidden, "a credential is required")
	}
	mutation := ctx.Method() != http.MethodGet && ctx.Method() != http.MethodHead && ctx.Method() != http.MethodOptions
	caller, err := o.Authentication.Authenticate(ctx.Context(), cookie.Value, ctx.Header("X-CSRF-Token"), true, mutation, o.Now())
	caller.Origin = ctx.Header(originHeader)
	caller.CSRF = access.SessionCSRF(cookie.Value)
	if err == nil && mutation {
		err = o.Guard.CheckOrigin(caller.Origin)
	}
	if errors.Is(err, access.ErrCredentials) || errors.Is(err, access.ErrForeignOrigin) {
		err = Refuse(Forbidden, "invalid session, CSRF token or origin")
	}
	return caller, err
}

// operatorGuard authenticates the caller, then checks the route's permission
// and origin. The calls of a job are recorded in its run, and every request of
// an authenticated caller in the audit. Routes without a specific permission
// still require authentication. Public routes are mounted outside this
// middleware.
//
// All errors use translateError: explicit failures preserve retry metadata, recognized
// errors are translated, and unexpected backend errors are logged and sanitized.
func operatorGuard(o Options) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		caller, err := identify(ctx, o)
		if err != nil {
			deny(ctx, o.Log, translateError(ctx.Context(), o.Log, "authenticate caller", err))
			return
		}
		ctx, tracked := track(ctx, o.Audit)
		defer func() {
			if caller.Proof == access.ByJobToken {
				recordJobCall(ctx, o, caller.Job, tracked.calls.Recorded())
			}
			auditRequest(ctx, o, callerRecord(caller), tracked)
		}()
		if caller.Proof == access.ByJobToken && len(caller.Roles) == 0 {
			deny(ctx, o.Log, Refuse(Forbidden, "the job needs a role to use the standard API"))
			return
		}
		// Some authenticators supply only assignments. Keep grants already
		// resolved in the same transaction as the caller's assignments.
		if caller.Grants == nil && o.Roles != nil {
			caller.Grants, err = o.Roles.ResolveGrants(ctx.Context(), caller.Roles)
			if err != nil {
				deny(ctx, o.Log, translateError(ctx.Context(), o.Log, "resolve caller permissions", err))
				return
			}
		}
		if want, protected := ctx.Operation().Metadata[permissionKey].(access.Permission); protected {
			if want.ForTrial() != want {
				trial, err := namesTrial(ctx, o)
				if err != nil {
					deny(ctx, o.Log, translateError(ctx.Context(), o.Log, "read the run", err))
					return
				}
				if trial {
					want = want.ForTrial()
					ctx = huma.WithValue(ctx, trialKey, true)
				}
			}
			if err := o.Guard.Check(caller, want); err != nil {
				deny(ctx, o.Log, translateError(ctx.Context(), o.Log, "authorize caller", err))
				return
			}
		}
		next(huma.WithValue(ctx, callerKey, caller))
	}
}

// namesTrial reports whether the run in the request's path is a trial. An
// unknown run is not: the route answers for it.
func namesTrial(ctx huma.Context, o Options) (bool, error) {
	id := ctx.Param("run")
	if id == "" {
		return false, nil
	}
	run, err := o.Engine.GetRun(ctx.Context(), id)
	if errors.Is(err, workflow.ErrNoRun) {
		return false, nil
	}
	return run.Spec.Trial != nil, err
}

// workerGuard admits a job to its own context: the execution in the path must be
// the one its token names, so changing the URL does not reach another job.
func workerGuard(o Options) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		job, err := o.Signer.Parse(bearerOf(ctx.Header(authorizationHeader)), o.Now())
		if err != nil {
			// Parse failures are invalid credentials, not internal server errors.
			deny(ctx, o.Log, Refuse(Forbidden, err.Error()))
			return
		}
		ctx, tracked := track(ctx, o.Audit)
		defer func() { auditRequest(ctx, o, jobRecord(job), tracked) }()
		if jobRunID := ctx.Param("jobRun"); jobRunID != job.Execution {
			deny(ctx, o.Log, Refusef(Forbidden,
				"job run %q does not match the job token", cutForMessage(jobRunID)))
			return
		}
		next(huma.WithValue(ctx, jobKey, job))
	}
}

// bearerOf extracts a bearer credential, matching the scheme case-insensitively
// as required by HTTP authentication. Other schemes return an empty credential.
func bearerOf(header string) string {
	if len(header) < len(bearerScheme) || !strings.EqualFold(header[:len(bearerScheme)], bearerScheme) {
		return ""
	}
	return strings.TrimSpace(header[len(bearerScheme):])
}

// deny writes a Failure directly so Huma does not rebuild it and drop args or
// details. Unexpected values, including nil, are logged and converted to an
// internal failure instead of exposing raw backend errors.
func deny(ctx huma.Context, log *slog.Logger, refused error) {
	failure, ok := refused.(*Failure)
	if !ok {
		log.LogAttrs(ctx.Context(), slog.LevelError, "request authorization failed",
			slog.String("method", ctx.Method()),
			slog.String("path", ctx.URL().Path),
			slog.Any("because", refused))
		failure = Refuse(Internal, "request authorization failed; see server logs")
	}
	ctx.SetHeader("Content-Type", "application/json")
	ctx.SetStatus(failure.GetStatus())
	// A response-write failure cannot be repaired by writing another response.
	_ = json.NewEncoder(ctx.BodyWriter()).Encode(failure)
}
