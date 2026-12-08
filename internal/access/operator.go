package access

import "fmt"

// Proof identifies the authentication method. Session mutations require an
// origin check because browsers attach session credentials automatically;
// CLI and service clients explicitly supply bearer tokens.
type Proof string

const (
	// ByServiceToken is a signed access token issued to a service account.
	ByServiceToken Proof = "service-token"
	ByCLIToken     Proof = "cli-token"

	// BySession is an account's session, opened through the interface the
	// project serves.
	BySession Proof = "session"

	// ByWorkloadFederation is a caller authenticated by a verified external
	// token from a configured federation. It behaves like ByCLIToken: a
	// bearer credential explicitly supplied by the client, so no CSRF or
	// origin check applies. There is no session row to revoke; access ends
	// when the matching grant, role or federation is edited or removed.
	ByWorkloadFederation Proof = "workload-federation"
)

// Valid reports whether the authentication method is supported. The zero value
// is invalid and must not bypass authorization checks.
func (p Proof) Valid() bool {
	return p == ByServiceToken || p == ByCLIToken || p == BySession || p == ByWorkloadFederation
}

// Caller contains the authenticated roles, authentication method, and request
// origin. A missing Origin does not exempt a session mutation from origin checks.
type Caller struct {
	Permissions []Permission `json:"permissions,omitempty"`
	ID          string       `json:"id,omitempty"`
	Session     string       `json:"session,omitempty"`
	Roles       []Role       `json:"roles"`
	Proof       Proof        `json:"proof"`
	Origin      string       `json:"-"`
	CSRF        string       `json:"csrf,omitempty"`
}

// Guard authorizes requests against the project's interface origin and the
// caller's roles. It is immutable after construction and safe for concurrent use.
type Guard struct {
	served string
}

// NewGuard rejects an empty interface origin. Callers supply browser Origin
// format (scheme, host, optional port); Check compares that value exactly.
func NewGuard(served string) (*Guard, error) {
	guard := &Guard{served: served}
	if err := guard.usable(); err != nil {
		return nil, err
	}
	return guard, nil
}

// usable also checks guards constructed without NewGuard. Otherwise the zero
// value would accept a session with a missing origin because both are empty.
func (g *Guard) usable() error {
	if g.served == "" {
		return fmt.Errorf("interface origin is required")
	}
	return nil
}

// CheckOrigin protects browser authentication routes as well as role mutations.
func (g *Guard) CheckOrigin(origin string) error {
	if err := g.usable(); err != nil {
		return err
	}
	if origin != g.served {
		return ErrForeignOrigin
	}
	return nil
}

// Check returns nil when the caller is authorized. Session mutations must come
// from the interface origin before roles are checked. Reads and bearer-token
// requests do not require an origin match. Unknown methods are rejected.
//
// Access requires a role granting the requested permission. Missing permissions
// return Refusal; an unknown permission is a wiring error rather than something
// an operator could grant, so it returns an ordinary error.
func (g *Guard) Check(who Caller, want Permission) error {
	if err := g.usable(); err != nil {
		return fmt.Errorf("checking permission %s: %w", cutForRefusal(string(want)), err)
	}
	if !want.Valid() {
		return fmt.Errorf("unknown permission %q", cutForRefusal(string(want)))
	}
	if !who.Proof.Valid() {
		return fmt.Errorf("unsupported authentication method %q",
			cutForRefusal(string(who.Proof)))
	}
	if who.Proof == BySession && want.Changes() && who.Origin != g.served {
		return fmt.Errorf("permission %s requires origin %s, got %q: %w",
			want, g.served, cutForRefusal(who.Origin), ErrForeignOrigin)
	}
	if !who.Holds(want) {
		return &Refusal{Want: want, Roles: who.Roles}
	}
	return nil
}

// Holds reports whether the caller's resolved permissions include want, so
// checks outside the route guard also honour custom roles.
func (c Caller) Holds(want Permission) bool {
	for _, permission := range c.effectivePermissions() {
		if permission == want {
			return true
		}
	}
	return false
}

// effectivePermissions uses resolved permissions, with builtin roles as a fallback.
func (c Caller) effectivePermissions() []Permission {
	if c.Permissions != nil {
		return c.Permissions
	}
	return Grants(c.Roles)
}

// CheckCeiling refuses permissions the caller cannot grant.
func CheckCeiling(author Caller, granted []Permission) error {
	authorPermissions := author.effectivePermissions()
	for _, want := range granted {
		if !want.Valid() {
			return fmt.Errorf("%w: unknown permission %q", ErrInvalidRole, cutForRefusal(string(want)))
		}
		found := false
		for _, permission := range authorPermissions {
			if permission == want {
				found = true
				break
			}
		}
		if !found {
			return &Refusal{Want: want, Roles: author.Roles}
		}
	}
	return nil
}
