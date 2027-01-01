package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/lifecycle"
	"github.com/danielgtaylor/huma/v2"
)

// Settings reads effective runtime settings and atomically merges validated changes.
type Settings interface {
	Get(context.Context) (configuration.Settings, error)
	Patch(context.Context, configuration.Patch) (configuration.Settings, error)
}

// Lifecycle counts what each rule would delete.
type Lifecycle interface {
	Counts(ctx context.Context, rules lifecycle.Rules, now time.Time) ([]int, error)
}

type settingsOutput struct{ Body configuration.Settings }
type settingsPatchInput struct{ Body configuration.Patch }

func (s *Server) mountSettings(group huma.API) {
	mount(group, access.SettingsGet, huma.Operation{
		OperationID: "read-settings", Summary: "Read effective runtime settings",
		Method: http.MethodGet, Path: "/settings", Errors: refusals,
	}, s.readSettings)
	mount(group, access.SettingsUpdate, huma.Operation{
		OperationID: "update-settings", Summary: "Update runtime settings",
		Description: "Merge supplied fields into persisted settings and return all effective values. An invalid change leaves settings unchanged. Concurrent updates merge with the latest values; the last update of a field wins.",
		Method:      http.MethodPatch, Path: "/settings", MaxBodyBytes: 64 << 10, Errors: refusals,
	}, s.updateSettings)
	if s.opts.Lifecycle == nil {
		return
	}
	mount(group, access.SettingsGet, huma.Operation{
		OperationID: "preview-lifecycle", Summary: "Count what lifecycle rules would delete",
		Description: "Count, for each rule, the items it matches now. Two rules can match the same item. Nothing is deleted or saved.",
		Method:      http.MethodPost, Path: "/settings:previewLifecycle", MaxBodyBytes: 64 << 10, Metadata: auditedAs(audit.Reads), Errors: refusals,
	}, s.previewLifecycle)
}

type lifecyclePreviewInput struct {
	Body struct {
		Rules lifecycle.Rules `json:"rules" maxItems:"100"`
	}
}

type lifecyclePreviewOutput struct {
	Body struct {
		Counts []int `json:"counts" doc:"One count per rule, in the order of the rules."`
	}
}

func (s *Server) previewLifecycle(ctx context.Context, in *lifecyclePreviewInput) (*lifecyclePreviewOutput, error) {
	counts, err := s.opts.Lifecycle.Counts(ctx, in.Body.Rules, s.opts.Now())
	if errors.Is(err, lifecycle.ErrInvalid) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "preview lifecycle rules", err)
	}
	out := &lifecyclePreviewOutput{}
	out.Body.Counts = counts
	return out, nil
}

func (s *Server) readSettings(ctx context.Context, _ *struct{}) (*settingsOutput, error) {
	values, err := s.opts.Settings.Get(ctx)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read runtime settings", err)
	}
	return &settingsOutput{Body: values}, nil
}

func (s *Server) updateSettings(ctx context.Context, in *settingsPatchInput) (*settingsOutput, error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	values, err := s.opts.Settings.Patch(ctx, in.Body)
	if errors.Is(err, configuration.ErrInvalid) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "update runtime settings", err)
	}
	return &settingsOutput{Body: values}, nil
}
