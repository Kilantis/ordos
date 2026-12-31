package api

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
)

// Code is a stable, append-only UPPER_SNAKE error category used for client
// localization. Instance-specific information belongs in messages and details,
// keeping the set of translations small and independent of diagnostic wording.
type Code string

const (
	RevisionConflict     Code = "REVISION_CONFLICT"
	PreconditionRequired Code = "PRECONDITION_REQUIRED"
	AlreadyExists        Code = "ALREADY_EXISTS"
	IndexUnavailable     Code = "INDEX_UNAVAILABLE"
	// InvalidArgument covers invalid fields, declarations and cursor/query mismatches.
	InvalidArgument Code = "INVALID_ARGUMENT"

	// NotFound means the requested resource does not exist.
	NotFound Code = "NOT_FOUND"

	// MethodNotAllowed distinguishes an unsupported verb on an existing route
	// from a missing route or invalid request fields.
	MethodNotAllowed Code = "METHOD_NOT_ALLOWED"

	// Forbidden covers invalid credentials, domain and origin rejections.
	// It discloses no permission because authorization has not reached that check.
	Forbidden Code = "FORBIDDEN"

	// InsufficientPermission identifies a missing permission for an authenticated
	// caller. Args includes the permission for client localization.
	InsufficientPermission Code = "INSUFFICIENT_PERMISSION"

	// Conflict means current state blocks the operation, for example a claimed
	// group or an attempt changed since reading. A later retry may succeed.
	Conflict Code = "CONFLICT"

	// RateLimited asks the client to retry later, optionally after the delay
	// supplied in a retry_info detail.
	RateLimited Code = "RATE_LIMITED"

	// Internal reports server failure without exposing backend details. The
	// underlying error is logged with request context for operators.
	Internal Code = "INTERNAL"
)

// codes lists the categories accepted by Valid.
var codes = []Code{
	RevisionConflict, PreconditionRequired, AlreadyExists, IndexUnavailable,
	InvalidArgument,
	NotFound,
	MethodNotAllowed,
	Forbidden,
	InsufficientPermission,
	Conflict,
	RateLimited,
	Internal,
}

// String returns the code as it is written on the wire.
func (c Code) String() string { return string(c) }

// Valid reports whether the code is a recognized error category.
func (c Code) Valid() bool {
	for _, known := range codes {
		if known == c {
			return true
		}
	}
	return false
}

// status maps a category to HTTP status. Unknown internal codes default to 500.
func (c Code) status() int {
	switch c {
	case InvalidArgument:
		return http.StatusBadRequest
	case NotFound:
		return http.StatusNotFound
	case MethodNotAllowed:
		return http.StatusMethodNotAllowed
	case Forbidden, InsufficientPermission:
		return http.StatusForbidden
	case Conflict, RevisionConflict, AlreadyExists:
		return http.StatusConflict
	case PreconditionRequired:
		return http.StatusPreconditionRequired
	case IndexUnavailable:
		return http.StatusServiceUnavailable
	case RateLimited:
		return http.StatusTooManyRequests
	}
	return http.StatusInternalServerError
}

// Args supplies strings for localized messages, for example permission in
// "you are missing {permission}". Numeric values must be formatted by the caller.
type Args map[string]string

// Detail discriminators select the populated payload fields.
const (
	// OfFieldViolations provides per-field errors for form-level feedback.
	OfFieldViolations = "field_violations"

	// OfRetryInfo specifies a retry delay.
	OfRetryInfo = "retry_info"

	// OfMergeConflicts lists the conflicts a draft update leaves to settle.
	OfMergeConflicts = "merge_conflicts"

	// OfPermissionLimits lists what the caller's roles limit the permission to.
	OfPermissionLimits = "permission_limits"
)

// Detail is a discriminated payload; only fields belonging to Type are populated.
type Detail struct {
	Type              string             `json:"type" doc:"Detail category: field_violations, retry_info, merge_conflicts or permission_limits."`
	Violations        []FieldViolation   `json:"violations,omitempty" doc:"Invalid request fields for a field_violations detail."`
	RetryAfterSeconds int                `json:"retryAfterSeconds,omitempty" doc:"Retry delay in seconds for a retry_info detail."`
	Conflicts         []MergeConflict    `json:"conflicts,omitempty" doc:"Conflicts to settle for a merge_conflicts detail."`
	Limits            []access.Condition `json:"limits,omitempty" doc:"What the caller's roles limit the permission to, for a permission_limits detail."`
}

