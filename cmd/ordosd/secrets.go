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

func (s *server) secretValues(ctx context.Context) (map[string]string, error) {
	if s.vault != nil {
		return s.vault.ResolveSecrets(ctx)
	}
	return nil, nil
}

func checkDefinitionsSecretUse(ctx context.Context, definitions definitions.Definitions) error {
	caller, present := api.CallerOf(ctx)
	if !present {
		return access.ErrCredentials
	}
	if caller.Holds(access.SecretsUse) {
		return nil
	}
	for _, spec := range definitions.Workflows {
		if workflowUsesSecret(spec, "") {
			return &access.Refusal{Want: access.SecretsUse, Roles: caller.Roles}
		}
	}
	for _, endpoint := range definitions.Endpoints {
		if endpoint.Proof.SecretRef != "" {
			return &access.Refusal{Want: access.SecretsUse, Roles: caller.Roles}
		}
	}
	return nil
}

// Empty key asks whether the workflow references any secret.
func workflowUsesSecret(spec workflow.Spec[definitions.Job], key string) bool {
	names := workflowSecretNames(spec)
	if key == "" {
		return len(names) > 0
	}
	return names[key]
}

func workflowSecretNames(spec workflow.Spec[definitions.Job]) map[string]bool {
	return workflowNames(spec, definitions.Job.SecretNames)
}

// workflowNames collects the names one kind of reference uses across every
// layer, including jobs no step runs: a saved definition keeps them.
func workflowNames(spec workflow.Spec[definitions.Job], names func(definitions.Job) []string) map[string]bool {
	used := make(map[string]bool)
	add := func(job definitions.Job) {
		for _, name := range names(job) {
			if name != "" {
				used[name] = true
			}
		}
	}
	add(spec.Defaults)
	for _, job := range spec.Jobs {
		add(job.Spec)
	}
	for _, step := range spec.Steps {
		add(step.Defaults)
		jobs := append([]workflow.Job[definitions.Job](nil), step.Jobs...)
		if step.Prepare != nil {
			jobs = append(jobs, *step.Prepare)
		}
		if step.WrapUpJob != nil {
			jobs = append(jobs, *step.WrapUpJob)
		}
		for _, job := range jobs {
			add(job.Spec)
		}
	}
	return used
}

// Validate the inserted snapshot, not a definition read before the transaction:
// publication and deletion may have completed since that earlier read.
func (s *server) checkRunReferencesTx(ctx context.Context, tx *sql.Tx, runID string) error {
	var data string
	if err := tx.QueryRowContext(ctx, "SELECT workflow_spec FROM "+workflowTablePrefix+"workflow_runs WHERE id=?", runID).Scan(&data); err != nil {
		return err
	}
	var spec workflow.Spec[definitions.Job]
	if err := json.Unmarshal([]byte(data), &spec); err != nil {
		return err
	}
	for _, kind := range []struct {
		field, want string
		names       map[string]bool
		resolve     func(context.Context, *sql.Tx) (map[string]string, error)
	}{
		{"secrets", "an existing secret", workflowSecretNames(spec), s.resolveSecretsTx},
		{"variables", "an existing variable", workflowVariableNames(spec), s.resolveVariablesTx},
	} {
		if len(kind.names) == 0 {
			continue
		}
		values, err := kind.resolve(ctx, tx)
		if err != nil {
			return err
		}
		for name := range kind.names {
			if _, exists := values[name]; !exists {
				return &definitions.Refusal{Faults: []definitions.Fault{{Field: kind.field, Want: kind.want, Got: name}}}
			}
		}
	}
	return nil
}

// An installation without a credential store resolves nothing, so a reference
// to any name is refused rather than silently accepted.
func (s *server) resolveSecretsTx(ctx context.Context, tx *sql.Tx) (map[string]string, error) {
	if s.vault == nil {
		return nil, nil
	}
	return s.vault.ResolveSecretsTx(ctx, tx)
}

func (s *server) resolveVariablesTx(ctx context.Context, tx *sql.Tx) (map[string]string, error) {
	if s.vault == nil {
		return nil, nil
	}
	return s.vault.ResolveVariablesTx(ctx, tx)
}

// checkSecretDelete shares the vault's write transaction. Published definitions
// and unfinished run snapshots must retain every secret needed by future jobs.
func (s *server) checkSecretDelete(ctx context.Context, tx *sql.Tx, key string) error {
	snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
	if err != nil {
		return err
	}
	for id, spec := range snapshot.Workflows {
		if workflowUsesSecret(spec, key) {
			return fmt.Errorf("%w: workflow %s", access.ErrSecretInUse, id)
		}
	}
	for _, endpoint := range snapshot.Endpoints {
		if endpoint.Definition.Proof.SecretRef == key {
			return fmt.Errorf("%w: hook endpoint %s", access.ErrSecretInUse, endpoint.ID)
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
		if workflowUsesSecret(spec, key) {
			return fmt.Errorf("%w: unfinished run %s", access.ErrSecretInUse, id)
		}
	}
	return rows.Err()
}
