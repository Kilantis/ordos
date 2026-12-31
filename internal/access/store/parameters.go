package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// SetParameterDeleteCheck refuses removal of a parameter a definition or an
// unfinished run still needs, inside the deleting transaction.
func (v *Vault) SetParameterDeleteCheck(check func(context.Context, *sql.Tx, string) error) {
	v.parameterDeleteCheck = check
}

// PutParameter creates or replaces a parameter. Fails with access.ErrNoParameter
// unless the name already exists, or allowMissing is set to create it.
func (v *Vault) PutParameter(ctx context.Context, name, value, actor string, allowMissing bool) error {
	if err := access.CheckParameter(name, value); err != nil {
		return err
	}
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if allowMissing {
			_, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_parameters(name,value,updated_at,updated_by) VALUES(?,?,?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at,updated_by=excluded.updated_by", name, value, time.Now().UnixNano(), actor)
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_parameters SET value=?,updated_at=?,updated_by=? WHERE name=?", value, time.Now().UnixNano(), actor, name)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoParameter
		}
		return nil
	})
}

func (v *Vault) DeleteParameter(ctx context.Context, name string) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if v.parameterDeleteCheck != nil {
			if err := v.parameterDeleteCheck(ctx, tx, name); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_parameters WHERE name=?", name)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoParameter
		}
		return nil
	})
}

// ListParameters pages by name. The filter matches a literal substring, without
// wildcards, so a name containing pattern characters can still be found.
func (v *Vault) ListParameters(ctx context.Context, query access.CredentialQuery) ([]access.ParameterMetadata, error) {
	if query.Limit < 1 || query.Limit > 200 {
		return nil, access.ErrInvalidParameter
	}
	direction, comparison := "ASC", ">"
	if query.Descending {
		direction, comparison = "DESC", "<"
	}
	out := []access.ParameterMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT name,updated_at,substr(value,1,240) FROM "+v.prefix+"auth_parameters WHERE (?='' OR name"+comparison+"?) AND instr(lower(name),lower(?))>0 AND substr(name,1,length(?))=? ORDER BY name "+direction+" LIMIT ?", query.After, query.After, query.Filter, query.Prefix, query.Prefix, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.ParameterMetadata
			var at int64
			if err := rows.Scan(&item.Name, &at, &item.Preview); err != nil {
				return err
			}
			item.UpdatedAt = time.Unix(0, at).UTC()
			item.ETag = access.ChangeTag(item.UpdatedAt)
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (v *Vault) GetParameter(ctx context.Context, name string) (access.Parameter, error) {
	parameter := access.Parameter{Name: name}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		var at int64
		err := tx.QueryRowContext(ctx, "SELECT value,updated_at FROM "+v.prefix+"auth_parameters WHERE name=?", name).Scan(&parameter.Value, &at)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoParameter
		}
		if err != nil {
			return err
		}
		parameter.UpdatedAt = time.Unix(0, at).UTC()
		parameter.ETag = access.ChangeTag(parameter.UpdatedAt)
		return nil
	})
	return parameter, err
}

func (v *Vault) readParameter(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM "+v.prefix+"auth_parameters WHERE name=?", name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", access.ErrNoParameter
	}
	return value, err
}

// ParameterNamesTx checks availability without loading the values into memory.
func (v *Vault) ParameterNamesTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM "+v.prefix+"auth_parameters ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}
