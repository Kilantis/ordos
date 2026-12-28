package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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

// checkParameterDelete shares the vault's write transaction. Published
// definitions and unfinished run snapshots must retain every parameter needed
// by future jobs.
func (s *server) checkParameterDelete(ctx context.Context, tx *sql.Tx, name string) error {
	snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
	if err != nil {
		return err
	}
	for id, spec := range snapshot.Workflows {
		if workflowParameterNames(spec)[name] {
			return fmt.Errorf("%w: workflow %s", access.ErrParameterInUse, id)
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,workflow_spec FROM "+workflowTablePrefix+"workflow_runs WHERE state NOT IN ('succeeded','failed','cancelled')")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		var spec workflow.Spec[definitions.Job]
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return err
		}
		if workflowParameterNames(spec)[name] {
			return fmt.Errorf("%w: unfinished run %s", access.ErrParameterInUse, id)
		}
	}
	return rows.Err()
}

func (s *server) parameterNamesTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	if s.vault == nil {
		return []string{}, nil
	}
	return s.vault.ParameterNamesTx(ctx, tx)
}
