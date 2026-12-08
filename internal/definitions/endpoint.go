package definitions

import "errors"

// HookEndpoint is a persisted declaration. Revision changes on every update.
type HookEndpoint struct {
	ID         string              `json:"id"`
	Revision   int64               `json:"revision"`
	Definition EndpointDeclaration `json:"definition"`
}

var ErrNoHookEndpoint = errors.New("hook endpoint not found")

// HookEndpointQuery pages definitions by insertion order.
type HookEndpointQuery struct {
	Limit  int
	Cursor string
}

type HookEndpointPage struct {
	Items []HookEndpoint
	Next  string
}
