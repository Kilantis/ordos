package access

import (
	"fmt"
	"slices"
)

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

	// ByJobToken is a running job, with the roles of its workflow and its own.
	ByJobToken Proof = "job-token"
)

// Valid reports whether the authentication method is supported. The zero value
// is invalid and must not bypass authorization checks.
func (p Proof) Valid() bool {
	return p == ByServiceToken || p == ByCLIToken || p == BySession || p == ByWorkloadFederation || p == ByJobToken
}

// Caller is an authenticated principal with its roles, how it was authenticated
// and the origin of its request. A missing Origin does not exempt a session
// mutation from origin checks.
type Caller struct {
	ID      string
	Session string
	Roles   []Assignment
	// Grants resolves Roles, custom ones included. Nil resolves the built-in
	// roles alone.
	Grants []Grant
	Proof  Proof
	Origin string
	CSRF   string
	// Job is the calling job when Proof is ByJobToken.
	Job Job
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
// Access requires a role granting the requested permission on some resource;
// Caller.Allow decides for the resource the request reaches. Missing permissions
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

// grants resolves the caller's roles.
func (c Caller) grants() []Grant {
	if c.Grants != nil {
		return c.Grants
	}
	return BuiltinGrants(c.Roles)
}

// Holds reports whether the caller has the permission on some resource.
func (c Caller) Holds(want Permission) bool {
	return slices.ContainsFunc(c.grants(), func(g Grant) bool { return g.gives(want) })
}

// Permissions lists what the caller holds on some resource, in catalog order.
func (c Caller) Permissions() []Permission {
	held := []Permission{}
	for _, permission := range permissions {
		if c.Holds(permission) {
			held = append(held, permission)
		}
	}
	return held
}

// Allow refuses a caller whose roles do not grant the permission on everything
// the request reaches. One role must cover all of it.
func (c Caller) Allow(want Permission, reach Condition) error {
	refusal := &Refusal{Want: want, Roles: c.Roles}
	for _, grant := range c.grants() {
		if !grant.gives(want) {
			continue
		}
		if grant.Condition.Covers(reach) {
			return nil
		}
		refusal.Limits = append(refusal.Limits, grant.Condition)
	}
	return refusal
}

// CheckCeiling refuses to let the author give away, under the condition, a
// permission it does not hold itself. Permissions the condition does not grant
// are left out.
func CheckCeiling(author Caller, granted []Permission, under Condition) error {
	for _, want := range granted {
		if !want.Valid() {
			return fmt.Errorf("%w: unknown permission %q", ErrInvalidRole, cutForRefusal(string(want)))
		}
		if !want.accepts(under) {
			continue
		}
		if err := author.Allow(want, under); err != nil {
			return err
		}
	}
	return nil
}
