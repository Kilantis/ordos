package access_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
)

// served is the test project's interface origin.
const served = "https://ordos.example"

// guard creates a guard for the test project.
func guard(t *testing.T) *access.Guard {
	t.Helper()
	result, err := access.NewGuard(served)
	if err != nil {
		t.Fatalf("NewGuard: %v", err)
	}
	return result
}

func TestGuard_RejectsCallerWithoutRoles(t *testing.T) {
	// Authentication alone grants no permissions.
	err := guard(t).Check(access.Caller{Proof: access.ByServiceToken}, access.RunsList)
	var refusal *access.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("caller without roles: got %v, want Refusal", err)
	}
	if refusal.Want != access.RunsList {
		t.Fatalf("Refusal.Want = %s, want %s", refusal.Want, access.RunsList)
	}
	if !strings.Contains(refusal.Error(), string(access.RunsList)) {
		t.Fatalf("refusal %q omits the missing permission", refusal)
	}
}

func TestGuard_RefusalIncludesPermissionAndRoles(t *testing.T) {
	// The API needs the missing permission to display an actionable error.
	err := guard(t).Check(access.Caller{Roles: access.Everywhere(access.RoleViewer), Proof: access.ByServiceToken}, access.RunsCreate)
	var refusal *access.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("viewer creating a run: got %v, want Refusal", err)
	}
	if refusal.Want != access.RunsCreate {
		t.Fatalf("Refusal.Want = %s, want %s", refusal.Want, access.RunsCreate)
	}
	message := refusal.Error()
	if !strings.Contains(message, string(access.RunsCreate)) || !strings.Contains(message, string(access.RoleViewer)) {
		t.Fatalf("refusal %q must include the required permission and caller's role", message)
	}
}

func TestGuard_AcceptsGrantFromAnyRole(t *testing.T) {
	// A caller's permissions are the union of their roles, so a second role
	// adds and never takes away.
	who := access.Caller{Roles: access.Everywhere(access.RoleViewer, access.RoleUser), Proof: access.ByServiceToken}
	if err := guard(t).Check(who, access.RunsCreate); err != nil {
		t.Fatalf("combined viewer and user roles denied %s: %v", access.RunsCreate, err)
	}
}

func TestGuard_RejectsForeignSessionMutation(t *testing.T) {
	// Browsers attach session credentials automatically, so mutations require
	// the project's origin even when the session has sufficient permissions.
	who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.BySession, Origin: "https://elsewhere.example"}
	err := guard(t).Check(who, access.RunsCreate)
	if !errors.Is(err, access.ErrForeignOrigin) {
		t.Fatalf("foreign session mutation: got %v, want ErrForeignOrigin", err)
	}
}

func TestGuard_OriginDiagnosticPreservesUTF8(t *testing.T) {
	origin := strings.Repeat("a", 63) + "é.example"
	err := guard(t).Check(access.Caller{
		Roles: access.Everywhere(access.RoleOperator), Proof: access.BySession, Origin: origin,
	}, access.RunsCreate)
	if !errors.Is(err, access.ErrForeignOrigin) {
		t.Fatalf("foreign origin: %v", err)
	}
	if !utf8.ValidString(err.Error()) || strings.Contains(err.Error(), `\xc3`) {
		t.Fatalf("diagnostic split a UTF-8 character: %s", err)
	}
}

func TestGuard_AcceptsForeignSessionRead(t *testing.T) {
	// Origin checks apply to mutations only.
	who := access.Caller{Roles: access.Everywhere(access.RoleViewer), Proof: access.BySession, Origin: "https://elsewhere.example"}
	if err := guard(t).Check(who, access.RunsList); err != nil {
		t.Fatalf("foreign session read denied: %v", err)
	}
}

func TestGuard_AcceptsSameOriginSessionMutation(t *testing.T) {
	// The configured interface must remain able to submit mutations.
	who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.BySession, Origin: served}
	if err := guard(t).Check(who, access.WorkflowsStop); err != nil {
		t.Fatalf("same-origin operator mutation denied: %v", err)
	}
}

func TestGuard_AcceptsServiceTokenFromAnyOrigin(t *testing.T) {
	// Clients supply bearer tokens explicitly; session origin rules do not apply.
	who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.ByServiceToken, Origin: "https://elsewhere.example"}
	if err := guard(t).Check(who, access.ProjectStandby); err != nil {
		t.Fatalf("service token from a foreign origin denied: %v", err)
	}
}

func TestGuard_ChecksOriginBeforePermissions(t *testing.T) {
	// A foreign-origin mutation must not disclose the caller's missing permission.
	who := access.Caller{Roles: access.Everywhere(access.RoleViewer), Proof: access.BySession, Origin: "https://elsewhere.example"}
	err := guard(t).Check(who, access.DefinitionsDraftsPublish)
	if !errors.Is(err, access.ErrForeignOrigin) {
		t.Fatalf("foreign session without permission: got %v, want ErrForeignOrigin", err)
	}
	var refusal *access.Refusal
	if errors.As(err, &refusal) {
		t.Fatalf("origin rejection discloses missing permission %s", refusal.Want)
	}
}

