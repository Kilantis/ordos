package access_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestPermission_UsesResourceVerbFormat(t *testing.T) {
	// Changes relies on this format to classify the action.
	for _, permission := range access.Permissions() {
		resource, verb, found := strings.Cut(string(permission), ".")
		if !found || resource == "" || verb == "" {
			t.Errorf("permission %q must use resource.verb format", permission)
		}
	}
}

func TestPermission_SeparatesListAndRead(t *testing.T) {
	// Enumerating runs exposes information beyond reading a run with a known ID.
	if access.RunsList == access.RunsGet {
		t.Fatal("RunsList and RunsGet must be distinct permissions")
	}
	if !access.RoleViewer.Holds(access.RunsList) || !access.RoleViewer.Holds(access.RunsGet) {
		t.Fatal("viewer must have both RunsList and RunsGet")
	}
}

func TestPermission_ClassifiesMutations(t *testing.T) {
	// Misclassifying a mutation as a read would bypass the session origin check.
	for _, test := range []struct {
		permission access.Permission
		changes    bool
	}{
		{access.RunsList, false},
		{access.RunsGet, false},
		{access.RunsCreate, true},
		{access.DefinitionsGet, false},
		{access.DefinitionsDraftsCreate, true},
		{access.DefinitionsDraftsPublish, true},
		{access.WorkflowsPause, true},
	} {
		if got := test.permission.Changes(); got != test.changes {
			t.Errorf("%s.Changes() = %v, want %v", test.permission, got, test.changes)
		}
	}
}

func TestPermission_UnknownVerbsRequireOriginCheck(t *testing.T) {
	// Unknown actions must fail closed.
	if !access.Permission("runs.frobnicate").Changes() {
		t.Fatal("unknown verb must require an origin check")
	}
	if !access.Permission("nodot").Changes() {
		t.Fatal("permission without a verb must require an origin check")
	}
}

func TestPermission_RejectsUnknownPermissions(t *testing.T) {
	// Values parsed from text require validation as well as a Permission type.
	for _, wrong := range []access.Permission{"", "runs.raed", "runs", "RUNS.READ", "runs.write"} {
		if wrong.Valid() {
			t.Errorf("undeclared permission %q is valid", wrong)
		}
	}
	for _, permission := range access.Permissions() {
		if !permission.Valid() {
			t.Errorf("declared permission %s is invalid", permission)
		}
	}
}

func TestPermission_HealthIsPublic(t *testing.T) {
	// Monitoring clients have no role and must still reach health checks.
	for _, permission := range access.Permissions() {
		if resource, _, _ := strings.Cut(string(permission), "."); resource == "health" {
			t.Errorf("permission list contains %s; health must remain public", permission)
		}
	}
	for _, wrong := range []access.Permission{"health.read", "health.list"} {
		if wrong.Valid() {
			t.Errorf("%s is valid; health must remain public", wrong)
		}
	}
}

func TestPermission_PermissionsReturnsCopy(t *testing.T) {
	// Mutating a returned slice must not change future authorization decisions.
	permissions := access.Permissions()
	if len(permissions) == 0 {
		t.Fatal("permission list is empty")
	}
	permissions[0] = "runs.raed"
	again := access.Permissions()
	if again[0] == "runs.raed" {
		t.Fatal("modifying the returned permissions changed a subsequent result")
	}
}
