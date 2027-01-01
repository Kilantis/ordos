//go:build integration

package blobstore_test

import (
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore/storetest"
)

func TestFiles_MoveToSameKeyPreservesObject(t *testing.T) {
	files := storetest.Open(t).Files()
	const key = "move/kept"
	writeObject(t, files, key, "kept content")
	if err := files.Move(t.Context(), key, key); err != nil {
		t.Fatal(err)
	}
	if content, exists := readObject(t, files, key); !exists || content != "kept content" {
		t.Fatalf("self-move changed content: %q, exists %t", content, exists)
	}
	keys, err := files.List(t.Context(), "move")
	if err != nil || !slices.Equal(keys, []string{key}) {
		t.Fatalf("self-move lost listing: %v, %v", keys, err)
	}
	if err := files.Move(t.Context(), "move/missing", "move/missing"); err == nil {
		t.Fatal("self-move of missing object succeeded")
	}
}
