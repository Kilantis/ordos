package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// ListRoles returns builtin roles followed by custom roles in name order.
func (s *Store) ListRoles(ctx context.Context) ([]access.RoleDescriptor, error) {
	out := []access.RoleDescriptor{}
	for _, role := range access.Roles() {
		out = append(out, access.RoleDescriptor{Name: role.String(), Builtin: true, Permissions: role.Permissions()})
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT name,permissions FROM "+s.customRoles+" ORDER BY name")
		if err != nil {
			return err
		}
		defer rows.Close()
		var custom []access.RoleDescriptor
		for rows.Next() {
			var name, permissions string
			if err := rows.Scan(&name, &permissions); err != nil {
				return err
			}
			var perms []access.Permission
			if err := json.Unmarshal([]byte(permissions), &perms); err != nil {
				return err
			}
			custom = append(custom, access.RoleDescriptor{Name: name, Builtin: false, Permissions: perms})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out = append(out, custom...)
		return nil
	})
	return out, err
}

// GetRole returns one role's detail, builtin or custom.
func (s *Store) GetRole(ctx context.Context, name string) (access.RoleDescriptor, error) {
	if role := access.Role(name); role.Valid() {
		return access.RoleDescriptor{Name: role.String(), Builtin: true, Permissions: role.Permissions()}, nil
	}
	var out access.RoleDescriptor
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.getRoleTx(ctx, tx, name)
		return err
	})
	return out, err
}

func (s *Store) getRoleTx(ctx context.Context, tx *sql.Tx, name string) (access.RoleDescriptor, error) {
	var permissions string
	err := tx.QueryRowContext(ctx, "SELECT permissions FROM "+s.customRoles+" WHERE name=?", name).Scan(&permissions)
	if errors.Is(err, sql.ErrNoRows) {
		return access.RoleDescriptor{}, access.ErrNoRole
	}
	if err != nil {
		return access.RoleDescriptor{}, err
	}
	var perms []access.Permission
	if err := json.Unmarshal([]byte(permissions), &perms); err != nil {
		return access.RoleDescriptor{}, err
	}
	return access.RoleDescriptor{Name: name, Builtin: false, Permissions: perms}, nil
}

// PutRole creates or replaces a custom role. The caller (API layer) must
// perform the privilege-ceiling check against the acting caller's freshly
// resolved permissions before calling PutRole; this method only enforces
// structural validity. Fails with ErrNoRole unless the role already exists,
// or allowMissing is set to create it.
func (s *Store) PutRole(ctx context.Context, role access.CustomRole, allowMissing bool) error {
	if err := access.CheckRoleName(role.Name); err != nil {
		return err
	}
	for _, permission := range role.Permissions {
		if !permission.Valid() {
			return fmt.Errorf("%w: unknown permission %q", access.ErrInvalidRole, permission)
		}
	}
	encoded, err := json.Marshal(dedupePermissions(role.Permissions))
	if err != nil {
		return err
	}
	now := time.Now().UTC().UnixNano()
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		hadAdministrator, err := s.hasAdministratorTx(ctx, tx)
		if err != nil {
			return err
		}
		if allowMissing {
			_, err = tx.ExecContext(ctx, "INSERT INTO "+s.customRoles+"(name,permissions,created,updated) VALUES(?,?,?,?) "+
				"ON CONFLICT(name) DO UPDATE SET permissions=excluded.permissions,updated=excluded.updated",
				role.Name, string(encoded), now, now)
			if err != nil {
				return err
			}
		} else {
			result, err := tx.ExecContext(ctx, "UPDATE "+s.customRoles+" SET permissions=?,updated=? WHERE name=?", string(encoded), now, role.Name)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count == 0 {
				return access.ErrNoRole
			}
		}
		if hadAdministrator {
			remains, err := s.hasAdministratorTx(ctx, tx)
			if err != nil {
				return err
			}
			if !remains {
				return access.ErrLastAdministrator
			}
		}
		return nil
	})
}

// DeleteRole refuses to remove a role still referenced by an identity's
// roles or an IAM binding (federation grant), preventing an orphaned
// reference from silently losing its meaning.
func (s *Store) DeleteRole(ctx context.Context, name string) error {
	if err := access.CheckRoleName(name); err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.customRoles+" WHERE name=?", name).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return access.ErrNoRole
		}
		var inUse int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.identities+" WHERE EXISTS (SELECT 1 FROM json_each(roles) WHERE value=?)", name).Scan(&inUse); err != nil {
			return err
		}
		if inUse == 0 {
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.federationGrants+" WHERE EXISTS (SELECT 1 FROM json_each(roles) WHERE value=?)", name).Scan(&inUse); err != nil {
				return err
			}
		}
		if inUse > 0 {
			return access.ErrRoleInUse
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.customRoles+" WHERE name=?", name)
		return err
	})
}

// ResolvePermissions unions current builtin and custom permissions; unknown roles grant nothing.
func (s *Store) ResolvePermissions(ctx context.Context, roles []access.Role) ([]access.Permission, error) {
	var out []access.Permission
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.resolvePermissionsTx(ctx, tx, roles)
		return err
	})
	return out, err
}

func (s *Store) resolvePermissionsTx(ctx context.Context, tx *sql.Tx, roles []access.Role) ([]access.Permission, error) {
	granted := make(map[access.Permission]bool)
	for _, permission := range access.Grants(roles) {
		granted[permission] = true
	}
	seen := make(map[access.Role]bool)
	for _, role := range roles {
		if role.Valid() || seen[role] {
			continue
		}
		seen[role] = true
		descriptor, err := s.getRoleTx(ctx, tx, string(role))
		if err != nil && !errors.Is(err, access.ErrNoRole) {
			return nil, err
		}
		for _, permission := range descriptor.Permissions {
			granted[permission] = true
		}
	}
	out := []access.Permission{}
	for _, permission := range access.Permissions() {
		if granted[permission] {
			out = append(out, permission)
		}
	}
	return out, nil
}

func dedupePermissions(permissions []access.Permission) []access.Permission {
	seen := map[access.Permission]struct{}{}
	out := make([]access.Permission, 0, len(permissions))
	for _, permission := range permissions {
		if _, ok := seen[permission]; ok {
			continue
		}
		seen[permission] = struct{}{}
		out = append(out, permission)
	}
	return out
}
