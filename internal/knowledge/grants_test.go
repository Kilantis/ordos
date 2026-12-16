package knowledge

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

func TestAccessResolvesOnlyCurrentScopes(t *testing.T) {
	a := objects.Access{
		Read:  objects.ReadAccess{Knowledge: []objects.Scope{}},
		Write: objects.WriteAccess{Knowledge: []objects.Scope{objects.Element}},
	}
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	read, write, err := ResolveAccess(a, element)
	if err != nil {
		t.Fatal(err)
	}
	if !write.Allows(element, "summary") || read.Allows(element, "summary") {
		t.Fatal("write changed read access")
	}
	if !write.Allows(element, "other") {
		t.Fatal("scope write restricted a key")
	}
	for _, scope := range []corpus.Scope{
		{Kind: corpus.ElementScope, Type: "intent", ID: "43"},
		{Kind: corpus.ProjectScope},
	} {
		if write.Allows(scope, "summary") {
			t.Fatalf("access widened to %+v", scope)
		}
	}
	if _, _, err := ResolveAccess(a, corpus.Scope{}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid element: %v", err)
	}
	a.Write.Knowledge = []objects.Scope{objects.Output}
	if _, _, err := ResolveAccess(a, element); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid scope: %v", err)
	}
}

// Run and workflow declarations recorded before those scopes were merged into
// the element resolve to the job's element, once.
func TestAccessResolvesFormerScopesToTheElement(t *testing.T) {
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	a := objects.Access{Read: objects.ReadAccess{Knowledge: []objects.Scope{objects.Element, objects.Run, objects.Workflow}}}
	read, _, err := ResolveAccess(a, element)
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || !read.Allows(element, "summary") {
		t.Fatalf("former scopes: %+v", read)
	}
}

// A job reads project knowledge by default and writes none: publishing a copy
// of external material is always declared explicitly.
func TestAccessDefaultsDoNotGrantKnowledgeWrites(t *testing.T) {
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	read, write, err := ResolveAccess(objects.Access{}, element)
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || !read.Allows(corpus.Scope{Kind: corpus.ProjectScope}, "guide") || read.Allows(element, "guide") || len(write) != 0 {
		t.Fatalf("defaults: read=%+v write=%+v", read, write)
	}
}
