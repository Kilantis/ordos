package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
)

// AttemptValues are the values one attempt captured: secrets sealed with the
// installation key, parameters in clear text.
type AttemptValues struct {
	Secrets    map[string]string
	Parameters map[string]string
}

// CaptureAttemptValues saves the selected secrets and parameters once, including
// empty selections, in a single transaction: a missing name captures neither
// kind. Relaunching the same attempt reuses its original values.
func (v *Vault) CaptureAttemptValues(ctx context.Context, executionID string, secrets, parameters []string) (AttemptValues, error) {
	if executionID == "" {
		return AttemptValues{}, access.ErrInvalidSecret
	}
	var out AttemptValues
	err := v.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if out.Secrets, err = v.captureSecrets(ctx, tx, executionID, secrets); err != nil {
			return err
		}
		out.Parameters, err = v.captureParameters(ctx, tx, executionID, parameters)
		return err
	})
	return out, err
}

func (v *Vault) captureSecrets(ctx context.Context, tx *sql.Tx, executionID string, names []string) (map[string]string, error) {
	captured, err := v.attemptSecrets(ctx, tx, executionID)
	if err == nil {
		return captured, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	captured = make(map[string]string, len(names))
	for _, name := range names {
		value, err := v.readSecret(ctx, tx, name)
		if err != nil {
			return nil, fmt.Errorf("resolve secret %q: %w", name, err)
		}
		captured[name] = value
	}
	encoded, err := json.Marshal(captured)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_attempt_secrets(execution_id,ciphertext) VALUES(?,?)", executionID, v.seal("attempt", executionID, encoded))
	return captured, err
}

func (v *Vault) captureParameters(ctx context.Context, tx *sql.Tx, executionID string, names []string) (map[string]string, error) {
	captured, err := v.attemptParameters(ctx, tx, executionID)
	if err == nil {
		return captured, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	captured = make(map[string]string, len(names))
	for _, name := range names {
		value, err := v.readParameter(ctx, tx, name)
		if err != nil {
			return nil, fmt.Errorf("resolve parameter %q: %w", name, err)
		}
		captured[name] = value
	}
	encoded, err := json.Marshal(captured)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_attempt_parameters(execution_id,content) VALUES(?,?)", executionID, string(encoded))
	return captured, err
}

func (v *Vault) attemptSecrets(ctx context.Context, tx *sql.Tx, id string) (map[string]string, error) {
	var sealed []byte
	if err := tx.QueryRowContext(ctx, "SELECT ciphertext FROM "+v.prefix+"auth_attempt_secrets WHERE execution_id=?", id).Scan(&sealed); err != nil {
		return nil, err
	}
	plain, err := v.open("attempt", id, sealed)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	err = json.Unmarshal(plain, &out)
	return out, err
}

func (v *Vault) attemptParameters(ctx context.Context, tx *sql.Tx, id string) (map[string]string, error) {
	var content string
	if err := tx.QueryRowContext(ctx, "SELECT content FROM "+v.prefix+"auth_attempt_parameters WHERE execution_id=?", id).Scan(&content); err != nil {
		return nil, err
	}
	var out map[string]string
	err := json.Unmarshal([]byte(content), &out)
	return out, err
}

// AttemptSecrets returns the captured secrets alone. Masking uses it; captured
// parameters are configuration and are never masked.
func (v *Vault) AttemptSecrets(ctx context.Context, id string) (map[string]string, error) {
	var out map[string]string
	err := v.database.Read(ctx, func(tx *sql.Tx) error { var err error; out, err = v.attemptSecrets(ctx, tx, id); return err })
	if errors.Is(err, sql.ErrNoRows) {
		err = access.ErrNoSecret
	}
	return out, err
}

// DeleteAttemptValues removes the captured values of the named attempts.
// Attempts that captured nothing are ignored, so a retried cleanup succeeds.
// The audit trail records operator secret operations, not this removal of a
// job's captured copy.
func (v *Vault) DeleteAttemptValues(ctx context.Context, executionIDs []string) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		for _, id := range executionIDs {
			for _, table := range []string{"auth_attempt_secrets", "auth_attempt_parameters"} {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+table+" WHERE execution_id=?", id); err != nil {
					return fmt.Errorf("deleting captured values of attempt %s: %w", id, err)
				}
			}
		}
		return nil
	})
}
