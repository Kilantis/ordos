package api_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
)

// change applies the documents of one file to definitions.
func change(t *testing.T, current api.Definitions, content string, how api.DocumentsChange) (api.Definitions, []string, error) {
	t.Helper()
	found, err := documents.Read(map[string][]byte{"project.yaml": []byte(content)})
	if err != nil {
		t.Fatal(err)
	}
	declared, err := folder.Read(found, nil, how.Patch)
	if err != nil {
		t.Fatal(err)
	}
	next, changes, err := api.ChangeDefinitions(current, declared, how.Over(found, 0))
	var written []string
	for _, one := range changes {
		written = append(written, one.Change+" "+one.Path)
	}
	return next, written, err
}

const wholeProject = `type: project
context: [{prompt: vocabulary}]
prompts: {vocabulary: Say knowledge base.}
elements:
  intent:
    counters:
      coverage: {title: Coverage, mode: last, unit: "%"}
      findings: {title: Findings, mode: sum}
    sections:
      merge-requests: {title: Merge requests}
---
type: trigger
id: entries
definition:
  source: entries
  triggers:
    merge-ready: {elementType: intent, section: merge-requests, on: all-done}
---
type: variables
experiments: {style: {a: 80, b: 20}}
variables:
  model: large
  tone: {experiment: style, arms: {a: short, b: long}}
---
type: workflow
id: team/build
workflow: {name: Build}
steps: [{name: compile, jobs: [compile]}]
jobs: {compile: {image: golang, timeout: 5m}}
`

var wholePaths = []string{"context", "elements/intent", "experiments/style", "prompts/vocabulary", "triggers/entries", "variables/model", "variables/tone", "workflows/team/build"}

func project(t *testing.T) api.Definitions {
	t.Helper()
	defs, changes, err := change(t, api.Definitions{}, wholeProject, api.DocumentsChange{})
	if err != nil {
		t.Fatal(err)
	}
	if want := prefixed("created ", wholePaths); !slices.Equal(changes, want) {
		t.Fatalf("changes = %v, want %v", changes, want)
	}
	return defs
}

func prefixed(change string, paths []string) []string {
	var written []string
	for _, path := range paths {
		written = append(written, change+path)
	}
	return written
}

