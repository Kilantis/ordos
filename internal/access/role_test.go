package access_test

import (
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestRole_GrantsOnlyKnownPermissions(t *testing.T) {
	// Catch invalid role definitions before they deny requests at runtime.
	for _, role := range access.Roles() {
		for _, permission := range role.Permissions() {
			if !permission.Valid() {
				t.Errorf("role %s grants undeclared permission %q", role, permission)
			}
		}
	}
}

func TestRole_BuiltInRolesAreNested(t *testing.T) {
	// Broader built-in roles should not require a second role for narrower grants.
	for _, permission := range access.RoleUser.Permissions() {
		if !access.RoleOperator.Holds(permission) {
			t.Errorf("operator lacks user permission %s", permission)
		}
	}
	for _, permission := range access.RoleViewer.Permissions() {
		if !access.RoleUser.Holds(permission) {
			t.Errorf("user lacks viewer permission %s", permission)
		}
	}
}

func TestRole_OperatorHasAllPermissions(t *testing.T) {
	// New permissions must remain available to operators.
	for _, permission := range access.Permissions() {
		if !access.RoleOperator.Holds(permission) {
			t.Errorf("operator lacks declared permission %s", permission)
		}
	}
}

func TestRole_ViewerIsReadOnly(t *testing.T) {
	// Adding a mutation would elevate every viewer.
	for _, permission := range access.RoleViewer.Permissions() {
		if permission.Changes() {
			t.Errorf("viewer grants mutating permission %s", permission)
		}
	}
}

func TestRole_UserCannotControlExistingWork(t *testing.T) {
	// Stopping, pausing, and resuming existing work are operator actions.
	for _, permission := range []access.Permission{
		access.RunsStop, access.RunsResume, access.RunsPause,
		access.WorkflowsResume, access.WorkflowsPause, access.WorkflowsStop,
		access.ProjectResume, access.ProjectStandby,
	} {
		if access.RoleUser.Holds(permission) {
			t.Errorf("user grants operator-only permission %s", permission)
		}
	}
}

func TestRole_PublishedDefinitionsReadersReadVersions(t *testing.T) {
	for _, role := range access.Roles() {
		reads := role.Holds(access.DefinitionsGet)
		if role.Holds(access.DefinitionsVersionsList) != reads || role.Holds(access.DefinitionsVersionsGet) != reads {
			t.Errorf("role %s: definitions versions grants differ from definitions.get (%v)", role, reads)
		}
	}
}

func TestRole_UnknownRoleGrantsNothing(t *testing.T) {
	// Unknown role names must fail closed.
	unknown := access.Role("admin")
	if unknown.Valid() {
		t.Fatal("undeclared role is valid")
	}
	for _, permission := range access.Permissions() {
		if unknown.Holds(permission) {
			t.Errorf("undeclared role grants %s", permission)
		}
	}
	if permissions := unknown.Permissions(); len(permissions) != 0 {
		t.Errorf("undeclared role permissions = %v, want none", permissions)
	}
}

func TestCaller_PermissionsReturnsOrderedUnion(t *testing.T) {
	caller := access.Caller{Roles: access.Everywhere(access.RoleViewer, access.RoleUser)}
	want := slices.DeleteFunc(access.Permissions(), func(p access.Permission) bool { return !access.RoleUser.Holds(p) })
	if held := caller.Permissions(); !slices.Equal(held, want) {
		t.Fatalf("viewer and user union = %v, want the user's permissions in catalog order %v", held, want)
	}
	if none := (access.Caller{}).Permissions(); len(none) != 0 {
		t.Errorf("permissions without a role = %v, want none", none)
	}
}

func TestRole_PermissionsReturnsCopy(t *testing.T) {
	// Caller mutations must not change the role's grants.
	permissions := access.RoleViewer.Permissions()
	if len(permissions) == 0 {
		t.Fatal("viewer has no permissions")
	}
	permissions[0] = "runs.raed"
	if again := access.RoleViewer.Permissions(); again[0] == "runs.raed" {
		t.Fatal("modifying returned permissions changed the role's grants")
	}
}
