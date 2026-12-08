package access

import (
	"errors"
	"time"
)

var (
	ErrNoVariable      = errors.New("variable not found")
	ErrInvalidVariable = errors.New("invalid variable")
	ErrVariableInUse   = errors.New("variable is referenced by a definition or an active run")
	// ErrVariableNameTaken refuses a project variable named like a variable of
	// the published definitions.
	ErrVariableNameTaken = errors.New("the published definitions declare a variable with this name")
)

// VariableMetadata includes a bounded preview for collection views.
type VariableMetadata struct {
	Preview   string    `json:"preview"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Variable carries the stored value. Variables hold configuration rather than
// credentials: readers see the value, and runtime output is not masked for it.
type Variable struct {
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}
