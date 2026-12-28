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
		return s.keepAdministrator(ctx, tx, func() error {
			if allowMissing {
				_, err := tx.ExecContext(ctx, "INSERT INTO "+s.customRoles+"(name,permissions,created,updated) VALUES(?,?,?,?) "+
					"ON CONFLICT(name) DO UPDATE SET permissions=excluded.permissions,updated=excluded.updated",
					role.Name, string(encoded), now, now)
				return err
			}
			result, err := tx.ExecContext(ctx, "UPDATE "+s.customRoles+" SET permissions=?,updated=? WHERE name=?", string(encoded), now, role.Name)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err == nil && count == 0 {
				return access.ErrNoRole
			}
			return err
		})
	})
}

// DeleteRole refuses to remove a role a binding still assigns.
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
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.bindings+" WHERE role=?", name).Scan(&inUse); err != nil {
			return err
		}
		if inUse > 0 {
			return access.ErrRoleInUse
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.customRoles+" WHERE name=?", name)
		return err
	})
}

// Read assignments and permissions together. A role can change after an
// assignment is withdrawn, so separate reads could grant rights never held.
func (s *Store) accountGrantsTx(ctx context.Context, tx *sql.Tx, caller *access.Caller, principal string) error {
	roles, err := s.assignmentsTx(ctx, tx, principal)
	if err != nil {
		return err
	}
	caller.Roles = roles
	caller.Grants, err = s.resolveGrantsTx(ctx, tx, roles)
	return err
}

// ResolveGrants reads the current permissions of the assigned roles.
func (s *Store) ResolveGrants(ctx context.Context, assignments []access.Assignment) ([]access.Grant, error) {
	var grants []access.Grant
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		grants, err = s.resolveGrantsTx(ctx, tx, assignments)
		return err
	})
	return grants, err
}

func (s *Store) resolveGrantsTx(ctx context.Context, tx *sql.Tx, assignments []access.Assignment) ([]access.Grant, error) {
	grants := access.BuiltinGrants(assignments)
	// The same role may appear under several conditions.
	custom := make(map[access.Role][]access.Permission)
	for i, grant := range grants {
		if grant.Role.Valid() {
			continue
		}
		if _, found := custom[grant.Role]; !found {
			role, err := s.getRoleTx(ctx, tx, string(grant.Role))
			if err != nil {
				return nil, fmt.Errorf("resolve role %q: %w", grant.Role, err)
			}
			custom[grant.Role] = role.Permissions
		}
		grants[i].Permissions = custom[grant.Role]
	}
	return grants, nil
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
