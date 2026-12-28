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

func label(t *testing.T, s *store.Store, key string, labels map[string]string) objects.Object {
	t.Helper()
	labelled, err := s.SetLabels(t.Context(), objects.Address{Namespace: "files", Key: key}, store.ReplaceLabels(labels), 0, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	return labelled
}

func labelsOf(t *testing.T, s *store.Store, namespace, key string) map[string]string {
	t.Helper()
	object, err := s.Head(t.Context(), objects.Address{Namespace: namespace, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return object.Labels
}

func TestLabelsFollowTheKey(t *testing.T) {
	s, database := setup(t)
	original := put(t, s, "files", "report", "one")
	want := map[string]string{"stage": "draft", "owner": "web"}
	if labelled := label(t, s, "report", want); labelled.ETag != original.ETag || labelled.Revision != 2 {
		t.Fatalf("labels changed the content's version: %+v", labelled)
	}
	put(t, s, "files", "report", "two")
	if got := labelsOf(t, s, "files", "report"); !maps.Equal(got, want) {
		t.Fatalf("new content has %v", got)
	}
	if got := keys(t, s, "files", objects.ListOptions{Text: "STAGE", Limit: 1}); !slices.Equal(got, []string{"report"}) {
		t.Errorf("search by label name: %v", got)
	}
	renamed, err := s.Rename(t.Context(), objects.Address{Namespace: "files", Key: "report"}, "archive/report", objects.Condition{})
	if err != nil || !maps.Equal(renamed.Labels, want) || renamed.ID != original.ID || renamed.Key != "archive/report" {
		t.Fatalf("renamed: %+v %v", renamed, err)
	}
	if err := snapshot(t, database, s, "files", "input/copy"); err != nil {
		t.Fatal(err)
	}
	if got := labelsOf(t, s, "input/copy", "archive/report"); !maps.Equal(got, want) {
		t.Fatalf("the copy has %v", got)
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: "files", Key: "archive/report"}, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	put(t, s, "files", "archive/report", "three")
	if got := labelsOf(t, s, "files", "archive/report"); got != nil {
		t.Fatalf("a deleted object left its labels: %v", got)
	}
}

func TestLabelChanges(t *testing.T) {
	s, database := setup(t)
	object := put(t, s, "files", "report", "one")
	address := objects.Address{Namespace: "files", Key: "report"}
	label(t, s, "report", map[string]string{"stage": "draft", "owner": "web"})
	merged, err := s.SetLabels(t.Context(), address, store.MergeLabels(map[string]*string{"stage": new("final"), "owner": nil, "absent": nil}), 0, objects.Condition{ETag: object.ETag})
	if err != nil || !maps.Equal(merged.Labels, map[string]string{"stage": "final"}) {
		t.Fatalf("merged: %v %v", merged.Labels, err)
	}
	for name, test := range map[string]struct {
		labels    map[string]string
		limit     int
		condition objects.Condition
		want      error
	}{
		"name":  {labels: map[string]string{"Stage": "x"}, want: objects.ErrInvalid},
		"value": {labels: map[string]string{"stage": "a\nb"}, want: objects.ErrInvalid},
		"size":  {labels: map[string]string{"stage": strings.Repeat("a", 6)}, limit: 10, want: objects.ErrTooLarge},
		"etag":  {labels: nil, condition: objects.Condition{ETag: "other"}, want: objects.ErrConflict},
	} {
		if _, err := s.SetLabels(t.Context(), address, store.ReplaceLabels(test.labels), test.limit, test.condition); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	if err := freeze(t, database, s, "files"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetLabels(t.Context(), address, store.ReplaceLabels(nil), 0, objects.Condition{}); !errors.Is(err, objects.ErrReadOnly) {
		t.Errorf("a closed namespace took labels: %v", err)
	}
}

func TestListFilters(t *testing.T) {
	s, _ := setup(t)
	for key, labels := range map[string]map[string]string{
		"a": {"stage": "draft", "description": "Booking rules"},
		"b": {"stage": "final"},
		"c": {"stage": "drafted", "empty": ""},
		"d": nil,
	} {
		put(t, s, "files", key, strings.Repeat(key, int(key[0]-'a')+1))
		label(t, s, key, labels)
	}
	for name, test := range map[string]struct {
		options objects.ListOptions
		want    []string
	}{
		"exact":         {objects.ListOptions{Labels: map[string]string{"stage": "draft"}}, []string{"a"}},
		"prefix":        {objects.ListOptions{LabelPrefixes: map[string]string{"stage": "draft"}}, []string{"a", "c"}},
		"any value":     {objects.ListOptions{LabelPrefixes: map[string]string{"stage": ""}}, []string{"a", "b", "c"}},
		"empty value":   {objects.ListOptions{Labels: map[string]string{"empty": ""}}, []string{"c"}},
		"both":          {objects.ListOptions{Labels: map[string]string{"empty": ""}, LabelPrefixes: map[string]string{"stage": "f"}}, []string{}},
		"text":          {objects.ListOptions{Text: "BOOKING"}, []string{"a"}},
		"largest first": {objects.ListOptions{Sort: objects.BySize}, []string{"d", "c", "b", "a"}},
		"smallest":      {objects.ListOptions{Sort: objects.BySize, Order: objects.Ascending}, []string{"a", "b", "c", "d"}},
	} {
		for limit := 1; limit < 6; limit++ {
			test.options.Limit = limit
			if got := keys(t, s, "files", test.options); !slices.Equal(got, test.want) {
				t.Errorf("%s, pages of %d: %q, want %q", name, limit, got, test.want)
			}
		}
	}
	page, err := s.List(t.Context(), "files", objects.ListOptions{Limit: 1})
	if err != nil || page.Items[0].Labels["stage"] != "draft" {
		t.Errorf("listed labels: %+v %v", page.Items, err)
	}
	for name, options := range map[string]objects.ListOptions{
		"no limit":         {},
		"unknown sort":     {Limit: 1, Sort: "name"},
		"unknown order":    {Limit: 1, Order: "up"},
		"groups by size":   {Limit: 1, Sort: objects.BySize, Delimiter: "/"},
		"other delimiter":  {Limit: 1, Delimiter: ":"},
		"broken page":      {Limit: 1, Cursor: "x"},
		"broken label":     {Limit: 1, Labels: map[string]string{"A": ""}},
		"control in value": {Limit: 1, LabelPrefixes: map[string]string{"a": "\n"}},
	} {
		if _, err := s.List(t.Context(), "files", options); !errors.Is(err, objects.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

func TestRenameRefusals(t *testing.T) {
	s, database := setup(t)
	put(t, s, "files", "a", "a")
	put(t, s, "files", "b", "b")
	from := objects.Address{Namespace: "files", Key: "a"}
	for name, test := range map[string]struct {
		from      objects.Address
		to        string
		condition objects.Condition
		want      error
	}{
		"taken":   {from, "b", objects.Condition{}, objects.ErrConflict},
		"changed": {from, "c", objects.Condition{ETag: "other"}, objects.ErrConflict},
		"absent":  {objects.Address{Namespace: "files", Key: "z"}, "c", objects.Condition{}, objects.ErrNotFound},
		"empty":   {from, "", objects.Condition{}, objects.ErrInvalid},
	} {
		if _, err := s.Rename(t.Context(), test.from, test.to, test.condition); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	if err := freeze(t, database, s, "files"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(t.Context(), from, "a", objects.Condition{}); !errors.Is(err, objects.ErrReadOnly) {
		t.Errorf("a closed namespace accepted a rename: %v", err)
	}
}
