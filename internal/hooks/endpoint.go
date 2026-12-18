package hooks

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/expr-lang/expr/vm"
)

// Endpoint defines a webhook path, request authentication, and named triggers.
type Endpoint struct {
	// ID identifies this endpoint independently of its path, for resolving
	// which workflows subscribe to one of its triggers.
	ID    string
	Path  string
	Proof Proof
	// Triggers are named conditions, keyed by a stable name a workflow's
	// subscription references. At least one trigger is required for an
	// endpoint to do useful work. Evaluated in sorted-name order.
	Triggers map[string]Trigger
}

// Subscription identifies a workflow and its optional starting step.
type Subscription struct {
	Workflow string
	Step     string
}

// Proof configures request authentication. Verification uses the original body
// bytes and runs before the request is recorded or evaluated.
type Proof struct {
	Type  ProofType
	Roles []string
	// Header contains the token or signature. It is removed before recording
	// the request or exposing headers to trigger expressions.
	Header string
	// Secret is the token or HMAC key, already resolved by the caller.
	// This package does not load named secrets.
	Secret string
	// Prefix is a required signature prefix, such as "sha256=". It applies
	// only to HMAC; signatures missing a configured prefix are rejected.
	Prefix string
}

// ProofType selects the request authentication method.
type ProofType string

const (
	// ProofToken authenticates with a shared token in a header.
	ProofToken ProofType = "token"
	// ProofIdentity requires a verified machine identity with an allowed role.
	ProofIdentity ProofType = "identity"
	// ProofHMAC authenticates the body with a shared-key signature in a header.
	ProofHMAC ProofType = "hmac"
	// ProofNone disables authentication for local development. Anyone who can
	// reach the endpoint can trigger its workflows.
	ProofNone ProofType = "none"
)

// Trigger declares when to start its subscribing workflows.
type Trigger struct {
	// Description is optional text for people; requests never read it.
	Description string `json:"description,omitempty" maxLength:"200" doc:"Short text saying what the trigger reacts to: at most 200 characters of UTF-8 without NUL. Omit for none."`
	// When is a boolean expression. Missing body fields evaluate to nil;
	// a nil result does not match the request. An entries trigger may omit
	// it.
	When string `json:"when" doc:"Boolean expression selecting requests. For the entries source, optional: it reads the entry change as body and filters the changes the trigger's condition selects."`
	// Identifier is an expression returning the work as <type>/<id>.
	Identifier string `json:"identifier" doc:"Webhook: expression returning the element as type/id; empty for internal sources."`
	// Event names the event to submit for workflow aggregation.
	Event string `json:"event,omitempty"`
	// Body optionally selects the JSON value sent to the run. Authentication
	// and hook history always use the original request body.
	Body string `json:"body,omitempty" doc:"Optional expression selecting the event body; omission forwards the original body."`
	// DedupKey selects the sender's delivery identity independently of Body.
	DedupKey string `json:"dedupKey,omitempty" doc:"Optional expression returning a nonempty delivery key string. Scoped to the endpoint path, trigger name and subscribing workflow. Renaming a trigger changes this identity; reordering does not. Omission deduplicates identical requests."`
	// ElementType, Section, Entry and On select the entries a trigger of the
	// entries source watches. Webhook triggers leave them empty.
	ElementType string `json:"elementType,omitempty" doc:"Entries source: the element type whose entries the trigger watches."`
	Section     string `json:"section,omitempty" doc:"Entries source: the section whose entries the trigger watches; exclusive of entry."`
	Entry       string `json:"entry,omitempty" doc:"Entries source: the key of the one entry the trigger watches; exclusive of section."`
	On          string `json:"on,omitempty" doc:"Entries source: all-done, when every selected entry with a state is done, failed or cancelled; any-failed, when one becomes failed; changed, at each creation, change, deletion, approval or refusal of a selected entry."`
	Cron        string `json:"cron,omitempty" doc:"Schedule source: five-field crontab expression."`
	Timezone    string `json:"timezone,omitempty" doc:"Schedule source: explicit IANA time zone, such as Europe/Paris or UTC."`
	Element     string `json:"element,omitempty" doc:"Schedule source: fixed element as type/id."`
}

