//go:build integration

package store_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

const layer = "element/intent/rooms"

func keys(t *testing.T, s *store.Store, namespace string, options objects.ListOptions) []string {
	t.Helper()
	found := []string{}
	for {
		page, err := s.List(t.Context(), namespace, options)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items)+len(page.Prefixes) > options.Limit {
			t.Fatalf("a page of %d holds %+v", options.Limit, page)
		}
		// Within a page, prefixes and items keep the order of the listing.
		for _, item := range page.Items {
			name := item.Key
			if item.Element != "" {
				name += "*"
			}
			if item.Kind == objects.Hidden {
				name += "!"
			}
			found = append(found, name)
		}
		found = append(found, page.Prefixes...)
		if page.Next == "" {
			return found
		}
		options.Cursor = page.Next
	}
}

// A job sees the global files with its element's changes on top; global files
// stay as they are.
func TestElementChangesStayInItsLayer(t *testing.T) {
	s, _ := setup(t)
	job := s.Bind(store.Binding{Over: true})
	other := "element/intent/doors"
	for _, key := range []string{"docs/a", "docs/b", "docs/c", "readme"} {
		put(t, s, objects.Files, key, "global "+key)
	}
	if got := read(t, job, layer, "docs/a"); got != "global docs/a" {
		t.Fatalf("an unchanged file reads %q", got)
	}
	global, err := job.Head(t.Context(), objects.Address{Namespace: layer, Key: "docs/a"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := job.Put(t.Context(), objects.Address{Namespace: layer, Key: "docs/a"}, objects.Object{}, strings.NewReader("own"), 3, store.PutOptions{Condition: objects.Condition{ETag: global.ETag}})
	if err != nil {
		t.Fatal(err)
	}
	if changed.ID == global.ID || changed.Revision != 1 || changed.Element != "intent/rooms" || changed.Base != global.ETag || changed.Stale {
		t.Fatalf("the element's version is %+v, over %+v", changed, global)
	}
	put(t, job, layer, "docs/new", "own")
	if err := job.Delete(t.Context(), objects.Address{Namespace: layer, Key: "docs/b"}, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if _, err := job.Head(t.Context(), objects.Address{Namespace: layer, Key: "docs/b"}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("a deleted file is still there: %v", err)
	}
	if err := job.Delete(t.Context(), objects.Address{Namespace: layer, Key: "docs/b"}, objects.Condition{}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("a deleted file is deleted again: %v", err)
	}

	for limit := 1; limit < 6; limit++ {
		for _, test := range []struct {
			store     *store.Store
			namespace string
			options   objects.ListOptions
			want      []string
		}{
			{job, layer, objects.ListOptions{}, []string{"docs/a*", "docs/c", "docs/new*", "readme"}},
			{job, layer, objects.ListOptions{Order: objects.Descending}, []string{"readme", "docs/new*", "docs/c", "docs/a*"}},
			{job, layer, objects.ListOptions{Delimiter: "/", Prefix: "docs/"}, []string{"docs/a*", "docs/c", "docs/new*"}},
			{job, layer, objects.ListOptions{Text: "NEW"}, []string{"docs/new*"}},
			{job, other, objects.ListOptions{Prefix: "docs/"}, []string{"docs/a", "docs/b", "docs/c"}},
			{s, objects.Files, objects.ListOptions{}, []string{"docs/a", "docs/b", "docs/c", "readme"}},
			{s, layer, objects.ListOptions{}, []string{"docs/a*", "docs/b*!", "docs/new*"}},
			{s, layer, objects.ListOptions{Sort: objects.ByUpdated}, []string{"docs/b*!", "docs/new*", "docs/a*"}},
			{s, layer, objects.ListOptions{Sort: objects.ByUpdated, Order: objects.Ascending}, []string{"docs/a*", "docs/new*", "docs/b*!"}},
		} {
			test.options.Limit = limit
			if got := keys(t, test.store, test.namespace, test.options); !slices.Equal(got, test.want) {
				t.Errorf("pages of %d list %q in %s with %+v, want %q", limit, got, test.namespace, test.options, test.want)
			}
		}
	}
	if got := read(t, s, objects.Files, "docs/a"); got != "global docs/a" {
		t.Fatalf("the global file became %q", got)
	}
}

func TestStaleLayerVersions(t *testing.T) {
	s, _ := setup(t)
	job := s.Bind(store.Binding{Over: true})
	first := put(t, s, objects.Files, "plan", "first")
	put(t, job, layer, "plan", "own")
	put(t, job, layer, "hidden", "own")
	stale := func(key string) bool {
		t.Helper()
		page, err := s.List(t.Context(), layer, objects.ListOptions{Prefix: key, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		return page.Items[0].Stale
	}
	if stale("plan") {
		t.Error("a new version is out of date")
	}
	second := put(t, s, objects.Files, "plan", "second")
	put(t, job, layer, "plan", "own again")
	if !stale("plan") {
		t.Error("rewriting the element's version made it account for a file it was not compared with")
	}
	if _, err := s.Put(t.Context(), objects.Address{Namespace: layer, Key: "plan"}, objects.Object{}, strings.NewReader("merged"), 6, store.PutOptions{Base: &second.ETag}); err != nil {
		t.Fatal(err)
	}
	if stale("plan") {
		t.Error("the merged version is out of date")
	}
	if _, err := s.Put(t.Context(), objects.Address{Namespace: objects.Files, Key: "plan"}, objects.Object{}, strings.NewReader("x"), 1, store.PutOptions{Base: &first.ETag}); !errors.Is(err, objects.ErrInvalid) {
		t.Errorf("a global file accepted a base: %v", err)
	}
	put(t, s, objects.Files, "hidden", "appeared")
	if !stale("hidden") {
		t.Error("a version does not see that a global file appeared")
	}
	// Dropping the element's version gives the global file back.
	if err := s.Delete(t.Context(), objects.Address{Namespace: layer, Key: "plan"}, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, job, layer, "plan"); got != "second" {
		t.Errorf("after the revert the element reads %q", got)
	}
	if err := job.Delete(t.Context(), objects.Address{Namespace: layer, Key: "plan"}, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: layer, Key: "plan"}, objects.Condition{}); err != nil {
		t.Fatalf("what hides a global file cannot be dropped: %v", err)
	}
	if got := read(t, job, layer, "plan"); got != "second" {
		t.Errorf("after showing the file again the element reads %q", got)
	}
}

func TestLayerVersionTakesTheLabels(t *testing.T) {
	s, _ := setup(t)
	job := s.Bind(store.Binding{Over: true})
	put(t, s, objects.Files, "plan", "global")
	global, element := objects.Address{Namespace: objects.Files, Key: "plan"}, objects.Address{Namespace: layer, Key: "plan"}
	if _, err := s.SetLabels(t.Context(), global, store.ReplaceLabels(map[string]string{"stage": "draft"}), 0, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	owned, err := job.SetLabels(t.Context(), element, store.MergeLabels(map[string]*string{"owner": new("web")}), 0, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"stage": "draft", "owner": "web"}; owned.Element == "" || !maps.Equal(owned.Labels, want) {
		t.Errorf("labelling a global file gave the element %+v", owned)
	}
	if got := read(t, job, layer, "plan"); got != "global" {
		t.Errorf("the labelled version reads %q", got)
	}
	untouched, err := s.Head(t.Context(), global)
	if err != nil || !maps.Equal(untouched.Labels, map[string]string{"stage": "draft"}) {
		t.Errorf("the global file has %v, %v", untouched.Labels, err)
	}
	other := objects.Address{Namespace: "element/intent/doors", Key: "plan"}
	copied := put(t, job, other.Namespace, other.Key, "own")
	if !maps.Equal(copied.Labels, map[string]string{"stage": "draft"}) {
		t.Errorf("the element's first version has %v", copied.Labels)
	}
	if got := keys(t, job, layer, objects.ListOptions{Limit: 5, Labels: map[string]string{"owner": "web"}}); !slices.Equal(got, []string{"plan*"}) {
		t.Errorf("the label selects %q", got)
	}
}
