package access

import "errors"

var ErrBindingConflict = errors.New("IAM bindings have changed")

// BindingScope selects all assignments, one principal, or one role.
type BindingScope struct {
	Principal string
	Prefix    string
	Role      Role
}

type BindingPage struct {
	Items []Binding
	Next  string
	ETag  string
}

type BindingCondition struct {
	ETag         string
	CreateOnly   bool
	AllowMissing bool
}

// BindingEdit either replaces the selected assignments or applies additions/removals.
type BindingEdit struct {
	Replace   *[]Binding
	Add       []Binding
	Remove    []Binding
	Condition BindingCondition
}
