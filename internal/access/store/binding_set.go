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

// bindingsTx reads the bindings the SQL condition selects, by principal.
func (s *Store) bindingsTx(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]access.Binding, error) {
	rows, err := tx.QueryContext(ctx, "SELECT principal,role,prefix,element_type FROM "+s.bindings+" WHERE "+where+" ORDER BY principal,role,prefix,element_type", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bindings := []access.Binding{}
	for rows.Next() {
		var principal string
		var assignment access.Assignment
		if err := rows.Scan(&principal, &assignment.Role, &assignment.Condition.Prefix, &assignment.Condition.ElementType); err != nil {
			return nil, err
		}
		if len(bindings) == 0 || bindings[len(bindings)-1].Principal != principal {
			bindings = append(bindings, access.Binding{Principal: principal, Kind: access.KindOfPrincipal(principal)})
		}
		last := &bindings[len(bindings)-1]
		last.Roles = append(last.Roles, assignment)
	}
	return bindings, rows.Err()
}

// assignmentsTx reads what one principal is assigned.
func (s *Store) assignmentsTx(ctx context.Context, tx *sql.Tx, principal string) ([]access.Assignment, error) {
	bindings, err := s.bindingsTx(ctx, tx, "principal=?", principal)
	if err != nil || len(bindings) == 0 {
		return []access.Assignment{}, err
	}
	return bindings[0].Roles, nil
}

func (s *Store) bindingSetTx(ctx context.Context, tx *sql.Tx, scope access.BindingScope) ([]access.Binding, error) {
	where, args := "TRUE", []any{}
	if scope.Role != "" {
		if !scope.Role.Valid() {
			if _, err := s.getRoleTx(ctx, tx, string(scope.Role)); err != nil {
				return nil, err
			}
		}
		where += " AND principal IN (SELECT principal FROM " + s.bindings + " WHERE role=?)"
		args = append(args, string(scope.Role))
	}
	if scope.Principal != "" {
		where += " AND principal=?"
		args = append(args, scope.Principal)
	}
	if scope.Prefix != "" {
		where += " AND substr(principal,1,length(?))=?"
		args = append(args, scope.Prefix, scope.Prefix)
	}
	return s.bindingsTx(ctx, tx, where, args...)
}

// inScope keeps the assignments a scope addresses: a role's scope leaves out
// the other roles of its principals.
func inScope(scope access.BindingScope, bindings []access.Binding) []access.Binding {
	if scope.Role == "" {
		return bindings
	}
	scoped := make([]access.Binding, 0, len(bindings))
	for _, binding := range bindings {
		binding.Roles = slices.DeleteFunc(slices.Clone(binding.Roles), func(a access.Assignment) bool { return a.Role != scope.Role })
		scoped = append(scoped, binding)
	}
	return scoped
}

func bindingETag(scope access.BindingScope, bindings []access.Binding) string {
	type assigned struct {
		Principal string
		Roles     []access.Assignment
	}
	assignments := make([]assigned, 0, len(bindings))
	for _, binding := range inScope(scope, bindings) {
		assignments = append(assignments, assigned{binding.Principal, binding.Roles})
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
		add, remove := edit.Add, edit.Remove
		if edit.Replace != nil {
			add, remove = *edit.Replace, inScope(scope, current)
		}
		if edit.Condition.CreateOnly && !slices.ContainsFunc(add, func(b access.Binding) bool { return len(b.Roles) > 0 }) {
			return fmt.Errorf("%w: creating a binding requires at least one role", access.ErrInvalidRole)
		}
		for _, bindings := range [][]access.Binding{add, edit.Remove} {
			for _, binding := range bindings {
				if scope.Principal != "" && binding.Principal != scope.Principal {
					return access.ErrInvalidPrincipal
				}
				for _, assignment := range binding.Roles {
					if scope.Role != "" && assignment.Role != scope.Role {
						return access.ErrInvalidRole
					}
				}
				if err := s.checkBindingPrincipalTx(ctx, tx, binding.Principal); err != nil {
					return err
				}
			}
		}
		for _, binding := range add {
			grants, err := s.resolveGrantsTx(ctx, tx, binding.Roles)
			if err != nil {
				return err
			}
			for _, grant := range grants {
				if err := grant.Check(); err != nil {
					return err
				}
				if err := access.CheckCeiling(caller, grant.Permissions, grant.Condition); err != nil {
					return err
				}
			}
		}
		// An exact removal remains valid even when a role edit has left
		// the assignment with no applicable permissions.
		for _, binding := range edit.Remove {
			for _, assignment := range binding.Roles {
				if err := assignment.Condition.Check(); err != nil {
					return err
				}
				if assigns(add, binding.Principal, assignment) {
					return fmt.Errorf("role appears in add and remove: %w", access.ErrInvalidRole)
				}
				if !assigns(current, binding.Principal, assignment) {
					return fmt.Errorf("%w: %s is not assigned %s", access.ErrNoBinding, binding.Principal, assignment)
				}
			}
		}
		return s.keepAdministrator(ctx, tx, func() error {
			return s.changeBindingsTx(ctx, tx, add, remove, caller.ID)
		})
	})
}

