//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestSearchAcrossScopesPagesAndBindsFilters(t *testing.T) {
	s, _ := setup(t)
	for _, ns := range []string{"project", "element/intent/one", "element/intent/two", "run/one/storage"} {
		put(t, s, ns, "notes/a", "body", objects.Condition{})
		put(t, s, ns, "other", "notes/a is only body text", objects.Condition{})
	}
	query := objects.SearchQuery{Text: "NOTES", Prefix: "notes/", Limit: 1}
	var namespaces []string
	var cursor string
	for {
		page, err := s.SearchAcrossScopes(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].ID == "" || page.Items[0].Revision != 1 {
			t.Fatalf("page: %+v", page)
		}
		namespaces = append(namespaces, page.Items[0].Namespace)
		if page.Next == "" {
			break
		}
		cursor = page.Next
		query.Cursor = cursor
	}
	if !slices.Equal(namespaces, []string{"element/intent/one", "element/intent/two", "project", "run/one/storage"}) {
		t.Fatalf("namespaces: %v", namespaces)
	}
	if _, err := s.SearchAcrossScopes(t.Context(), objects.SearchQuery{Cursor: cursor, Limit: 1}); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("foreign cursor: %v", err)
	}
	for _, q := range []objects.SearchQuery{{Scope: objects.Element, ElementType: "intent", ElementID: "one", Prefix: "notes/", Limit: 10}, {Scope: objects.Run, RunID: "one", Prefix: "notes/", Limit: 10}, {Scope: objects.Project, Prefix: "notes/", Limit: 10}} {
		page, err := s.SearchAcrossScopes(t.Context(), q)
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("filter %+v: %+v %v", q, page, err)
		}
	}
}

func TestSearchAssetsKeepsRunCopiesSeparate(t *testing.T) {
	s, _ := setup(t)
	for _, ns := range []string{"assets", "run/one/assets", "run/two/assets"} {
		put(t, s, ns, "rules.md", "body", objects.Condition{})
	}
	for _, c := range []struct {
		query     objects.SearchQuery
		namespace string
	}{
		{objects.SearchQuery{Scope: objects.Assets, Limit: 10}, "assets"},
		{objects.SearchQuery{Scope: objects.Assets, RunID: "one", Limit: 10}, "run/one/assets"},
	} {
		page, err := s.SearchAcrossScopes(t.Context(), c.query)
		if err != nil || len(page.Items) != 1 || page.Items[0].Namespace != c.namespace {
			t.Fatalf("query %+v: %+v %v", c.query, page, err)
		}
	}
}

func TestSearchUsesEscapedNamespaceIdentifiers(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "element/intent/foo%2Fbar", "notes", "text", objects.Condition{})
	put(t, s, "run/a%20b%25%2Fc/storage", "notes", "text", objects.Condition{})
	for _, q := range []objects.SearchQuery{
		{Scope: objects.Element, ElementType: "intent", ElementID: "foo/bar", Limit: 10},
		{Scope: objects.Run, RunID: "a b%/c", Limit: 10},
	} {
		page, err := s.SearchAcrossScopes(t.Context(), q)
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("escaped query %+v: %+v %v", q, page, err)
		}
	}
	if _, err := s.SearchAcrossScopes(t.Context(), objects.SearchQuery{Scope: objects.Output, RunID: "run", Limit: 10}); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("unsupported output run filter: %v", err)
	}
}

func TestSearchWorkflowFilterAndCursor(t *testing.T) {
	s, _ := setup(t)
	const selected = "workflow/a%20b%25%2Fc/storage"
	for _, namespace := range []string{selected, "workflow/other/storage", "workflow/a%20b%25%2Fc-extra/storage", "project", "run/one/storage", "version/one/assets"} {
		for _, key := range []string{"notes/a", "notes/b", "other"} {
			put(t, s, namespace, key, "body", objects.Condition{})
		}
	}
	for _, scope := range []objects.Scope{"", objects.Workflow} {
		query := objects.SearchQuery{Scope: scope, WorkflowID: "a b%/c", Prefix: "notes/", Text: "NOTES", Limit: 1}
		first, err := s.SearchAcrossScopes(t.Context(), query)
		if err != nil || len(first.Items) != 1 || first.Items[0].Namespace != selected || first.Items[0].Key != "notes/a" || first.Next == "" {
			t.Fatalf("first page: %+v %v", first, err)
		}
		query.Cursor = first.Next
		last, err := s.SearchAcrossScopes(t.Context(), query)
		if err != nil || len(last.Items) != 1 || last.Items[0].Namespace != selected || last.Items[0].Key != "notes/b" || last.Next != "" {
			t.Fatalf("last page: %+v %v", last, err)
		}
		for _, workflow := range []string{"other", ""} {
			changed := query
			changed.WorkflowID = workflow
			if _, err := s.SearchAcrossScopes(t.Context(), changed); !errors.Is(err, objects.ErrInvalid) {
				t.Fatalf("cursor accepted changed workflow %q: %v", workflow, err)
			}
		}
	}
	for _, query := range []objects.SearchQuery{
		{Scope: objects.Run, WorkflowID: "one"},
		{Scope: objects.Assets, WorkflowID: "one"},
		{WorkflowID: "one", RunID: "one"},
		{WorkflowID: "one", ElementType: "intent", ElementID: "one"},
		{WorkflowID: "bad\x00id"},
	} {
		query.Limit = 10
		if _, err := s.SearchAcrossScopes(t.Context(), query); !errors.Is(err, objects.ErrInvalid) {
			t.Fatalf("invalid filters accepted: %+v %v", query, err)
		}
	}
}
