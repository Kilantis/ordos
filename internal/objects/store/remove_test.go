//go:build integration

package store_test

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestRemoveNamespacePreservesOtherReferences(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "run/check/storage", "result", "kept", objects.Condition{})
	if err := s.Snapshot(t.Context(), "run/check/storage", "input/saved"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RemoveNamespace(t.Context(), "run/check/storage"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Head(t.Context(), objects.Address{Namespace: "run/check/storage", Key: "result"}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("removed collection: %v", err)
	}
	if got := read(t, s, "input/saved", "result"); got != "kept" {
		t.Fatalf("snapshot lost bytes: %q", got)
	}
	if err := s.RemoveNamespace(t.Context(), "input/saved"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Head(t.Context(), objects.Address{Namespace: "input/saved", Key: "result"}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("removed snapshot: %v", err)
	}
}
