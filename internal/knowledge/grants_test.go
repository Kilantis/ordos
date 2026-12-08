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
		Write: objects.WriteAccess{Knowledge: []objects.Scope{objects.Element, objects.Run}},
	}
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	workflow := corpus.Scope{Kind: corpus.WorkflowScope, ID: "delivery"}
	read, write, err := ResolveAccess(a, "run-one", element, workflow)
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
		{Kind: corpus.RunScope, ID: "run-two"},
		{Kind: corpus.ProjectScope},
	} {
		if write.Allows(scope, "summary") {
			t.Fatalf("access widened to %+v", scope)
		}
	}
	if _, _, err := ResolveAccess(a, "run-one", corpus.Scope{}, workflow); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid element: %v", err)
	}
	a.Write.Knowledge = []objects.Scope{objects.Output}
	if _, _, err := ResolveAccess(a, "run-one", element, workflow); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid scope: %v", err)
	}
}

// A job reads knowledge entries in all three scopes by default and writes none:
// publishing a copy of external material is always declared explicitly.
func TestAccessDefaultsDoNotGrantKnowledgeWrites(t *testing.T) {
	read, write, err := ResolveAccess(objects.Access{}, "run-one", corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}, corpus.Scope{Kind: corpus.WorkflowScope, ID: "delivery"})
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 3 || len(write) != 0 {
		t.Fatalf("defaults: read=%+v write=%+v", read, write)
	}
}
