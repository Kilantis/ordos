package access_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestCondition_Covers(t *testing.T) {
	for _, test := range []struct {
		name             string
		condition, reach access.Condition
		want             bool
	}{
		{"no limit covers everything", access.Condition{}, access.Condition{}, true},
		{"a key under the prefix", access.Condition{Prefix: "docs/"}, access.Condition{Prefix: "docs/billing"}, true},
		{"the prefix itself", access.Condition{Prefix: "docs/"}, access.Condition{Prefix: "docs/"}, true},
		{"a key next to the prefix", access.Condition{Prefix: "docs/"}, access.Condition{Prefix: "docs-old/billing"}, false},
		{"a list wider than the prefix", access.Condition{Prefix: "docs/"}, access.Condition{Prefix: "doc"}, false},
		{"a list of everything", access.Condition{Prefix: "docs/"}, access.Condition{}, false},
		{"the element type", access.Condition{ElementType: "intent"}, access.Condition{Prefix: "docs/", ElementType: "intent"}, true},
		{"another element type", access.Condition{ElementType: "intent"}, access.Condition{ElementType: "issue"}, false},
		{"every element type", access.Condition{ElementType: "intent"}, access.Condition{}, false},
		{"both fields", access.Condition{Prefix: "docs/", ElementType: "intent"}, access.Condition{Prefix: "docs/a", ElementType: "intent"}, true},
		{"one field of two", access.Condition{Prefix: "docs/", ElementType: "intent"}, access.Condition{Prefix: "docs/a", ElementType: "issue"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.condition.Covers(test.reach); got != test.want {
				t.Errorf("%+v covers %+v = %t, want %t", test.condition, test.reach, got, test.want)
			}
		})
	}
}

func TestCondition_CheckRefusesValuesNoResourceHas(t *testing.T) {
	for _, condition := range []access.Condition{
		{Prefix: "docs/\n"}, {Prefix: "docs/\xff"}, {Prefix: strings.Repeat("a", 1025)}, {ElementType: strings.Repeat("a", 21)}, {ElementType: "Intent"}, {ElementType: "intent/"},
	} {
		if err := condition.Check(); !errors.Is(err, access.ErrInvalidCondition) {
			t.Errorf("check %+v = %v, want ErrInvalidCondition", condition, err)
		}
	}
	if err := (access.Condition{Prefix: "Reports/2026 Q4/", ElementType: "intent"}).Check(); err != nil {
		t.Errorf("valid condition: %v", err)
	}
}

func TestCaller_AllowRequiresOneRoleCoveringTheRequest(t *testing.T) {
	docs, billing := access.Condition{Prefix: "docs/"}, access.Condition{Prefix: "billing/"}
	caller := access.Caller{Roles: []access.Assignment{
		{Role: access.RoleViewer, Condition: docs},
		{Role: access.RoleUser, Condition: billing},
	}}
	if err := caller.Allow(access.KnowledgeGet, access.Condition{Prefix: "docs/rates"}); err != nil {
		t.Errorf("read under a granted prefix: %v", err)
	}
	if err := caller.Allow(access.KnowledgeUpdate, access.Condition{Prefix: "billing/rates"}); err != nil {
		t.Errorf("write under a granted prefix: %v", err)
	}
	var refusal *access.Refusal
	if err := caller.Allow(access.KnowledgeUpdate, access.Condition{Prefix: "docs/rates"}); !errors.As(err, &refusal) || !slices.Equal(refusal.Limits, []access.Condition{billing}) {
		t.Errorf("write under a prefix granted for reading = %v, want a refusal naming billing/", err)
	}
	if err := caller.Allow(access.KnowledgeList, access.Condition{}); !errors.As(err, &refusal) || !slices.Equal(refusal.Limits, []access.Condition{docs, billing}) {
		t.Errorf("list of everything = %v, want a refusal naming both prefixes", err)
	} else if want := "permission knowledge.list is limited to prefix docs/; or to prefix billing/"; err.Error() != want {
		t.Errorf("refusal = %q, want %q", err, want)
	}
}

