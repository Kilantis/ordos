package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// credentialUses lists what needs each parameter and each secret, by name:
// published definitions as workflows/<id> and triggers/<id>, then unfinished
// runs, whose snapshots future jobs read, as runs/<id>.
type credentialUses struct{ parameters, secrets map[string][]string }

func (u credentialUses) add(user string, spec workflow.Spec[definitions.Job]) {
	for name := range workflowParameterNames(spec) {
		u.parameters[name] = append(u.parameters[name], user)
	}
	for name := range workflowSecretNames(spec) {
		u.secrets[name] = append(u.secrets[name], user)
	}
}

// usesOf lists what definitions use.
func usesOf(defs definitions.Definitions) credentialUses {
	uses := credentialUses{parameters: map[string][]string{}, secrets: map[string][]string{}}
	for _, id := range slices.Sorted(maps.Keys(defs.Workflows)) {
		uses.add("workflows/"+id, defs.Workflows[id])
	}
	for _, id := range slices.Sorted(maps.Keys(defs.Endpoints)) {
		if name := defs.Endpoints[id].Proof.SecretRef; name != "" {
			uses.secrets[name] = append(uses.secrets[name], "triggers/"+id)
		}
	}
	return uses
}

func (s *server) credentialUsesTx(ctx context.Context, tx *sql.Tx) (credentialUses, error) {
	snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
	if err != nil {
		return credentialUses{}, err
	}
	uses := usesOf(snapshot.Definitions())
	rows, err := tx.QueryContext(ctx, "SELECT id,workflow_spec FROM "+workflowTablePrefix+"workflow_runs WHERE state NOT IN ('succeeded','failed','cancelled') ORDER BY id")
	if err != nil {
		return uses, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return uses, err
		}
		var spec workflow.Spec[definitions.Job]
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return uses, err
		}
		uses.add("runs/"+id, spec)
	}
	return uses, rows.Err()
}

// CredentialUses tells which parameters and secrets cannot be deleted.
func (s *server) CredentialUses(ctx context.Context) (parameters, secrets map[string][]string, err error) {
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		uses, err := s.credentialUsesTx(ctx, tx)
		parameters, secrets = uses.parameters, uses.secrets
		return err
	})
	return parameters, secrets, err
}

// checkSecretDelete and checkParameterDelete share the vault's write
// transaction.
func (s *server) checkSecretDelete(ctx context.Context, tx *sql.Tx, key string) error {
	uses, err := s.credentialUsesTx(ctx, tx)
	if err == nil && len(uses.secrets[key]) > 0 {
		err = &access.InUseError{Reason: access.ErrSecretInUse, Users: uses.secrets[key]}
	}
	return err
}

func (s *server) checkParameterDelete(ctx context.Context, tx *sql.Tx, name string) error {
	uses, err := s.credentialUsesTx(ctx, tx)
	if err == nil && len(uses.parameters[name]) > 0 {
		err = &access.InUseError{Reason: access.ErrParameterInUse, Users: uses.parameters[name]}
	}
	return err
}