func assigns(bindings []access.Binding, principal string, assignment access.Assignment) bool {
	return slices.ContainsFunc(bindings, func(b access.Binding) bool {
		return b.Principal == principal && slices.Contains(b.Roles, assignment)
	})
}

// changeBindingsTx applies the difference and revokes the sessions of the
// accounts it changes. An assignment both removed and added stays as it is.
func (s *Store) changeBindingsTx(ctx context.Context, tx *sql.Tx, add, remove []access.Binding, actor string) error {
	wanted := map[string][]access.Assignment{}
	for _, binding := range add {
		wanted[binding.Principal] = append(wanted[binding.Principal], binding.Roles...)
	}
	changed := map[string]bool{}
	for _, binding := range remove {
		for _, assignment := range binding.Roles {
			if slices.Contains(wanted[binding.Principal], assignment) {
				continue
			}
			result, err := tx.ExecContext(ctx, "DELETE FROM "+s.bindings+" WHERE principal=? AND role=? AND prefix=? AND element_type=?", binding.Principal, string(assignment.Role), assignment.Condition.Prefix, assignment.Condition.ElementType)
			if err != nil {
				return err
			}
			removed, err := result.RowsAffected()
			if err != nil {
				return err
			}
			changed[binding.Principal] = changed[binding.Principal] || removed > 0
		}
	}
	for principal, assignments := range wanted {
		for _, assignment := range assignments {
			added, err := s.addAssignmentTx(ctx, tx, principal, assignment, actor)
			if err != nil {
				return err
			}
			changed[principal] = changed[principal] || added
		}
	}
	for principal, changed := range changed {
		if kind := access.KindOfPrincipal(principal); !changed || kind != access.BindingUser && kind != access.BindingService {
			continue
		}
		if err := s.revokeSessionsTx(ctx, tx, strings.TrimPrefix(principal, access.ServicePrincipalPrefix)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) addAssignmentTx(ctx context.Context, tx *sql.Tx, principal string, assignment access.Assignment, actor string) (bool, error) {
	result, err := tx.ExecContext(ctx, "INSERT INTO "+s.bindings+"(principal,role,prefix,element_type,created,created_by) VALUES(?,?,?,?,?,?) ON CONFLICT(principal,role,prefix,element_type) DO NOTHING", principal, string(assignment.Role), assignment.Condition.Prefix, assignment.Condition.ElementType, time.Now().UTC().UnixNano(), actor)
	if err != nil {
		return false, err
	}
	added, err := result.RowsAffected()
	return added > 0, err
}

func (s *Store) checkBindingPrincipalTx(ctx context.Context, tx *sql.Tx, principal string) error {
	kind := access.KindOfPrincipal(principal)
	if kind == access.BindingWorkflow {
		// Publication settles these bindings, so one may precede its workflow.
		_, _, err := access.ParseWorkflowPrincipal(principal)
		return err
	}
	if kind == access.BindingTrial {
		return fmt.Errorf("%w: a trial binds the roles of its jobs, and stopping it removes them", access.ErrInvalidPrincipal)
	}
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