func TestChangeDefinitions_AppliesEveryKindOfObject(t *testing.T) {
	defs := project(t)
	intent := defs.Elements["intent"]
	if len(intent.Counters) != 2 || intent.Counters[0] != (definitions.CounterDeclaration{Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%"}) || len(intent.Sections) != 1 {
		t.Errorf("elements = %+v", defs.Elements)
	}
	if entries := defs.Triggers["entries"]; entries.Source != definitions.EntriesSource || entries.Triggers["merge-ready"].Section != "merge-requests" {
		t.Errorf("trigger = %+v", entries)
	}
	if build := defs.Workflows["team/build"]; build.Name != "Build" || build.Jobs["compile"].Image != "golang" || len(build.Steps) != 1 {
		t.Errorf("workflow = %+v", build)
	}
	if defs.Experiments["style"]["a"] != 80 || defs.Variables["tone"].Arms["b"] != "long" || defs.Prompts["vocabulary"] != "Say knowledge base." || len(defs.Context) != 1 {
		t.Errorf("definitions = %+v", defs)
	}
	again, changes, err := change(t, defs, wholeProject, api.DocumentsChange{})
	if err != nil || !slices.Equal(changes, prefixed("unchanged ", wholePaths)) || !reflect.DeepEqual(again, defs) {
		t.Errorf("applying again: %v, %v", changes, err)
	}
}

func TestChangeDefinitions_ApplyGivesTheDeclaredStateAndPatchMergesIt(t *testing.T) {
	current := project(t)
	partial := `type: workflow
id: team/build
workflow: {}
jobs: {compile: {image: rust, timeout: null}, lint: {image: alpine}}
`
	applied, changes, err := change(t, current, partial, api.DocumentsChange{})
	if err != nil || !slices.Equal(changes, []string{"updated workflows/team/build"}) {
		t.Fatalf("apply: %v, %v", changes, err)
	}
	if build := applied.Workflows["team/build"]; build.Name != "" || len(build.Steps) != 0 || len(build.Jobs) != 2 {
		t.Errorf("applied workflow = %+v", build)
	}
	patched, _, err := change(t, current, partial, api.DocumentsChange{Patch: true})
	if err != nil {
		t.Fatal(err)
	}
	if build := patched.Workflows["team/build"]; build.Name != "Build" || len(build.Steps) != 1 || build.Jobs["compile"].Image != "rust" || build.Jobs["compile"].Timeout != 0 || build.Jobs["lint"].Image != "alpine" {
		t.Errorf("patched workflow = %+v", build)
	}
	if current.Workflows["team/build"].Jobs["compile"].Image != "golang" {
		t.Error("the current definitions changed")
	}
}

func TestChangeDefinitions_PatchKeepsTheOrderOfElementDeclarations(t *testing.T) {
	next, _, err := change(t, project(t), `type: project
elements:
  intent:
    counters:
      cost: {title: Cost, mode: sum}
      coverage: {title: Line coverage}
    sections: null
`, api.DocumentsChange{Patch: true})
	if err != nil {
		t.Fatal(err)
	}
	intent := next.Elements["intent"]
	want := []definitions.CounterDeclaration{
		{Key: "coverage", Title: "Line coverage", Mode: "last", Unit: "%"},
		{Key: "findings", Title: "Findings", Mode: "sum"},
		{Key: "cost", Title: "Cost", Mode: "sum"},
	}
	if !slices.Equal(intent.Counters, want) || len(intent.Sections) != 0 {
		t.Errorf("elements = %+v", intent)
	}
}

func TestChangeDefinitions_PrunesDeletesAndIgnores(t *testing.T) {
	current := project(t)
	one := "type: variables\nvariables: {model: large}\n"
	for name, test := range map[string]struct {
		how  api.DocumentsChange
		want []string
	}{
		"prune": {api.DocumentsChange{Selection: documents.Selection{Prune: true}}, []string{"unchanged variables/model",
			"removed experiments/style", "removed variables/tone"}},
		"prefix":       {api.DocumentsChange{Selection: documents.Selection{Prune: true, Prefix: "workflows/team/"}}, []string{"unchanged variables/model", "removed workflows/team/build"}},
		"other prefix": {api.DocumentsChange{Selection: documents.Selection{Prune: true, Prefix: "workflows/other/"}}, []string{"unchanged variables/model"}},
		"ignore": {api.DocumentsChange{Selection: documents.Selection{Prune: true, Ignore: []string{"variables/tone", "experiments", "context", "elements", "triggers/entries", "prompts"}}},
			[]string{"unchanged variables/model"}},
		"ignored declaration": {api.DocumentsChange{Selection: documents.Selection{Ignore: []string{"variables"}}}, nil},
		"delete":              {api.DocumentsChange{Delete: true}, []string{"removed variables/model"}},
	} {
		if _, changes, err := change(t, current, one, test.how); err != nil || !slices.Equal(changes, test.want) {
			t.Errorf("%s: %v, %v", name, changes, err)
		}
	}
	if _, changes, err := change(t, api.Definitions{}, one, api.DocumentsChange{Delete: true}); err != nil || len(changes) != 0 {
		t.Errorf("deleting what does not exist: %v, %v", changes, err)
	}
}

func TestChangeDefinitions_NamesTheDocumentOfEachProblem(t *testing.T) {
	_, _, err := change(t, api.Definitions{}, `type: workflow
id: build
workflow: {}
jobs: {compile: {imgae: golang}}
---
type: variables
experiments: {style: {a: null}}
`, api.DocumentsChange{})
	var refused *api.Failure
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v", err)
	}
	var problems []string
	for _, violation := range refused.Details[0].Violations {
		problems = append(problems, violation.Description)
	}
	if len(problems) != 2 || !strings.HasPrefix(problems[0], "experiments/style (project.yaml:6): ") || !strings.HasPrefix(problems[1], "workflows/build (project.yaml:1): ") || !strings.Contains(problems[1], "imgae") {
		t.Errorf("problems = %q", problems)
	}
	if _, _, err := change(t, project(t), "type: variables\nvariables: {model: null}\n", api.DocumentsChange{Patch: true}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("a patch removed an object: %v", err)
	}
}

func TestChangeResources(t *testing.T) {
	stored := map[string]api.Resource{"same": {ETag: "1"}, "mode": {ETag: "2"}, "team/old": {ETag: "3"}, "old": {ETag: "4"}}
	declared := map[string]api.Resource{"same": {ETag: "1"}, "mode": {ETag: "2", Executable: true}, "new": {ETag: "5"}}
	for name, test := range map[string]struct {
		how  api.DocumentsChange
		want []api.DefinitionChange
	}{
		"apply":  {api.DocumentsChange{}, made("updated resources/mode", "created resources/new", "unchanged resources/same")},
		"prune":  {api.DocumentsChange{Selection: documents.Selection{Prune: true, Prefix: "resources/team/"}}, made("updated resources/mode", "created resources/new", "unchanged resources/same", "removed resources/team/old")},
		"delete": {api.DocumentsChange{Delete: true, Selection: documents.Selection{Ignore: []string{"resources/mode"}}}, made("removed resources/same")},
	} {
		if changes := api.ChangeResources(stored, declared, test.how); !slices.Equal(changes, test.want) {
			t.Errorf("%s: %v", name, changes)
		}
	}
}