// FieldViolation identifies an invalid request field and its diagnostic. Code
// permits per-field localization independently of the top-level failure.
type FieldViolation struct {
	Field       string `json:"field" doc:"Invalid request field path."`
	Code        Code   `json:"code,omitempty" doc:"Field error category, omitted when the top-level code is sufficient."`
	Description string `json:"description" doc:"English diagnostic describing the invalid value and expected input."`
}

// Failure is the common error response. Refuse derives status from Code;
// failureOf preserves a framework status and derives its category. Centralizing
// those mappings keeps handlers from assigning inconsistent pairs.
type Failure struct {
	// status is carried only by HTTP, avoiding a duplicate JSON status field.
	status int

	ErrorCode Code     `json:"errorCode" doc:"Stable error category for client-side localization."`
	Message   string   `json:"message" doc:"English diagnostic for developers and clients without a translation for this code."`
	Args      Args     `json:"args,omitempty" doc:"Parameters for client-side message formatting."`
	Details   []Detail `json:"details,omitempty" doc:"Structured field errors or retry information."`
}

// Error returns the diagnostic message.
func (f *Failure) Error() string { return f.Message }

// GetStatus implements Huma's status-error interface. Uninitialized failures
// default to 500 rather than passing an invalid zero status to the framework.
func (f *Failure) GetStatus() int {
	if f.status == 0 {
		return http.StatusInternalServerError
	}
	return f.status
}

// Option adds response metadata. Prefer Refuse and With constructors to keep
// status/category mapping centralized.
type Option func(*Failure)

// WithArgs supplies localized-message parameters. Use WithFieldViolations for
// individual input errors.
func WithArgs(args Args) Option {
	return func(f *Failure) {
		if len(args) > 0 {
			f.Args = args
		}
	}
}

// WithDetail appends one typed payload. Prefer the constructors below where
// they cover the case.
func WithDetail(detail Detail) Option {
	return func(f *Failure) { f.Details = append(f.Details, detail) }
}

// WithFieldViolations adds field diagnostics, doing nothing for an empty list.
func WithFieldViolations(violations ...FieldViolation) Option {
	if len(violations) == 0 {
		return func(*Failure) {}
	}
	return WithDetail(Detail{Type: OfFieldViolations, Violations: violations})
}

// WithRetryAfter attaches a retry delay in seconds.
func WithRetryAfter(seconds int) Option {
	return WithDetail(Detail{Type: OfRetryInfo, RetryAfterSeconds: seconds})
}

// Refuse constructs a failure from its category, English diagnostic and metadata.
// Clients should localize by code and use the diagnostic as a fallback for
// categories they do not yet recognize.
func Refuse(code Code, message string, with ...Option) *Failure {
	failure := &Failure{status: code.status(), ErrorCode: code, Message: message}
	for _, option := range with {
		option(failure)
	}
	return failure
}

// Refusef constructs a failure with a formatted diagnostic.
func Refusef(code Code, format string, a ...any) *Failure {
	return Refuse(code, fmt.Sprintf(format, a...))
}

// refusePrecondition reports a write whose If-Match or If-None-Match no longer
// holds: 412 instead of the 409 of its category.
func refusePrecondition(code Code, message string) *Failure {
	failure := Refuse(code, message)
	failure.status = http.StatusPreconditionFailed
	return failure
}

// maxMessageValueBytes limits previews of untrusted input in responses and logs.
// The 64-byte preview is a diagnostic policy, independent of input validation limits.
const maxMessageValueBytes = 64

// cutForMessage bounds a diagnostic value without splitting a UTF-8 character.
func cutForMessage(value string) string {
	if len(value) <= maxMessageValueBytes {
		return value
	}
	end := maxMessageValueBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + "…"
}

// oneLine summarizes multiline diagnostics; structured field violations retain
// individual errors for clients that need separate messages.
func oneLine(message string) string { return strings.ReplaceAll(message, "\n", "; ") }
