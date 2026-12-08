// Package corpus provides shared scopes, limits, validation and indexing for
// knowledge and memories. Each resource defines its own records, store and service.
package corpus

import (
	"errors"
	"slices"
)

type ScopeKind string

const (
	ProjectScope ScopeKind = "project"
	ElementScope ScopeKind = "element"
	RunScope     ScopeKind = "run"
	// WorkflowScope belongs to one workflow, across its runs and versions.
	WorkflowScope ScopeKind = "workflow"
)

type Scope struct {
	Kind ScopeKind `json:"kind" enum:"project,element,run,workflow"`
	Type string    `json:"type,omitempty"`
	ID   string    `json:"id,omitempty"`
}

type State string

const (
	Active   State = "active"
	Excluded State = "excluded"
	Deleted  State = "deleted"
)

type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

var (
	ErrInvalid   = errors.New("invalid request")
	ErrNotFound  = errors.New("not found")
	ErrExists    = errors.New("identity already reserved")
	ErrConflict  = errors.New("revision conflict")
	ErrDeleted   = errors.New("entry is deleted")
	ErrForbidden = errors.New("access denied")
	// ErrIndexUnavailable reports that the embedding index cannot answer now.
	ErrIndexUnavailable = errors.New("index unavailable")
)

// ValidationError identifies an invalid field without retaining its submitted value.
type ValidationError struct {
	Field   string
	Problem string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Problem }
func (e *ValidationError) Unwrap() error { return ErrInvalid }

// Selector is resolved by the caller's authorization layer. Keys narrows one
// exact scope; nil allows all keys, an empty non-nil slice allows none.
type Selector struct {
	// AllScopes is reserved for operator queries. Job grants always use exact scopes.
	AllScopes bool
	Scope     Scope
	Keys      []string
}

type Filter []Selector

// Allows reports whether the filter covers one scope/key address.
func (f Filter) Allows(scope Scope, key string) bool {
	for _, s := range f {
		if (s.AllScopes || s.Scope == scope) && (s.Keys == nil || slices.Contains(s.Keys, key)) {
			return true
		}
	}
	return false
}
