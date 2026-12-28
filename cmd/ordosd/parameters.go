package main

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func workflowParameterNames(spec workflow.Spec[definitions.Job]) map[string]bool {
	return definitions.WorkflowNames(spec, definitions.Job.ParameterNames)
}

// checkDefinitionsParameterUse requires read access to every parameter the
// workflows reference, because a reference discloses the value to the job.
func checkDefinitionsParameterUse(ctx context.Context, definitions definitions.Definitions) error {
	caller, present := api.CallerOf(ctx)
	if !present {
		return access.ErrCredentials
	}
	names := make(map[string]bool)
	for _, spec := range definitions.Workflows {
		maps.Copy(names, workflowParameterNames(spec))
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if err := caller.Allow(access.ParametersGet, access.Condition{Prefix: name}); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) parameterNamesTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	if s.vault == nil {
		return []string{}, nil
	}
	names, err := s.vault.ParameterNamesTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	expected, _ := ctx.Value(expectedCredentialsKey{}).(expectedCredentials)
	if len(expected.parameters) == 0 {
		return names, nil
	}
	names = append(names, expected.parameters...)
	slices.Sort(names)
	return slices.Compact(names), nil
}
