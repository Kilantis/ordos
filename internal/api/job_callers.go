package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"github.com/danielgtaylor/huma/v2"
)

// recordJobCall adds a job's request to the activity of its run once it is
// answered, unless the store it reached already did with the revisions it read
// or wrote. A failure other than a refusal had no effect and is not recorded.
func recordJobCall(ctx huma.Context, o Options, job access.Job, recorded bool) {
	call := activity.Call{Resource: activity.StandardAPI, Operation: operationOf(ctx.Method()), Key: ctx.Method() + " " + readablePath(ctx), Outcome: activity.Retained}
	switch status := ctx.Status(); {
	case status == http.StatusForbidden:
		call.Outcome = activity.Refused
	case status >= http.StatusBadRequest, recorded:
		return
	}
	// The client may be gone, and its request took effect.
	if err := o.Jobs.RecordCall(context.WithoutCancel(ctx.Context()), job, call); err != nil {
		o.Log.LogAttrs(ctx.Context(), slog.LevelError, "recording a job's request failed",
			slog.String("run", job.Run), slog.String("request", call.Key), slog.Any("because", err))
	}
}

func operationOf(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead:
		return activity.Read
	case http.MethodDelete:
		return activity.Delete
	}
	return activity.Write
}

// readablePath is the request's path below the API's root, with encoded keys
// decoded.
func readablePath(ctx huma.Context) string {
	path := strings.TrimPrefix(ctx.URL().Path, userRoutes)
	// Only file and corpus routes encode keys. Other routes use literal
	// identifiers that can also happen to be valid base64url.
	pattern := strings.TrimPrefix(ctx.Operation().Path, userRoutes)
	parts := strings.Split(path, "/")
	fields := strings.Split(pattern, "/")
	if len(parts) != len(fields) {
		return path
	}
	for i, field := range fields {
		param, suffix, _ := strings.Cut(field, "}")
		if i == 0 || (param != "{entry" && param != "{key") {
			continue
		}
		switch fields[i-1] {
		case "files", "objects", "memories", "memory", "knowledge", "scratch", "resources":
		default:
			continue
		}
		if key, err := decodeKey(ctx.Param(param[1:])); err == nil && utf8.ValidString(key) {
			parts[i] = key + suffix
		}
	}
	return strings.Join(parts, "/")
}
