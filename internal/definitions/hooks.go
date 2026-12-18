package definitions

import "code.kilantis.com/ordos/internal/hooks"

// EntriesSource is the source of triggers on element entries.
const EntriesSource = "entries"

// ScheduleSource is the source of triggers on recurring times.
const ScheduleSource = "schedule"

// EndpointDeclaration describes a trigger definition: a webhook endpoint
// before its secret is resolved, or an internal source.
type EndpointDeclaration struct {
	// Name is an optional display name; the definition ID stays the
	// reference. Omitting it when empty keeps the stored form of definitions
	// declared without one.
	Name string `json:"name,omitempty" maxLength:"100" doc:"Display name shown instead of the ID: at most 100 characters, without control characters or leading or trailing spaces. Omit for none."`
	// Internal sources leave Path and Proof empty.
	Source string           `json:"source,omitempty" enum:"entries,schedule" doc:"entries for triggers on element entries, or schedule for recurring times. Omission declares a webhook endpoint."`
	Path   string           `json:"path" doc:"Webhook: the endpoint path under /api/v1/hooks/; empty for internal sources."`
	Proof  ProofDeclaration `json:"proof"`
	// Triggers are named conditions, keyed by the name a workflow's
	// trigger subscription references.
	Triggers map[string]hooks.Trigger `json:"triggers"`
}

// ProofDeclaration refers to a configured secret by name, never by value.
type ProofDeclaration struct {
	Type      hooks.ProofType `json:"type"`
	Roles     []string        `json:"roles,omitempty" doc:"Allowed IAM roles for identity authentication; at least one is required."`
	Header    string          `json:"header,omitempty"`
	SecretRef string          `json:"secret,omitempty" doc:"Configured secret name, never its value."`
	Prefix    string          `json:"prefix,omitempty"`
}
