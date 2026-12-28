package access

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Errors returned by custom role management. Callers translate them into API
// responses the same way as the other access errors.
var (
	ErrNoRole      = errors.New("role does not exist")
	ErrBuiltinRole = errors.New("builtin roles cannot be created, replaced or deleted")
	ErrRoleInUse   = errors.New("role is still referenced by an identity or IAM binding")
	ErrInvalidRole = errors.New("invalid role")
)

// RoleDescriptor describes one role, builtin or custom, for GET /roles and
// GET /roles/{name}.
type RoleDescriptor struct {
	Name        string       `json:"name"`
	Builtin     bool         `json:"builtin"`
	Permissions []Permission `json:"permissions"`
}

// PermissionDescriptor describes one catalog entry for GET /permissions.
type PermissionDescriptor struct {
	Name        Permission       `json:"name"`
	Resource    string           `json:"resource"`
	Verb        string           `json:"verb"`
	Description string           `json:"description"`
	Conditions  []ConditionField `json:"conditions" doc:"What a role assignment can limit the permission to. An assignment limited to anything else does not grant it."`
}

// CustomRole defines permissions resolved from storage on each request.
type CustomRole struct {
	Name        string       `json:"name"`
	Permissions []Permission `json:"permissions"`
	Created     time.Time    `json:"created"`
	Updated     time.Time    `json:"updated"`
}

// CheckRoleName rejects empty, oversized, control-character or builtin names.
// Builtin collisions are checked here so every caller (store, API) applies
// the same rule instead of re-deriving the builtin name list.
func CheckRoleName(name string) error {
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return fmt.Errorf("%w: name must be a single path segment", ErrInvalidRole)
	}
	if strings.TrimSpace(name) != name || name == "" || len(name) > 100 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("%w: name must contain 1 to 100 UTF-8 bytes without control characters or surrounding whitespace", ErrInvalidRole)
	}
	if Role(name).Valid() {
		return fmt.Errorf("%w: %q is a builtin role name", ErrBuiltinRole, name)
	}
	return nil
}
