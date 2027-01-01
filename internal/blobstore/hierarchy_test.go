//go:build integration

package blobstore_test

import (
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore/storetest"
)

// A key and the keys below it are independent objects. Insert out of order to
// test sorting, then remove the middle and parent keys separately.
func TestFiles_NestedKeysAreIndependent(t *testing.T) {
	files := storetest.Open(t).Files()
	const above, between, beneath = "element/tea", "element/tea/leaves", "element/tea/leaves/two"
	const beside = "element/teapot"
	written := map[string]string{
		above: "the first", between: "the second", beneath: "the third", beside: "the fourth",
	}
	for _, key := range []string{beneath, beside, above, between} {
		writeObject(t, files, key, written[key])
	}
	found, err := files.List(t.Context(), above)
	if err != nil {
		t.Fatal(err)
	}
	if wants := []string{above, between, beneath}; !slices.Equal(found, wants) {
		t.Errorf("List(%s) = %v, want %v", above, found, wants)
	}

	kept := []string{above, between, beneath, beside}
	for _, removed := range []string{between, above} {
		if err := files.Delete(t.Context(), removed); err != nil {
			t.Fatalf("deleting %s: %v", removed, err)
		}
		if content, exists := readObject(t, files, removed); exists {
			t.Errorf("deleted key %s remains readable as %q", removed, content)
		}
		kept = slices.DeleteFunc(kept, func(key string) bool { return key == removed })
		for _, key := range kept {
			if content, exists := readObject(t, files, key); !exists || content != written[key] {
				t.Errorf("%s after deleting %s: content = %q, exists = %v; want %q", key, removed, content, exists, written[key])
			}
		}
	}
}

// Move promotes a staging object to its final key. A second upload of the same
// content racing to that key must still leave one complete object.
func TestFiles_MovePublishesAndRemovesSource(t *testing.T) {
	files := storetest.Open(t).Files()
	const final = "resources/blob/sha256/final"
	for _, staging := range []string{"resources/blob/staging/one", "resources/blob/staging/two"} {
		writeObject(t, files, staging, "moved content")
		if err := files.Move(t.Context(), staging, final); err != nil {
			t.Fatalf("moving %s to %s: %v", staging, final, err)
		}
		if content, exists := readObject(t, files, final); !exists || content != "moved content" {
			t.Errorf("final content = %q, exists = %v; want %q", content, exists, "moved content")
		}
		if _, exists := readObject(t, files, staging); exists {
			t.Errorf("%s still readable after move", staging)
		}
	}
}
