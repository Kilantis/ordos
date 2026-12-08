package api_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

// The element page's declarations read from a definitions folder as the intent
// writes them: element types in project.yaml, entries triggers without
// path, proof or expressions.
func TestDecodeFolder_ReadsElementDeclarationsAndEntriesTriggers(t *testing.T) {
	files := map[string][]byte{
		"project.yaml": []byte(`type: project
elements:
  intent:
    counters:
      coverage: {title: Coverage, mode: last, unit: "%"}
      review-findings: {title: Review findings, mode: sum}
    sections:
      merge-requests: {title: Merge requests}
      acceptance: {title: Acceptance}
      links: {title: Links}
`),
		"triggers/entries.yaml": []byte(`type: trigger
id: entries
definition:
  source: entries
  triggers:
    merge-ready:
      elementType: intent
      section: merge-requests
      on: all-done
    acceptance:
      elementType: intent
      entry: business-acceptance
      on: changed
`),
	}
	defs, err := api.DecodeFolder(files, nil)
	if err != nil {
		t.Fatal(err)
	}
	intent := defs.Elements["intent"]
	if len(intent.Counters) != 2 || intent.Counters[0] != (definitions.CounterDeclaration{Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%"}) || len(intent.Sections) != 3 || intent.Sections[2].Key != "links" {
		t.Fatalf("elements = %+v", defs.Elements)
	}
	entries := defs.Triggers["entries"]
	if entries.Source != definitions.EntriesSource || entries.Path != "" || entries.Triggers["merge-ready"].Section != "merge-requests" || entries.Triggers["acceptance"].On != "changed" {
		t.Fatalf("trigger = %+v", entries)
	}
}
