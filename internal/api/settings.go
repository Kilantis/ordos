package api

import (
	"context"
	"errors"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/configuration"
	"github.com/danielgtaylor/huma/v2"
)

// Settings reads effective runtime settings and atomically merges validated changes.
type Settings interface {
	Get(context.Context) (configuration.Settings, error)
	Patch(context.Context, configuration.Patch) (configuration.Settings, error)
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
		Method:      http.MethodPatch, Path: "/settings", MaxBodyBytes: 16 << 10, Errors: refusals,
	}, s.updateSettings)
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