// Endpoints contains validated endpoints and compiled trigger expressions.
// Each request uses one published snapshot throughout processing.
type Endpoints struct {
	endpoints []endpoint
}

// endpoint is one declared endpoint with its triggers compiled.
type endpoint struct {
	Endpoint
	triggers []trigger
}

// trigger is one named, declared trigger with its expressions compiled and
// its subscribers resolved.
type trigger struct {
	Name string
	// endpoint is the ID of the declaring endpoint.
	endpoint string
	Trigger
	// subscribers are the workflows that start when this trigger matches,
	// resolved once at compile time from the current definitions snapshot.
	subscribers []Subscription
	when        *vm.Program
	identifier  *vm.Program
	body        *vm.Program
	dedupKey    *vm.Program
}

// Compile validates endpoint definitions and compiles their expressions,
// returning all configuration errors together.
//
// subscribers resolves the workflows subscribing to one endpoint's named
// trigger; a nil callback leaves every trigger without subscribers.
func Compile(declared []Endpoint, subscribers func(endpointID, trigger string) []Subscription) (*Endpoints, error) {
	var refusal Refusal
	compiled := make([]endpoint, 0, len(declared))
	for i, definition := range declared {
		field := fmt.Sprintf("endpoints[%d]", i)
		if definition.Path != "" {
			field = "endpoints." + definition.Path
		}
		checkPath(&refusal, field, definition.Path, declared[:i])
		checkProof(&refusal, field+".proof", definition.Proof)
		compiled = append(compiled, endpoint{Endpoint: definition, triggers: compileTriggers(&refusal, field, definition.ID, definition.Triggers, subscribers)})
	}
	if err := refusal.err(); err != nil {
		return nil, err
	}
	return &Endpoints{endpoints: compiled}, nil
}

// Covers reports whether a configured endpoint matches path. It allows callers
// to reject unknown paths before reading a body, without exposing endpoint secrets.
// Compile rejects overlapping endpoints, so at most one can match.
func (e *Endpoints) Covers(path string) bool {
	_, ok := e.findEndpoint(path)
	return ok
}