func TestGuard_UnknownPermissionIsConfigurationError(t *testing.T) {
	// An unknown permission indicates faulty route wiring, not a grant the
	// caller could obtain.
	err := guard(t).Check(access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.ByServiceToken}, access.Permission("runs.raed"))
	if err == nil {
		t.Fatal("unknown permission accepted")
	}
	var refusal *access.Refusal
	if errors.As(err, &refusal) {
		t.Fatalf("unknown permission returned Refusal %v, want configuration error", refusal)
	}
	if !strings.Contains(err.Error(), "runs.raed") {
		t.Fatalf("error %q omits the unknown permission", err)
	}
}

func TestGuard_RejectsEmptyOrigin(t *testing.T) {
	// Report invalid configuration before it rejects every session mutation.
	if _, err := access.NewGuard(""); err == nil {
		t.Fatal("NewGuard accepted an empty origin")
	}
}

func TestGuard_RejectsZeroValue(t *testing.T) {
	// Two empty origins must not authorize a session when NewGuard was bypassed.
	var uninitialized access.Guard
	who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.BySession}
	err := uninitialized.Check(who, access.DefinitionsDraftsPublish)
	if err == nil {
		t.Fatal("zero-value Guard accepted a session mutation")
	}
	var refusal *access.Refusal
	if errors.As(err, &refusal) {
		t.Fatalf("zero-value Guard returned Refusal %v, want configuration error", refusal)
	}
	if err := uninitialized.Check(access.Caller{Roles: access.Everywhere(access.RoleViewer), Proof: access.ByServiceToken}, access.RunsList); err == nil {
		t.Fatal("zero-value Guard accepted a service-token read")
	}
}

func TestGuard_RejectsUnknownProof(t *testing.T) {
	// Unknown methods, including the zero value, must not bypass the origin check.
	for _, wrong := range []access.Proof{"", "session ", "SESSION", "bearer"} {
		for _, from := range []string{served, "https://elsewhere.example", ""} {
			who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: wrong, Origin: from}
			if err := guard(t).Check(who, access.RunsCreate); err == nil {
				t.Errorf("unknown proof %q accepted from origin %q", wrong, from)
			}
		}
	}
	// Supported methods confirm that rejection above concerns proof, not roles.
	for _, right := range []access.Proof{access.ByServiceToken, access.BySession} {
		who := access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: right, Origin: served}
		if err := guard(t).Check(who, access.RunsCreate); err != nil {
			t.Errorf("supported proof %q denied for same-origin operator: %v", right, err)
		}
	}
}

func TestCeiling_RejectsPrivilegeEscalation(t *testing.T) {
	// Authors must not grant a permission they could then use to elevate themselves.
	err := access.CheckCeiling(access.Caller{Roles: access.Everywhere(access.RoleUser)}, []access.Permission{access.RunsGet, access.ProjectStandby}, access.Condition{})
	var refusal *access.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("user granting %s: got %v, want Refusal", access.ProjectStandby, err)
	}
	if refusal.Want != access.ProjectStandby {
		t.Fatalf("first missing permission = %s, want %s", refusal.Want, access.ProjectStandby)
	}
}

func TestCeiling_AcceptsExistingPermissions(t *testing.T) {
	// Granting any subset of the author's permissions is allowed.
	if err := access.CheckCeiling(access.Caller{Roles: access.Everywhere(access.RoleUser)}, access.RoleUser.Permissions(), access.Condition{}); err != nil {
		t.Fatalf("user granting own permissions: %v", err)
	}
	if err := access.CheckCeiling(access.Caller{Roles: access.Everywhere(access.RoleOperator)}, access.Permissions(), access.Condition{}); err != nil {
		t.Fatalf("operator granting all permissions: %v", err)
	}
	if err := access.CheckCeiling(access.Caller{Roles: access.Everywhere(access.RoleViewer)}, nil, access.Condition{}); err != nil {
		t.Fatalf("viewer granting no permissions: %v", err)
	}
}

func TestCeiling_RejectsAuthorWithoutRoles(t *testing.T) {
	// An author with no roles has no permissions to grant.
	if err := access.CheckCeiling(access.Caller{}, []access.Permission{access.RunsList}, access.Condition{}); err == nil {
		t.Fatal("author without roles granted a permission")
	}
}

func TestCeiling_RejectsUnknownPermission(t *testing.T) {
	// Reject invalid grants when authored rather than when a route needs them.
	if err := access.CheckCeiling(access.Caller{Roles: access.Everywhere(access.RoleOperator)}, []access.Permission{"runs.raed"}, access.Condition{}); err == nil {
		t.Fatal("operator granted an unknown permission")
	}
}

func TestCeiling_UsesResolvedGrantsWhenPresent(t *testing.T) {
	// Custom roles are only known through their resolved permissions.
	approver := access.Assignment{Role: "release-approver"}
	author := access.Caller{Roles: []access.Assignment{approver}, Grants: []access.Grant{{Assignment: approver, Permissions: []access.Permission{access.RunsPause}}}}
	if err := access.CheckCeiling(author, []access.Permission{access.RunsPause}, access.Condition{}); err != nil {
		t.Fatalf("author granting a permission from its resolved custom role: %v", err)
	}
	if err := access.CheckCeiling(author, []access.Permission{access.ProjectStandby}, access.Condition{}); err == nil {
		t.Fatal("author granted a permission absent from its resolved grants")
	}
}
