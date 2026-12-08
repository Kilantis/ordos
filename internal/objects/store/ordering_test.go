//go:build integration

package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

// Equal sizes must neither skip nor repeat keys across pages.
func TestSizeOrderedPagesEachKeyOnce(t *testing.T) {
	s, _ := setup(t)
	// Four keys share one size, and the smallest and largest objects sit at
	// neither end of the key order.
	for key, content := range map[string]string{"delta": "aaa", "alpha": "aaa", "charlie": "aaa", "bravo": "aaa", "echo": "aaaaaa", "foxtrot": "a"} {
		put(t, s, "project", key, content, objects.Condition{})
	}
	for _, order := range []string{objects.Ascending, objects.Descending} {
		var keys []string
		options := objects.ListOptions{Limit: 1, Sort: objects.BySize, Order: order}
		for {
			page, err := s.List(t.Context(), "project", options)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				keys = append(keys, item.Key)
			}
			if page.Next == "" {
				break
			}
			options.Cursor = page.Next
		}
		want := []string{"foxtrot", "alpha", "bravo", "charlie", "delta", "echo"}
		if order == objects.Descending {
			slices.Reverse(want)
		}
		if !slices.Equal(keys, want) {
			t.Fatalf("size %s: %v want %v", order, keys, want)
		}
	}
}

// A delimiter must collapse each group once in either direction.
func TestKeyOrderedListingRunsBothWays(t *testing.T) {
	s, _ := setup(t)
	for _, key := range []string{"toto", "toto/titi", "toto/tree/leaf", "totoro"} {
		put(t, s, "project", key, key, objects.Condition{})
	}
	for _, tc := range []struct {
		order string
		want  []string
	}{
		{objects.Ascending, []string{"toto", "toto/", "totoro"}},
		{objects.Descending, []string{"totoro", "toto/", "toto"}},
	} {
		var names []string
		options := objects.ListOptions{Prefix: "toto", Delimiter: "/", Limit: 1, Order: tc.order}
		for {
			page, err := s.List(t.Context(), "project", options)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				names = append(names, item.Key)
			}
			names = append(names, page.Prefixes...)
			if page.Next == "" {
				break
			}
			options.Cursor = page.Next
		}
		if !slices.Equal(names, tc.want) {
			t.Fatalf("key %s: %v want %v", tc.order, names, tc.want)
		}
	}
}

// Changing a cursor's ordering would skip or repeat rows.
func TestListingCursorIsBoundToItsOrdering(t *testing.T) {
	s, _ := setup(t)
	for _, key := range []string{"alpha", "apple", "bravo", "charlie", "delta"} {
		put(t, s, "project", key, strings.Repeat("a", len(key)), objects.Condition{})
	}
	issued := func(options objects.ListOptions) string {
		t.Helper()
		options.Limit = 1
		page, err := s.List(t.Context(), "project", options)
		if err != nil || page.Next == "" {
			t.Fatalf("no cursor for %+v: %v", options, err)
		}
		return page.Next
	}
	bySize := issued(objects.ListOptions{Sort: objects.BySize})
	byKey := issued(objects.ListOptions{})
	descending := issued(objects.ListOptions{Order: objects.Descending})
	prefixed := issued(objects.ListOptions{Prefix: "a"})
	for _, tc := range []struct {
		name    string
		cursor  string
		options objects.ListOptions
	}{
		{"size cursor on a key listing", bySize, objects.ListOptions{}},
		{"key cursor on a size listing", byKey, objects.ListOptions{Sort: objects.BySize}},
		{"ascending cursor on a descending listing", byKey, objects.ListOptions{Order: objects.Descending}},
		{"descending cursor on an ascending listing", descending, objects.ListOptions{}},
		{"size cursor on a descending size listing", bySize, objects.ListOptions{Sort: objects.BySize, Order: objects.Descending}},
		{"prefixed cursor on the whole namespace", prefixed, objects.ListOptions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := tc.options
			options.Limit, options.Cursor = 10, tc.cursor
			if _, err := s.List(t.Context(), "project", options); !errors.Is(err, objects.ErrInvalid) {
				t.Fatalf("accepted a foreign cursor: %v", err)
			}
		})
	}
	// The same cursor in its own listing is of course accepted.
	page, err := s.List(t.Context(), "project", objects.ListOptions{Sort: objects.BySize, Limit: 10, Cursor: bySize})
	if err != nil || len(page.Items) != 4 {
		t.Fatalf("own cursor: %#v %v", page.Items, err)
	}
}

// Size ordering cannot group keys by delimiter.
func TestListingRefusesAnOrderingItCannotServe(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "project", "toto/titi", "content", objects.Condition{})
	for _, tc := range []struct {
		name    string
		options objects.ListOptions
	}{
		{"unknown column", objects.ListOptions{Sort: "updated"}},
		{"unknown direction", objects.ListOptions{Order: "descending"}},
		{"size with a delimiter", objects.ListOptions{Sort: objects.BySize, Delimiter: "/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := tc.options
			options.Limit = 10
			if _, err := s.List(t.Context(), "project", options); !errors.Is(err, objects.ErrInvalid) {
				t.Fatalf("accepted: %v", err)
			}
		})
	}
}