// covers matches path segments: /api/v1/hooks/gitlab covers
// /api/v1/hooks/gitlab/merges, but not /api/v1/hooks/gitlabber.
func covers(prefix, path string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// hookPrefix restricts endpoints to routes protected by webhook authentication.
const hookPrefix = "/api/v1/hooks/"

// checkPath rejects invalid and overlapping paths so routing cannot depend on
// declaration order. previous contains the endpoints already validated.
func checkPath(refusal *Refusal, field, path string, previous []Endpoint) {
	switch {
	case !strings.HasPrefix(path, hookPrefix):
		refusal.refuse(field+".path", "a path under "+hookPrefix, quote(path))
		return
	case strings.HasSuffix(path, "/"):
		refusal.refuse(field+".path", "a path without a trailing slash", quote(path))
		return
	case strings.Contains(path, "//"), strings.Contains(path, "?"), strings.Contains(path, "#"):
		refusal.refuse(field+".path", "a path without empty segments, query or fragment", quote(path))
		return
	}
	for _, endpoint := range previous {
		if covers(endpoint.Path, path) || covers(path, endpoint.Path) {
			refusal.refuse(field+".path", "a nonoverlapping endpoint path", quote(path)+", overlapping "+quote(endpoint.Path))
			return
		}
	}
}

// checkProof rejects incomplete authentication settings. In particular, an empty
// token could match a missing header. Credentials combined with ProofNone are
// rejected to catch accidentally disabled authentication.
func checkProof(refusal *Refusal, where string, proof Proof) {
	if proof.Type != ProofIdentity && len(proof.Roles) != 0 {
		refusal.refuse(where+".roles", "roles only for identity authentication", "configured roles")
	}
	switch proof.Type {
	case ProofIdentity:
		if len(proof.Roles) == 0 {
			refusal.refuse(where+".roles", "at least one allowed role", "nothing")
		}
		for _, role := range proof.Roles {
			if role == "" || strings.ContainsFunc(role, unicode.IsSpace) {
				refusal.refuse(where+".roles", "nonempty role names", "empty role")
			}
		}
		if proof.Header != "" || proof.Secret != "" || proof.Prefix != "" {
			refusal.refuse(where+".type", "no shared-secret fields for identity authentication", "configured fields")
		}
	case ProofToken, ProofHMAC:
		if proof.Header == "" {
			refusal.refuse(where+".header", "an authentication header name", "nothing")
		} else if !validHeaderName(proof.Header) {
			refusal.refuse(where+".header", "a valid HTTP header name", quote(proof.Header))
		}
		if proof.Secret == "" {
			refusal.refuse(where+".secret", "a nonempty secret for "+string(proof.Type)+" authentication", "nothing")
		}
		if proof.Type == ProofToken && proof.Prefix != "" {
			refusal.refuse(where+".prefix", "no prefix for token authentication", quote(proof.Prefix))
		}
	case ProofNone:
		if proof.Header != "" || proof.Secret != "" || proof.Prefix != "" {
			refusal.refuse(where+".type", "token or hmac when authentication fields are configured", quote(string(proof.Type)))
		}
	default:
		refusal.refuse(where+".type", "identity, token, hmac or none", quote(string(proof.Type)))
	}
}

func validHeaderName(name string) bool {
	for _, char := range name {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", char) {
			continue
		}
		return false
	}
	return name != ""
}

func compileTriggers(refusal *Refusal, field, endpointID string, declared map[string]Trigger, subscribers func(endpointID, trigger string) []Subscription) []trigger {
	if len(declared) == 0 {
		refusal.refuse(field+".triggers", "at least one trigger", "nothing")
	}
	names := slices.Sorted(maps.Keys(declared))
	triggers := make([]trigger, 0, len(names))
	for _, name := range names {
		definition := declared[name]
		spot := fmt.Sprintf("%s.triggers.%s", field, name)
		if !isIdentifier(name) {
			refusal.refuse(spot, "an identifier of letters, digits and hyphens beginning with a letter", quote(name))
		}
		if definition.Event != "" && !isIdentifier(definition.Event) {
			refusal.refuse(spot+".event", "an identifier of letters, digits and hyphens beginning with a letter", quote(definition.Event))
		}
		compiled := trigger{Name: name, endpoint: endpointID, Trigger: definition}
		if subscribers != nil {
			compiled.subscribers = subscribers(endpointID, name)
		}
		compiled.when = compileField(refusal, spot+".when", definition.When, reflect.Bool)
		compiled.identifier = compileField(refusal, spot+".identifier", definition.Identifier, reflect.String)
		if definition.Body != "" {
			compiled.body = compileField(refusal, spot+".body", definition.Body, reflect.Invalid)
		}
		if definition.DedupKey != "" {
			compiled.dedupKey = compileField(refusal, spot+".dedupKey", definition.DedupKey, reflect.String)
		}
		triggers = append(triggers, compiled)
	}
	return triggers
}

// compileField adds missing or invalid expression errors to refusal.
func compileField(refusal *Refusal, field, text string, kind reflect.Kind) *vm.Program {
	if text == "" {
		refusal.refuse(field, "an expression", "nothing")
		return nil
	}
	program, err := compileExpression(text, kind)
	if err != nil {
		refusal.refuse(field, "an expression that compiles", err.Error())
		return nil
	}
	return program
}
