package memories

import (
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

// A job declaring nothing reads project and element memories and writes only
// its element's; an explicit empty list revokes the write.
func TestAccessDefaults(t *testing.T) {
	element := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	project := corpus.Scope{Kind: corpus.ProjectScope}
	read, write, err := ResolveAccess(objects.Access{}, element)
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 2 || !read.Allows(project, "habits") || !read.Allows(element, "decisions") {
		t.Fatalf("default read: %+v", read)
	}
	if len(write) != 1 || !write.Allows(element, "decisions") || write.Allows(project, "habits") {
		t.Fatalf("default write: %+v", write)
	}
	_, write, err = ResolveAccess(objects.Access{Write: objects.WriteAccess{Memory: []objects.Scope{}}}, element)
	if err != nil || len(write) != 0 {
		t.Fatalf("revoked write: %+v, %v", write, err)
	}
	_, write, err = ResolveAccess(objects.Access{Write: objects.WriteAccess{Memory: []objects.Scope{objects.Project, objects.Run}}}, element)
	if err != nil || !write.Allows(project, "habits") || !write.Allows(element, "decisions") {
		t.Fatalf("declared write: %+v, %v", write, err)
	}
}
