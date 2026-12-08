package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// MaxVariableBytes is the shared limit for variable values.
const MaxVariableBytes = access.MaxVariableBytes

// SetVariableDeleteCheck refuses removal of a variable a definition or an
// unfinished run still needs, inside the deleting transaction.
func (v *Vault) SetVariableDeleteCheck(check func(context.Context, *sql.Tx, string) error) {
	v.variableDeleteCheck = check
}

// SetVariableCreateCheck refuses a new variable whose name is taken
// elsewhere, inside the creating transaction.
func (v *Vault) SetVariableCreateCheck(check func(context.Context, *sql.Tx, string) error) {
	v.variableCreateCheck = check
}

// PutVariable creates or replaces a variable. Fails with access.ErrNoVariable
// unless the name already exists, or allowMissing is set to create it.
func (v *Vault) PutVariable(ctx context.Context, name, value, actor string, allowMissing bool) error {
	if err := access.CheckVariable(name, value); err != nil {
		return err
	}
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if allowMissing {
			if err := v.checkVariableCreate(ctx, tx, name); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_variables(name,value,updated_at,updated_by) VALUES(?,?,?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at,updated_by=excluded.updated_by", name, value, time.Now().UnixNano(), actor)
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_variables SET value=?,updated_at=?,updated_by=? WHERE name=?", value, time.Now().UnixNano(), actor, name)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoVariable
		}
		return nil
	})
}

// checkVariableCreate runs the create check when name is not a variable yet.
func (v *Vault) checkVariableCreate(ctx context.Context, tx *sql.Tx, name string) error {
	if v.variableCreateCheck == nil {
		return nil
	}
	var exists int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM "+v.prefix+"auth_variables WHERE name=?", name).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return v.variableCreateCheck(ctx, tx, name)
}

func (v *Vault) DeleteVariable(ctx context.Context, name, actor string) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if v.variableDeleteCheck != nil {
			if err := v.variableDeleteCheck(ctx, tx, name); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_variables WHERE name=?", name)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoVariable
		}
		return nil
	})
}

// ListVariables pages by name. The filter matches a literal substring, without
// wildcards, so a name containing pattern characters can still be found.
func (v *Vault) ListVariables(ctx context.Context, query access.CredentialQuery) ([]access.VariableMetadata, error) {
	if query.Limit < 1 || query.Limit > 200 {
		return nil, access.ErrInvalidVariable
	}
	direction, comparison := "ASC", ">"
	if query.Descending {
		direction, comparison = "DESC", "<"
	}
	out := []access.VariableMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT name,updated_at,substr(value,1,240) FROM "+v.prefix+"auth_variables WHERE (?='' OR name"+comparison+"?) AND instr(lower(name),lower(?))>0 ORDER BY name "+direction+" LIMIT ?", query.After, query.After, query.Filter, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.VariableMetadata
			var at int64
			if err := rows.Scan(&item.Name, &at, &item.Preview); err != nil {
				return err
			}
			item.UpdatedAt = time.Unix(0, at).UTC()
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (v *Vault) GetVariable(ctx context.Context, name string) (access.Variable, error) {
	variable := access.Variable{Name: name}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		var at int64
		err := tx.QueryRowContext(ctx, "SELECT value,updated_at FROM "+v.prefix+"auth_variables WHERE name=?", name).Scan(&variable.Value, &at)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoVariable
		}
		if err != nil {
			return err
		}
		variable.UpdatedAt = time.Unix(0, at).UTC()
		return nil
	})
	return variable, err
}

func (v *Vault) readVariable(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM "+v.prefix+"auth_variables WHERE name=?", name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", access.ErrNoVariable
	}
	return value, err
}

// ResolveVariablesTx resolves values within a declaration validation transaction.
func (v *Vault) ResolveVariablesTx(ctx context.Context, tx *sql.Tx) (map[string]string, error) {
	out := map[string]string{}
	rows, err := tx.QueryContext(ctx, "SELECT name,value FROM "+v.prefix+"auth_variables")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		out[name] = value
	}
	return out, rows.Err()
}

// ResolveVariables reads every configured variable outside a transaction.
func (v *Vault) ResolveVariables(ctx context.Context) (map[string]string, error) {
	var out map[string]string
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = v.ResolveVariablesTx(ctx, tx)
		return err
	})
	return out, err
}
