package knowledge

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestServiceScopesAndKeys(t *testing.T) {
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "own"}
	service := NewService(nil, Access{
		RunID: "own-run", Element: element,
		Read: corpus.Filter{
			{Scope: element, Keys: []string{"summary"}},
			{Scope: element, Keys: []string{"design"}},
			{Scope: corpus.Scope{Kind: corpus.RunScope, ID: "own-run"}},
		},
	}, nil)
	for _, kind := range []corpus.ScopeKind{corpus.ElementScope, corpus.RunScope} {
		scope, err := service.ResolveScope(corpus.Scope{Kind: kind})
		if err != nil || scope.ID == "" {
			t.Fatalf("resolve %s: %+v, %v", kind, scope, err)
		}
		if _, err := service.ResolveScope(corpus.Scope{Kind: kind, ID: "other"}); !errors.Is(err, corpus.ErrInvalid) {
			t.Fatalf("supplied %s ID: %v", kind, err)
		}
	}
	filter, err := service.Filter(corpus.Filter{{Scope: element}}, []string{"summary", "design"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"summary", "design"} {
		if !filter.Allows(element, key) {
			t.Fatalf("separate grants must permit %s", key)
		}
	}
	for _, requested := range []corpus.Filter{
		{{AllScopes: true}},
		{{Scope: corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "other"}}},
		{{Scope: element, Keys: []string{"secret"}}},
		{{Scope: corpus.Scope{Kind: corpus.RunScope, ID: "other-run"}}},
	} {
		if _, err := service.Filter(requested, nil, false); !errors.Is(err, corpus.ErrForbidden) {
			t.Fatalf("filter %+v: %v", requested, err)
		}
	}
	filter, err = service.Filter(nil, []string{}, false)
	if err != nil || filter == nil || len(filter) != 0 {
		t.Fatalf("empty keys must retain deny-all: %+v, %v", filter, err)
	}
}

func TestOperatorKnowledgePermissions(t *testing.T) {
	service := NewService(nil, Access{Operator: &OperatorRights{List: true}}, nil)
	filter, err := service.Filter(nil, nil, true)
	if err != nil || !filter.Allows(corpus.Scope{Kind: corpus.RunScope, ID: "any"}, "summary") {
		t.Fatalf("operator listing: %+v, %v", filter, err)
	}
	if _, err = service.Filter(nil, nil, false); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("listing permission must not permit searching content: %v", err)
	}
	if _, err = NewService(nil, Access{}, nil).Filter(nil, nil, true); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("no grants: %v", err)
	}
}
