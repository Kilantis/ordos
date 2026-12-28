package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// Empty name asks whether the workflow references any variable.
func workflowUsesVariable(spec workflow.Spec[definitions.Job], name string) bool {
	names := workflowVariableNames(spec)
	if name == "" {
		return len(names) > 0
	}
	return names[name]
}

// workflowVariableNames lists the project variables a workflow uses: the
// variables of its definitions are not project variables.
func workflowVariableNames(spec workflow.Spec[definitions.Job]) map[string]bool {
	names := definitions.WorkflowNames(spec, definitions.Job.VariableNames)
	for name := range spec.Defaults.VersionVariables {
		delete(names, name)
	}
	return names
}

// Referencing a project variable discloses its value to the job and requires
// read access; the variables of the definitions need none.
func checkDefinitionsVariableUse(ctx context.Context, definitions definitions.Definitions) error {
	caller, present := api.CallerOf(ctx)
	if !present {
		return access.ErrCredentials
	}
	if caller.Holds(access.VariablesGet) {
		return nil
	}
	for _, spec := range definitions.Workflows {
		for name := range workflowVariableNames(spec) {
			if _, declared := definitions.Variables[name]; !declared {
				return &access.Refusal{Want: access.VariablesGet, Roles: caller.Roles}
			}
		}
	}
	return nil
}

// checkVariableCreate shares the vault's write transaction. A variable of the
// published definitions keeps its name: a project variable cannot take it.
func (s *server) checkVariableCreate(ctx context.Context, tx *sql.Tx, name string) error {
	snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
	if err != nil {
		return err
	}
	if _, taken := snapshot.Variables[name]; taken {
		return fmt.Errorf("%w: the published definitions declare it", access.ErrVariableNameTaken)
	}
	return nil
}

// checkVariableDelete shares the vault's write transaction. Published
// definitions and unfinished run snapshots must retain every variable needed
// by future jobs.
func (s *server) checkVariableDelete(ctx context.Context, tx *sql.Tx, name string) error {
	snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
	if err != nil {
		return err
	}
	for id, spec := range snapshot.Workflows {
		if workflowUsesVariable(spec, name) {
			return fmt.Errorf("%w: workflow %s", access.ErrVariableInUse, id)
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
		if workflowUsesVariable(spec, name) {
			return fmt.Errorf("%w: unfinished run %s", access.ErrVariableInUse, id)
		}
	}
	return rows.Err()
}
