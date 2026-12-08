package access_test

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func claims(t *testing.T, body string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	var out map[string]any
	if err := decoder.Decode(&out); err != nil {
		t.Fatalf("claims: %v", err)
	}
	return out
}

func TestRenderTemplate(t *testing.T) {
	set := claims(t, `{"sub":"repo:org/name:ref:refs/heads/main","repository":"org/name","ref":"refs/heads/main",
		"actor":{"login":"alice"},"groups":["core","release"],"run":42,"admin":true}`)
	cases := []struct {
		name     string
		template string
		want     string
	}{
		{"one claim", "{{sub}}", "repo:org/name:ref:refs/heads/main"},
		{"two claims and a separator", "{{repository}}:{{ref}}", "org/name:refs/heads/main"},
		{"literal text around claims", "gh_{{repository}}/{{ref}}", "gh_org/name/refs/heads/main"},
		{"nested field", "{{actor/login}}", "alice"},
		{"array element", "{{groups/0}}", "core"},
		{"number kept exact", "{{run}}", "42"},
		{"boolean", "{{admin}}", "true"},
	}
	for _, c := range cases {
		if err := access.CheckTemplate("attribute target", c.template); err != nil {
			t.Errorf("%s: CheckTemplate(%q): %v", c.name, c.template, err)
			continue
		}
		got, err := access.RenderTemplate("attribute target", c.template, set)
		if err != nil {
			t.Errorf("%s: RenderTemplate(%q): %v", c.name, c.template, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: RenderTemplate(%q) = %q, want %q", c.name, c.template, got, c.want)
		}
	}
}

func TestRenderTemplate_RefusesAnUnresolvedClaim(t *testing.T) {
	set := claims(t, `{"sub":"someone","groups":["core"],"actor":{"login":"alice"},"empty":""}`)
	for _, template := range []string{"{{missing}}", "{{actor/name}}", "{{groups}}", "{{groups/3}}", "{{empty}}", "{{sub}}-{{missing}}"} {
		if _, err := access.RenderTemplate("subject", template, set); err == nil {
			t.Errorf("RenderTemplate(%q) resolved, want a refusal", template)
		}
	}
}

// Two different claim sets can render the same value when an operator
// concatenates claims ambiguously; the separator is theirs to choose.
func TestRenderTemplate_ConcatenationIsTheOperatorsFormat(t *testing.T) {
	ambiguous, err := access.RenderTemplate("attribute target", "{{a}}{{b}}", claims(t, `{"a":"x","b":"yz"}`))
	if err != nil {
		t.Fatalf("RenderTemplate: %v", err)
	}
	other, err := access.RenderTemplate("attribute target", "{{a}}{{b}}", claims(t, `{"a":"xy","b":"z"}`))
	if err != nil {
		t.Fatalf("RenderTemplate: %v", err)
	}
	if ambiguous != other {
		t.Fatalf("expected the documented collision, got %q and %q", ambiguous, other)
	}
}

func TestResolveAttributes_FailsTheWholeTokenOnOneMissingClaim(t *testing.T) {
	set := claims(t, `{"sub":"someone","repository":"org/name"}`)
	attributes := []access.Attribute{{Name: "target", Value: "{{repository}}"}, {Name: "env", Value: "{{environment}}"}}
	if _, err := access.ResolveAttributes(attributes, set); err == nil {
		t.Fatal("ResolveAttributes succeeded with a missing claim")
	}
	resolved, err := access.ResolveAttributes(attributes[:1], set)
	if err != nil || resolved["target"] != "org/name" {
		t.Fatalf("ResolveAttributes = %v, %v", resolved, err)
	}
}