func TestCaller_ConditionWithholdsPermissionsItCannotLimit(t *testing.T) {
	caller := access.Caller{Roles: []access.Assignment{{Role: access.RoleOperator, Condition: access.Condition{ElementType: "intent"}}}}
	want := []access.Permission{access.ContextsList, access.ContextsGet, access.ContextsUpdate, access.ContextsDelete,
		access.ConversationsList, access.ConversationsGet, access.ConversationsCreate}
	if held := caller.Permissions(); !slices.Equal(held, want) {
		t.Errorf("operator limited to an element type holds %v, want %v", held, want)
	}
	var refusal *access.Refusal
	if err := caller.Allow(access.RunsStop, access.Condition{}); !errors.As(err, &refusal) || len(refusal.Limits) != 0 {
		t.Errorf("runs.stop = %v, want a refusal without limits", err)
	}
}

func TestCeiling_ComparesConditions(t *testing.T) {
	author := access.Caller{Roles: []access.Assignment{{Role: access.RoleUser, Condition: access.Condition{Prefix: "docs/"}}}}
	granted := access.RoleViewer.Permissions()
	if err := access.CheckCeiling(author, granted, access.Condition{Prefix: "docs/billing/"}); err != nil {
		t.Errorf("a narrower prefix: %v", err)
	}
	for _, under := range []access.Condition{{}, {Prefix: "doc"}, {ElementType: "intent"}} {
		var refusal *access.Refusal
		if err := access.CheckCeiling(author, granted, under); !errors.As(err, &refusal) {
			t.Errorf("granting under %+v = %v, want a refusal", under, err)
		}
	}
}

func TestPrefixMustFitTheResource(t *testing.T) {
	grant := access.Grant{Assignment: access.Assignment{Role: "reader", Condition: access.Condition{Prefix: "Reports 2026/"}}, Permissions: []access.Permission{access.KnowledgeGet}}
	if !errors.Is(grant.Check(), access.ErrInvalidCondition) {
		t.Fatal("unreachable knowledge prefix accepted")
	}
	grant.Permissions = append(grant.Permissions, access.FilesGet)
	if err := grant.Check(); err != nil {
		t.Fatal(err)
	}
	caller := access.Caller{Grants: []access.Grant{grant}}
	if !caller.Holds(access.FilesGet) || caller.Holds(access.KnowledgeGet) {
		t.Fatalf("granted %v", caller.Permissions())
	}
}

func TestPrefix_FitsPathsOfDefinitions(t *testing.T) {
	for prefix, fits := range map[string]bool{
		"workflows/":               true,
		"workflows/team/":          true,
		"work":                     true,
		"context":                  true,
		"elements/intent":          true,
		"experiments/review-depth": true,
		"docs/":                    false,
		"contextual/":              false,
		"workflow-definitions/one": false,
	} {
		grant := access.Grant{
			Assignment:  access.Assignment{Role: "editor", Condition: access.Condition{Prefix: prefix}},
			Permissions: []access.Permission{access.DefinitionsDraftsUpdate},
		}
		if err := grant.Check(); (err == nil) != fits {
			t.Errorf("prefix %q = %v, want accepted %t", prefix, err, fits)
		}
	}
}

func TestPrefix_OfTrialsNamesWorkflows(t *testing.T) {
	for prefix, fits := range map[string]bool{"workflows/": true, "workflows/team/": true, "variables/": false, "resources/skills/": false} {
		grant := access.Grant{
			Assignment:  access.Assignment{Role: "tester", Condition: access.Condition{Prefix: prefix}},
			Permissions: []access.Permission{access.TrialsCreate},
		}
		if err := grant.Check(); (err == nil) != fits {
			t.Errorf("prefix %q = %v, want accepted %t", prefix, err, fits)
		}
	}
}
