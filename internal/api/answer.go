package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/danielgtaylor/huma/v2"
)

// translateError centralizes component-error translation. Existing Failure values
// retain their metadata; recognized errors receive stable API codes. Unexpected
// errors are logged with request context and sanitized, since backend messages
// may contain private addresses or paths.
func translateError(ctx context.Context, log *slog.Logger, operation string, err error) error {
	if err == nil {
		return nil
	}
	var already *Failure
	if errors.As(err, &already) {
		return already
	}
	if errors.Is(err, reporting.ErrInvalidCursor) {
		return Refuse(InvalidArgument, reporting.ErrInvalidCursor.Error())
	}
	if failure := translateAccessError(err); failure != nil {
		return failure
	}
	if failure := translateProjectError(err); failure != nil {
		return failure
	}
	if failure := translateWorkflowError(err); failure != nil {
		return failure
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		// Cancellation is informational rather than evidence of a broken server.
		// A disconnected client may no longer receive this response.
		log.LogAttrs(ctx, slog.LevelInfo, "request cancelled or timed out",
			slog.String("doing", operation), slog.String("because", err.Error()))
		return Refuse(Internal, "request cancelled or timed out")
	}
	log.LogAttrs(ctx, slog.LevelError, "request failed",
		slog.String("doing", operation), slog.String("because", err.Error()))
	return Refuse(Internal, "failed to "+operation+"; see server logs")
}

// translateAccessError translates recognized access errors. Only authenticated
// callers denied a permission receive that permission's name; origin, domain
// and token rejections occur before permission checks and disclose none.
func translateAccessError(err error) *Failure {
	var refused *access.Refusal
	if errors.As(err, &refused) {
		options := []Option{WithArgs(Args{"permission": refused.Want.String()})}
		if len(refused.Limits) > 0 {
			options = append(options, WithDetail(Detail{Type: OfPermissionLimits, Limits: refused.Limits}))
		}
		return Refuse(InsufficientPermission, err.Error(), options...)
	}
	switch {
	case errors.Is(err, access.ErrForeignOrigin),
		errors.Is(err, access.ErrExpired):
		return Refuse(Forbidden, err.Error())
	}
	return nil
}

// translateProjectError preserves the source location of declaration faults
// and describes the current revision of a draft that changed.
func translateProjectError(err error) *Failure {
	var changed *definitions.DraftChangedError
	if errors.As(err, &changed) {
		return Refuse(Conflict, changed.Error(), WithArgs(draftRevisionArgs(changed)))
	}
	var behind *definitions.DraftBehindError
	if errors.As(err, &behind) {
		return Refuse(Conflict, behind.Error(), WithArgs(Args{
			"baseVersion":    strconv.FormatInt(behind.Base, 10),
			"currentVersion": strconv.FormatInt(behind.Current, 10),
		}))
	}
	var unresolved *MergeConflictsError
	if errors.As(err, &unresolved) {
		return Refuse(Conflict, unresolved.Error(), WithDetail(Detail{Type: OfMergeConflicts, Conflicts: unresolved.Conflicts}))
	}
	switch {
	case errors.Is(err, definitions.ErrNoDraft):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, definitions.ErrDraftChanged):
		return Refuse(Conflict, err.Error())
	case errors.Is(err, definitions.ErrNoHookEndpoint), errors.Is(err, definitions.ErrNoVersion):
		return Refuse(NotFound, err.Error())
	}
	var refused *definitions.Refusal
	if !errors.As(err, &refused) {
		return nil
	}
	violations := make([]FieldViolation, 0, len(refused.Faults))
	for _, fault := range refused.Faults {
		violations = append(violations, FieldViolation{
			Field: fault.Field, Code: InvalidArgument,
			Description: "want " + fault.Want + ", got " + fault.Got,
		})
	}
	return Refuse(InvalidArgument, oneLine(refused.Error()), WithFieldViolations(violations...))
}

