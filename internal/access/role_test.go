package access_test

import (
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
		access.RunsStepsStop, access.RunsStop, access.RunsResume,
		access.WorkflowsPause, access.WorkflowsResume, access.WorkflowsStop,
		access.ProjectStandby, access.ProjectResume,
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

func TestRole_DraftEditorsShareTheirPresence(t *testing.T) {
	for _, role := range access.Roles() {
		edits := role.Holds(access.DefinitionsDraftsUpdate)
		if role.Holds(access.DefinitionsDraftsPresenceUpdate) != edits || role.Holds(access.DefinitionsDraftsPresenceList) != edits {
			t.Errorf("role %s: draft presence grants differ from definitions.drafts.update (%v)", role, edits)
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

func TestRole_GrantsReturnsOrderedUnion(t *testing.T) {
	// Permission displays and ceiling checks use this deterministic union.
	grants := access.Grants([]access.Role{access.RoleViewer, access.RoleUser})
	want := access.RoleUser.Permissions()
	if len(grants) != len(want) {
		t.Fatalf("viewer and user union = %v, want user permissions %v", grants, want)
	}
	for index := range grants {
		if grants[index] != want[index] {
			t.Fatalf("permission union = %v, want declaration order %v without duplicates", grants, want)
		}
	}
	if none := access.Grants(nil); len(none) != 0 {
		t.Errorf("Grants(nil) = %v, want none", none)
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
