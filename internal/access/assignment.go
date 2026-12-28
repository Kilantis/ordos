package access

import (
	"cmp"
	"fmt"
	"slices"
)

// Assignment is a role given to a principal, everywhere or under a condition.
type Assignment struct {
	Role      Role      `json:"role"`
	Condition Condition `json:"condition,omitzero" doc:"What the role is limited to. Omission sets no limit."`
}

func (a Assignment) String() string {
	if a.Condition == (Condition{}) {
		return a.Role.String()
	}
	return a.Role.String() + " (" + a.Condition.String() + ")"
}

// Everywhere assigns roles without a condition.
func Everywhere(roles ...Role) []Assignment {
	assignments := make([]Assignment, 0, len(roles))
	for _, role := range roles {
		assignments = append(assignments, Assignment{Role: role})
	}
	return assignments
}

// SortAssignments orders assignments by role then condition, without repeats.
func SortAssignments(assignments []Assignment) []Assignment {
	slices.SortFunc(assignments, func(a, b Assignment) int {
		return cmp.Or(
			cmp.Compare(a.Role, b.Role),
			cmp.Compare(a.Condition.Prefix, b.Condition.Prefix),
			cmp.Compare(a.Condition.ElementType, b.Condition.ElementType),
		)
	})
	return slices.Compact(assignments)
}

// Grant is an assignment with the permissions of its role.
type Grant struct {
	Assignment
	Permissions []Permission
}

// Check refuses a condition that is invalid or leaves the role without any
// permission.
func (g Grant) Check() error {
	if g.Condition == (Condition{}) {
		return nil
	}
	if err := g.Condition.Check(); err != nil {
		return err
	}
	if !slices.ContainsFunc(g.Permissions, func(p Permission) bool { return p.accepts(g.Condition) }) {
		return fmt.Errorf("%w: role %s grants nothing limited to %s", ErrInvalidCondition, g.Role, g.Condition)
	}
	return nil
}

// gives reports whether the grant holds the permission on some resource.
func (g Grant) gives(want Permission) bool {
	return want.accepts(g.Condition) && slices.Contains(g.Permissions, want)
}

// BuiltinGrants resolves the built-in roles; other roles grant nothing.
func BuiltinGrants(assignments []Assignment) []Grant {
	grants := make([]Grant, 0, len(assignments))
	for _, assignment := range assignments {
		grants = append(grants, Grant{Assignment: assignment, Permissions: assignment.Role.Permissions()})
	}
	return grants
}