// draftRevisionArgs names the current revision of a changed draft and, when
// recorded, its author and its RFC 3339 save time.
func draftRevisionArgs(changed *definitions.DraftChangedError) Args {
	args := Args{"revision": strconv.FormatInt(changed.Revision, 10)}
	if changed.Author != "" {
		args["author"] = changed.Author
	}
	if !changed.SavedAt.IsZero() {
		args["savedAt"] = changed.SavedAt.UTC().Format(time.RFC3339Nano)
	}
	return args
}

// translateWorkflowError translates validation, missing-resource and state-conflict
// errors. Conflicts describe state that changed or blocks an operation; they are
// neither malformed input nor internal failures, and a later retry may succeed.
func translateWorkflowError(err error) *Failure {
	var refused *workflow.Refusal
	if errors.As(err, &refused) {
		return Refuse(InvalidArgument, oneLine(refused.Error()),
			WithFieldViolations(violationsOf(refused.Faults)...))
	}
	switch {
	case errors.Is(err, workflow.ErrNoWorkflow),
		errors.Is(err, workflow.ErrNoRun),
		errors.Is(err, workflow.ErrNoJobRun):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, workflow.ErrGroupTaken),
		errors.Is(err, workflow.ErrAdmissionConflict),
		errors.Is(err, workflow.ErrWorkflowExists),
		errors.Is(err, workflow.ErrWorkflowChanged),
		errors.Is(err, workflow.ErrSlotTaken),
		errors.Is(err, workflow.ErrRunLeftQueue),
		errors.Is(err, workflow.ErrJobRunLeftQueue),
		errors.Is(err, workflow.ErrRunFull),
		errors.Is(err, workflow.ErrRunMoved),
		errors.Is(err, workflow.ErrJobRunMoved):
		return Refuse(Conflict, err.Error())
	}
	return nil
}

// violationsOf preserves the order and locations of declaration faults.
func violationsOf(faults []workflow.Fault) []FieldViolation {
	violations := make([]FieldViolation, 0, len(faults))
	for _, fault := range faults {
		violations = append(violations, FieldViolation{
			Field:       fault.Field,
			Code:        InvalidArgument,
			Description: "want " + fault.Want + ", got " + fault.Got,
		})
	}
	return violations
}

// installed protects Huma's process-global error constructor from concurrent
// server initialization. Installation precedes all route registration so the
// generated contract uses the same error schema as runtime responses.
var installed sync.Once

// installFormat sets the format for Huma-generated parse and validation errors.
// Handlers returning Failure already supply their own status and body.
func installFormat() {
	installed.Do(func() {
		huma.NewError = func(status int, message string, errs ...error) huma.StatusError {
			return failureOf(status, message, errs...)
		}
	})
}

// failureOf derives a code from a framework or router status while retaining
// that status, including distinctions such as 422 within InvalidArgument.
func failureOf(status int, message string, errs ...error) *Failure {
	failure := &Failure{status: status, ErrorCode: codeForStatus(status), Message: message}
	if violations := violationsOfHuma(errs); len(violations) > 0 {
		WithFieldViolations(violations...)(failure)
	}
	return failure
}

// codeForStatus maps framework statuses to error categories. A 403 alone cannot
// identify InsufficientPermission; that code requires an explicit access refusal.
func codeForStatus(status int) Code {
	switch {
	case status == http.StatusNotFound:
		return NotFound
	case status == http.StatusMethodNotAllowed:
		return MethodNotAllowed
	case status == http.StatusConflict, status == http.StatusPreconditionFailed:
		return Conflict
	case status == http.StatusTooManyRequests:
		return RateLimited
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return Forbidden
	case status >= 400 && status < 500:
		return InvalidArgument
	}
	return Internal
}

// violationsOfHuma preserves Huma field locations such as body.events[0].name
// and path.run, plus their validation messages.
func violationsOfHuma(errs []error) []FieldViolation {
	violations := make([]FieldViolation, 0, len(errs))
	for _, err := range errs {
		var detail *huma.ErrorDetail
		if !errors.As(err, &detail) {
			if err == nil {
				continue
			}
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: err.Error()})
			continue
		}
		violations = append(violations, FieldViolation{
			Field:       detail.Location,
			Code:        InvalidArgument,
			Description: detail.Message,
		})
	}
	return violations
}
