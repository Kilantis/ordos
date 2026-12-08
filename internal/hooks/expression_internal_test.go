package hooks

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func compileTestTrigger(t *testing.T, when, identifier string) trigger {
	t.Helper()
	compiled := trigger{Trigger: Trigger{When: when, Identifier: identifier}}
	var err error
	if when != "" {
		if compiled.when, err = compileExpression(when, reflect.Bool); err != nil {
			t.Fatalf("compile When %q: %v", when, err)
		}
	}
	if identifier != "" {
		if compiled.identifier, err = compileExpression(identifier, reflect.String); err != nil {
			t.Fatalf("compile Identifier %q: %v", identifier, err)
		}
	}
	return compiled
}

func pushEnvironment() environment {
	return environment{
		Body:    map[string]any{"event": "push", "ref": "refs/heads/main", "commits": []any{map[string]any{"id": "9f3"}}},
		Headers: map[string]string{"x-gitlab-event": "Push Hook"},
		Path:    "/api/v1/hooks/gitlab",
	}
}

func TestMatchesTrigger_MissingOperands(t *testing.T) {
	// Missing operands propagate through calls, operators, and nested access.
	env := pushEnvironment()
	env.Body = map[string]any{"event": "push"}
	for _, when := range []string{
		`len(body.commits) > 0`,
		`body.ref.startsWith("refs/heads/")`,
		`body.ref startsWith "refs/heads/"`,
		`upper(body.ref) == "REFS/HEADS/MAIN"`,
		`!body.draft`,
		`body.total > 2`,
		`body.total + 1 > 2`,
		`body.draft ? true : false`,
		`body.object.attributes.action == "open"`,
	} {
		matched, err := matchesTrigger(compileTestTrigger(t, when, ""), env)
		if err != nil || matched {
			t.Errorf("%s: matched = %v, error = %v; want false, nil", when, matched, err)
		}
	}
}

func TestMatchesTrigger_NilAwareOperators(t *testing.T) {
	// Nil-aware operators must keep their fallback and comparison behavior.
	env := pushEnvironment()
	env.Body = map[string]any{}
	for _, when := range []string{
		`body.event == "push" or headers["x-gitlab-event"] == "Push Hook"`,
		`body.action not in ["closed"]`,
		`(body.event ?? "push") == "push"`,
		`body.event != "close"`,
	} {
		matched, err := matchesTrigger(compileTestTrigger(t, when, ""), env)
		if err != nil || !matched {
			t.Errorf("%s: matched = %v, error = %v; want true, nil", when, matched, err)
		}
	}
}

func TestMatchesTrigger_WrongResultType(t *testing.T) {
	// A type mismatch must report our field error, not a library conversion error.
	matched, err := matchesTrigger(compileTestTrigger(t, `body.event`, ""), pushEnvironment())
	if matched {
		t.Error("matched = true, want false")
	}
	var fault Fault
	if !errors.As(err, &fault) {
		t.Fatalf("error = %v, want Fault", err)
	}
	if fault.Field != "when" || !strings.Contains(fault.Error(), "want an expression returning true or false, got text") {
		t.Errorf("fault = %q, want when field and result type", fault.Error())
	}
}

func TestEvaluateIdentifier_MissingValue(t *testing.T) {
	// Missing fields must not become identifiers such as issue/nil.
	for _, expression := range []string{
		`"issue/" + string(body.number)`,
		`"issue/" + body.number`,
		`body.number`,
	} {
		identifier, err := evaluateIdentifier(compileTestTrigger(t, "", expression), pushEnvironment())
		if identifier != "" {
			t.Errorf("%s: identifier = %q, want empty", expression, identifier)
		}
		var fault Fault
		if !errors.As(err, &fault) || fault.Field != "identifier" {
			t.Errorf("%s: error = %v, want identifier fault", expression, err)
		}
		if strings.Contains(fault.Error(), "nil") {
			t.Errorf("%s: fault = %q, want a plain-language description", expression, fault.Error())
		}
	}
}

func TestEvaluateIdentifier_PresentValues(t *testing.T) {
	// Guards must preserve evaluation when values exist.
	for _, tt := range []struct {
		expression string
		want       string
	}{
		{`"issue/" + body.ref`, "issue/refs/heads/main"},
		{`"issue/" + string(len(body.commits))`, "issue/1"},
		{`upper(body.event) + "/1"`, "PUSH/1"},
		{`body.commits[0].id`, "9f3"},
		{`body.number ?? "issue/none"`, "issue/none"},
	} {
		got, err := evaluateIdentifier(compileTestTrigger(t, "", tt.expression), pushEnvironment())
		if err != nil || got != tt.want {
			t.Errorf("%s: got %q, error %v; want %q", tt.expression, got, err, tt.want)
		}
	}
}
