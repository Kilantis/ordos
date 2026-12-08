package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func (s *Store) bindingSetTx(ctx context.Context, tx *sql.Tx, scope access.BindingScope) ([]access.Binding, error) {
	if scope.Role != "" {
		if err := s.checkRolesExistTx(ctx, tx, []access.Role{scope.Role}); err != nil {
			return nil, err
		}
	}
	query := "SELECT principal,kind,roles FROM (SELECT CASE kind WHEN 'service' THEN 'sa:'||id ELSE id END AS principal, kind, roles FROM " + s.identities +
		" UNION ALL SELECT 'fed:'||federation_id||':'||attribute||':'||value, 'federation', roles FROM " + s.federationGrants + ") WHERE json_array_length(roles)>0"
	args := []any{}
	if scope.Principal != "" {
		query += " AND principal=?"
		args = append(args, scope.Principal)
	}
	if scope.Prefix != "" {
		query += " AND substr(principal,1,length(?))=?"
		args = append(args, scope.Prefix, scope.Prefix)
	}
	if scope.Role != "" {
		query += " AND EXISTS (SELECT 1 FROM json_each(roles) WHERE value=?)"
		args = append(args, string(scope.Role))
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY principal", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []access.Binding{}
	for rows.Next() {
		var b access.Binding
		var raw string
		if err := rows.Scan(&b.Principal, &b.Kind, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &b.Roles); err != nil {
			return nil, err
		}
		slices.Sort(b.Roles)
		b.Roles = slices.Compact(b.Roles)
		result = append(result, b)
	}
	return result, rows.Err()
}

func bindingETag(scope access.BindingScope, items []access.Binding) string {
	// Role views depend on membership, not on the principals' other roles.
	assignments := make([]struct {
		Principal string
		Roles     []access.Role
	}, len(items))
	for i, b := range items {
		roles := b.Roles
		if scope.Role != "" {
			roles = []access.Role{scope.Role}
		}
		assignments[i].Principal, assignments[i].Roles = b.Principal, roles
	}
	encoded, _ := json.Marshal(assignments)
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

func (s *Store) ReadBindingSet(ctx context.Context, scope access.BindingScope, after string, limit int) (access.BindingPage, error) {
	page := access.BindingPage{Items: []access.Binding{}}
	if limit < 1 || limit > 200 || scope.Principal != "" && scope.Role != "" {
		return page, access.ErrInvalidPrincipal
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		items, err := s.bindingSetTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		if scope.Principal != "" && len(items) == 0 {
			return access.ErrNoBinding
		}
		page.ETag = bindingETag(scope, items)
		for _, b := range items {
			if b.Principal <= after {
				continue
			}
			if len(page.Items) == limit {
				page.Next = page.Items[len(page.Items)-1].Principal
				break
			}
			b.ETag = bindingETag(access.BindingScope{Principal: b.Principal}, []access.Binding{b})
			page.Items = append(page.Items, b)
		}
		return nil
	})
	return page, err
}

func (s *Store) EditBindingSet(ctx context.Context, scope access.BindingScope, edit access.BindingEdit, caller access.Caller) error {
	if scope.Prefix != "" || scope.Principal != "" && scope.Role != "" {
		return access.ErrInvalidPrincipal
	}
	if edit.Replace != nil && (len(edit.Add) > 0 || len(edit.Remove) > 0) {
		return access.ErrInvalidPrincipal
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.bindingSetTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		exists := scope.Principal == "" || len(current) > 0
		if edit.Condition.CreateOnly && exists {
			return access.ErrBindingConflict
		}
		if !exists && !edit.Condition.AllowMissing {
			return access.ErrNoBinding
		}
		if edit.Condition.ETag != "" && edit.Condition.ETag != bindingETag(scope, current) {
			return access.ErrBindingConflict
		}
		hadAdmin, err := s.hasAdministratorTx(ctx, tx)
		if err != nil {
			return err
		}
		byPrincipal := map[string][]access.Role{}
		for _, b := range current {
			byPrincipal[b.Principal] = slices.Clone(b.Roles)
		}
		// A role view can add a principal who already holds unrelated roles.
		load := func(principal string) error {
			if _, ok := byPrincipal[principal]; ok {
				return nil
			}
			rows, err := s.bindingSetTx(ctx, tx, access.BindingScope{Principal: principal})
			if err != nil {
				return err
			}
			byPrincipal[principal] = []access.Role{}
			if len(rows) > 0 {
				byPrincipal[principal] = rows[0].Roles
			}
			return nil
		}
		validate := func(items []access.Binding) error {
			for _, b := range items {
				if scope.Principal != "" && b.Principal != scope.Principal {
					return access.ErrInvalidPrincipal
				}
				if scope.Role != "" && (len(b.Roles) != 1 || b.Roles[0] != scope.Role) {
					return access.ErrInvalidRole
				}
				if err := s.checkBindingPrincipalTx(ctx, tx, b.Principal); err != nil {
					return err
				}
				if err := s.checkRolesExistTx(ctx, tx, b.Roles); err != nil {
					return err
				}
				if err := load(b.Principal); err != nil {
					return err
				}
			}
			return nil
		}
		additions := edit.Add
		if edit.Replace != nil {
			additions = *edit.Replace
		}
		if err := validate(additions); err != nil {
			return err
		}
		if err := validate(edit.Remove); err != nil {
			return err
		}
		for _, b := range additions {
			granted, err := s.resolvePermissionsTx(ctx, tx, b.Roles)
			if err != nil {
				return err
			}
			if err := access.CheckCeiling(caller, granted); err != nil {
				return err
			}
			for _, removed := range edit.Remove {
				if b.Principal == removed.Principal {
					for _, role := range b.Roles {
						if slices.Contains(removed.Roles, role) {
							return fmt.Errorf("role appears in add and remove: %w", access.ErrInvalidRole)
						}
					}
				}
			}
		}
		if edit.Replace != nil {
			for _, b := range current {
				if scope.Role != "" {
					byPrincipal[b.Principal] = slices.DeleteFunc(byPrincipal[b.Principal], func(r access.Role) bool { return r == scope.Role })
				} else {
					byPrincipal[b.Principal] = []access.Role{}
				}
			}
		}
		for _, b := range additions {
			byPrincipal[b.Principal] = append(byPrincipal[b.Principal], b.Roles...)
		}
		for _, b := range edit.Remove {
			byPrincipal[b.Principal] = slices.DeleteFunc(byPrincipal[b.Principal], func(r access.Role) bool { return slices.Contains(b.Roles, r) })
		}
		for principal, roles := range byPrincipal {
			slices.Sort(roles)
			roles = slices.Compact(roles)
			if err := s.writeBindingTx(ctx, tx, principal, roles, caller.ID); err != nil {
				return err
			}
		}
		if hadAdmin {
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

func (s *Store) checkBindingPrincipalTx(ctx context.Context, tx *sql.Tx, principal string) error {
	kind := access.KindOfPrincipal(principal)
	if kind == access.BindingFederation {
		id, attribute, _, err := access.ParseFederationPrincipal(principal)
		if err != nil {
			return err
		}
		f, err := s.getFederationTx(ctx, tx, id)
		if err != nil {
			return err
		}
		return checkGrantAttribute(f, attribute)
	}
	id := principal
	if kind == access.BindingService {
		id = strings.TrimPrefix(id, access.ServicePrincipalPrefix)
	}
	if err := access.CheckIdentityID(id); err != nil {
		return err
	}
	var found string
	err := tx.QueryRowContext(ctx, "SELECT kind FROM "+s.identities+" WHERE id=?", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return access.ErrNoIdentity
	}
	if err != nil {
		return err
	}
	if found != kind {
		return access.ErrInvalidPrincipal
	}
	return nil
}

func (s *Store) writeBindingTx(ctx context.Context, tx *sql.Tx, principal string, roles []access.Role, actor string) error {
	if roles == nil {
		roles = []access.Role{}
	}
	raw, _ := json.Marshal(roles)
	if access.KindOfPrincipal(principal) == access.BindingFederation {
		id, attribute, value, err := access.ParseFederationPrincipal(principal)
		if err != nil {
			return err
		}
		if len(roles) == 0 {
			_, err = tx.ExecContext(ctx, "DELETE FROM "+s.federationGrants+" WHERE federation_id=? AND attribute=? AND value=?", id, attribute, value)
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.federationGrants+"(id,federation_id,attribute,value,roles,created,created_by) VALUES(?,?,?,?,?,?,?) ON CONFLICT(federation_id,attribute,value) DO UPDATE SET roles=excluded.roles", access.BindingID(principal), id, attribute, value, string(raw), time.Now().UTC().UnixNano(), actor)
		return err
	}
	id := strings.TrimPrefix(principal, access.ServicePrincipalPrefix)
	var previous string
	if err := tx.QueryRowContext(ctx, "SELECT roles FROM "+s.identities+" WHERE id=?", id).Scan(&previous); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoIdentity
		}
		return err
	}
	var previousRoles []access.Role
	if err := json.Unmarshal([]byte(previous), &previousRoles); err != nil {
		return err
	}
	slices.Sort(previousRoles)
	// Role order and duplicates do not change grants and must not revoke sessions.
	if slices.Equal(slices.Compact(previousRoles), roles) {
		return nil
	}
	result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET roles=?,updated=? WHERE id=? AND roles<>?", string(raw), time.Now().UTC().UnixNano(), id, string(raw))
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=?", id)
	return err
}
