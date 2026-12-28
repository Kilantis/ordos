package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"code.kilantis.com/ordos/internal/access"
)

// JobGrantsTx reads the roles of a job and those of its workflow in the same
// snapshot as the attempt. A trial can lose assignments but cannot acquire
// new ones through a later publication. A nil filter keeps all assignments.
func (s *Store) JobGrantsTx(ctx context.Context, tx *sql.Tx, workflow, job string, declared []access.Assignment) ([]access.Assignment, []access.Grant, error) {
	roles, err := s.jobRolesTx(ctx, tx, workflow, job)
	if err != nil {
		return nil, nil, err
	}
	if declared != nil {
		roles = slices.DeleteFunc(roles, func(role access.Assignment) bool { return !slices.Contains(declared, role) })
	}
	grants, err := s.resolveGrantsTx(ctx, tx, roles)
	return roles, grants, err
}

func (s *Store) jobRolesTx(ctx context.Context, tx *sql.Tx, workflow, job string) ([]access.Assignment, error) {
	bindings, err := s.bindingsTx(ctx, tx, "principal IN (?,?)", access.WorkflowPrincipal(workflow, ""), access.WorkflowPrincipal(workflow, job))
	roles := []access.Assignment{}
	for _, binding := range bindings {
		roles = append(roles, binding.Roles...)
	}
	return access.SortAssignments(roles), err
}

// WorkflowRoleChangesTx compares the roles the definitions declare with the
// current bindings of workflows and jobs. Each change says whether the caller
// may make it.
func (s *Store) WorkflowRoleChangesTx(ctx context.Context, tx *sql.Tx, declared []access.Binding, caller access.Caller) ([]access.RoleChange, error) {
	changes, err := s.compareWorkflowRolesTx(ctx, tx, declared)
	if err != nil {
		return nil, err
	}
	for i, change := range changes {
		var refusal *access.Refusal
		if err := s.allowRoleChangeTx(ctx, tx, change, caller); errors.As(err, &refusal) {
			changes[i].Refused = refusal.Error()
		} else if err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func (s *Store) compareWorkflowRolesTx(ctx context.Context, tx *sql.Tx, declared []access.Binding) ([]access.RoleChange, error) {
	current, err := s.bindingsTx(ctx, tx, "principal GLOB ?", access.WorkflowPrincipalPrefix+"*")
	if err != nil {
		return nil, err
	}
	wanted, held := assignmentsByPrincipal(declared), assignmentsByPrincipal(current)
	var principals []string
	for _, binding := range slices.Concat(declared, current) {
		principals = append(principals, binding.Principal)
	}
	slices.Sort(principals)
	changes := []access.RoleChange{}
	for _, principal := range slices.Compact(principals) {
		change := access.RoleChange{Principal: principal, Add: without(wanted[principal], held[principal]), Remove: without(held[principal], wanted[principal])}
		if len(change.Add)+len(change.Remove) == 0 {
			continue
		}
		if change.Workflow, change.Job, err = access.ParseWorkflowPrincipal(principal); err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// PublishWorkflowRolesTx gives workflows and jobs the roles the definitions
// declare. Without a difference it needs no permission; otherwise the caller
// makes each change with its own rights, as through the bindings.
func (s *Store) PublishWorkflowRolesTx(ctx context.Context, tx *sql.Tx, declared []access.Binding, caller access.Caller) error {
	changes, err := s.compareWorkflowRolesTx(ctx, tx, declared)
	if err != nil || len(changes) == 0 {
		return err
	}
	var add, remove []access.Binding
	for _, change := range changes {
		if err := s.allowRoleChangeTx(ctx, tx, change, caller); err != nil {
			return fmt.Errorf("changing the roles of %s: %w", change.Principal, err)
		}
		add = append(add, access.Binding{Principal: change.Principal, Roles: change.Add})
		remove = append(remove, access.Binding{Principal: change.Principal, Roles: change.Remove})
	}
	return s.changeBindingsTx(ctx, tx, add, remove, caller.ID)
}

// allowRoleChangeTx applies the rules of an edit through the bindings.
func (s *Store) allowRoleChangeTx(ctx context.Context, tx *sql.Tx, change access.RoleChange, caller access.Caller) error {
	grants, err := s.resolveGrantsTx(ctx, tx, change.Add)
	if err != nil {
		return err
	}
	for _, grant := range grants {
		if err := grant.Check(); err != nil {
			return err
		}
	}
	if err := caller.Allow(access.IAMBindingsUpdate, access.Condition{}); err != nil {
		return err
	}
	for _, grant := range grants {
		if err := access.CheckCeiling(caller, grant.Permissions, grant.Condition); err != nil {
			return err
		}
	}
	return nil
}

func assignmentsByPrincipal(bindings []access.Binding) map[string][]access.Assignment {
	held := map[string][]access.Assignment{}
	for _, binding := range bindings {
		held[binding.Principal] = append(held[binding.Principal], binding.Roles...)
	}
	return held
}

// without returns the sorted set difference between two lists of assignments.
func without(assignments, others []access.Assignment) []access.Assignment {
	present := make(map[access.Assignment]bool, len(others))
	for _, assignment := range others {
		present[assignment] = true
	}
	left := []access.Assignment{}
	for _, assignment := range assignments {
		if !present[assignment] {
			left = append(left, assignment)
		}
	}
	return access.SortAssignments(left)
}
