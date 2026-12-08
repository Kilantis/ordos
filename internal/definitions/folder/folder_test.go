package folder_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
)

// tree builds an in-memory folder from paths and texts.
func tree(entries ...string) map[string][]byte {
	files := map[string][]byte{}
	for index := 0; index < len(entries); index += 2 {
		files[entries[index]] = []byte(entries[index+1])
	}
	return files
}

func assembled(t *testing.T, files map[string][]byte) []folder.Definition {
	t.Helper()
	definitions, err := folder.Assemble(files, folder.MapReader(files))
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	return definitions
}

func sameJSON(t *testing.T, got any, want string) {
	t.Helper()
	var left, right any
	if err := json.Unmarshal(mustJSON(t, got), &left); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &right); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("got %s\nwant %s", mustJSON(t, got), want)
	}
}

func TestAssemble_MergesFragmentsInPathOrder(t *testing.T) {
	files := tree(
		"build/workflow.yaml", `type: workflow
id: build
workflow:
  image: golang
  env:
    GOFLAGS: -mod=readonly
  triggers:
    - {endpoint: source, trigger: push}
`,
		"build/steps.yaml", `type: workflow
id: build
steps:
  - name: compile
    jobs: [compile]
`,
		"build/jobs/compile.yaml", `type: workflow
id: build
workflow:
  env:
    CGO_ENABLED: "0"
  triggers:
    - {endpoint: source, trigger: tag}
jobs:
  compile:
    commands:
      - run: go build ./...
prompts:
  review: Read the change
`,
		"build/jobs/test.yaml", `type: workflow
id: build
steps:
  - name: test
    jobs: [test]
jobs:
  test:
    commands: [{run: go test ./...}]
`,
		"source.json", `{"type":"trigger","id":"source","definition":{"path":"/api/v1/hooks/source"}}`,
	)
	definitions := assembled(t, files)
	if len(definitions) != 2 || definitions[0].Type != "trigger" || definitions[1].ID != "build" {
		t.Fatalf("definitions = %+v", definitions)
	}
	build := definitions[1]
	if want := []string{"build/jobs/compile.yaml", "build/jobs/test.yaml", "build/steps.yaml", "build/workflow.yaml"}; !slices.Equal(build.Files, want) {
		t.Fatalf("files = %v, want %v", build.Files, want)
	}
	sameJSON(t, build.Document, `{
		"type": "workflow", "id": "build",
		"workflow": {
			"image": "golang",
			"env": {"GOFLAGS": "-mod=readonly", "CGO_ENABLED": "0"},
			"triggers": [{"endpoint": "source", "trigger": "tag"}, {"endpoint": "source", "trigger": "push"}]
		},
		"steps": [{"name": "test", "jobs": ["test"]}, {"name": "compile", "jobs": ["compile"]}],
		"jobs": {
			"compile": {"commands": [{"run": "go build ./..."}]},
			"test": {"commands": [{"run": "go test ./..."}]}
		},
		"prompts": {"review": "Read the change"}
	}`)
	sameJSON(t, definitions[0].Document, `{"type":"trigger","id":"source","definition":{"path":"/api/v1/hooks/source"}}`)
}

func TestAssemble_CompleteFileMatchesItsDraftBody(t *testing.T) {
	text := `{"type":"workflow","id":"build","workflow":{"priority":12345678901234567890},"steps":[],"jobs":{}}`
	definitions := assembled(t, tree("build.json", text))
	got, err := definitions[0].Body("workflow")
	if err != nil {
		t.Fatal(err)
	}
	document, err := folder.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	want, err := document.Body("workflow")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) || !strings.Contains(string(got), "12345678901234567890") {
		t.Fatalf("assembled body %s, single-file body %s", got, want)
	}
}

func TestAssemble_IgnoresFilesOtherThanFragments(t *testing.T) {
	files := tree(
		"README.md", "# notes",
		"build.sh", "#!/bin/sh",
		"tests/test_workflows.py", "import yaml",
		".hidden.yaml", "not: a definition",
		".github/workflows/ci.yml", "on: push",
		"build/.draft.json", "{}",
		"assets/schemas/review.schema.yaml", "type: object",
		"assets/config.json", `{"models": []}`,
		"build/WORKFLOW.YAML", "type: workflow\nid: build\nworkflow: {}\n",
	)
	definitions := assembled(t, files)
	if len(definitions) != 1 || definitions[0].ID != "build" || !slices.Equal(definitions[0].Files, []string{"build/WORKFLOW.YAML"}) {
		t.Fatalf("definitions = %+v", definitions)
	}
	if definitions, err := folder.Assemble(tree("README.md", "text"), nil); err != nil || len(definitions) != 0 {
		t.Fatalf("folder without fragments: %v, %v", definitions, err)
	}
}

func TestAssemble_NamesBothFilesOfAConflict(t *testing.T) {
	for _, test := range []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"scalar", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {image: golang}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {image: alpine}\n",
		), "b.yaml: workflow.image is also declared in a.yaml"},
		{"equal scalar", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {image: golang}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {image: golang}\n",
		), "b.yaml: workflow.image is also declared in a.yaml"},
		{"quoted field", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {files: {\"~/.gitconfig\": one}}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {files: {\"~/.gitconfig\": two}}\n",
		), `b.yaml: workflow.files["~/.gitconfig"] is also declared in a.yaml`},
		{"object and text", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {env: {A: one}}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {env: text}\n",
		), "b.yaml: workflow.env is also declared in a.yaml"},
		{"list and object", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {runnerTags: [gpu]}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {runnerTags: {gpu: true}}\n",
		), "b.yaml: workflow.runnerTags is also declared in a.yaml"},
		{"nested origin", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {env: {A: one}}\n",
			"b.yaml", "type: workflow\nid: build\nworkflow: {env: {B: two}}\n",
			"c.yaml", "type: workflow\nid: build\nworkflow: {env: {B: three}}\n",
		), "c.yaml: workflow.env.B is also declared in b.yaml"},
		{"trigger", tree(
			"a.json", `{"type":"trigger","id":"source","definition":{"path":"/a"}}`,
			"b.json", `{"type":"trigger","id":"source","definition":{"path":"/b"}}`,
		), "b.json: definition.path is also declared in a.json"},
		{"job", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {}\njobs: {compile: {image: golang}}\n",
			"b.yaml", "type: workflow\nid: build\njobs: {compile: {commands: [{run: make}]}}\n",
		), `b.yaml: job "compile" is also declared in a.yaml`},
		{"prompt", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {}\nprompts: {review: one}\n",
			"b.yaml", "type: workflow\nid: build\nprompts: {review: two}\n",
		), `b.yaml: prompt "review" is also declared in a.yaml`},
		{"step across files", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile}]\n",
			"b.yaml", "type: workflow\nid: build\nsteps: [{name: compile}]\n",
		), `b.yaml: step "compile" is also declared in a.yaml`},
		{"step in one file", tree(
			"a.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile}, {name: compile}]\n",
		), `a.yaml: step "compile" is declared twice`},
		{"missing workflow object", tree(
			"jobs/a.yaml", "type: workflow\nid: biuld\njobs: {compile: {}}\n",
			"jobs/b.yaml", "type: workflow\nid: biuld\njobs: {test: {}}\n",
		), `workflow "biuld": no fragment declares its workflow object (jobs/a.yaml, jobs/b.yaml)`},
		{"missing definition object", tree(
			"source.yaml", "type: trigger\nid: source\n",
		), `trigger "source": no fragment declares its definition object (source.yaml)`},
	} {
		t.Run(test.name, func(t *testing.T) {
			definitions, err := folder.Assemble(test.files, folder.MapReader(test.files))
			var problems *folder.Error
			if !errors.As(err, &problems) || !slices.Contains(problems.Problems, test.want) {
				t.Fatalf("assemble = %v, %v; want problem %q", definitions, err, test.want)
			}
		})
	}
}

func TestAssemble_NamesEachInvalidFile(t *testing.T) {
	for _, test := range []struct{ text, want string }{
		{"workflow: {}\nsteps: []\n", "must state type and id"},
		{"type: workflow\nworkflow: {}\n", "must state type and id"},
		{"type: workflow\nid: \"\"\nworkflow: {}\n", "must state type and id"},
		{"type: hook\nid: build\n", `definition type must be workflow or trigger, got "hook"`},
		{"[1, 2]", "must be an object stating type and id"},
		{"type: workflow\nid: build\nworkflow: {}\nstpes: []\n", `unknown field "stpes" in a workflow definition`},
		{"type: trigger\nid: source\ndefinition: {}\nsteps: []\n", `unknown field "steps" in a trigger definition`},
		{"type: workflow\nid: build\nworkflow: {steps: []}\n", "belong at the document root"},
		{"type: workflow\nid: build\nworkflow: {}\nsteps: {}\n", "steps must be a list"},
		{"type: workflow\nid: build\nworkflow: {}\nsteps:\n", "steps must be a list"},
		{"type: workflow\nid: build\nworkflow: []\n", "workflow must be an object"},
		{"type: workflow\nid: build\nworkflow: {}\njobs: []\n", "jobs must be an object"},
		{"type: trigger\nid: source\ndefinition: null\n", "definition must be an object"},
		{"type: workflow\nid: build\nworkflow: &settings {}\njobs: {a: *settings}\n", "unsupported"},
		{"type: workflow\nid: build\nworkflow: {}\n---\ntype: workflow\n", "exactly one YAML document"},
		{"type: workflow\nid: build\nworkflow: {description: \"" + strings.Repeat("x", folder.MaxFileBytes) + "\"}\n", "byte request limit"},
	} {
		_, err := folder.Assemble(tree("good.yaml", "type: workflow\nid: good\nworkflow: {}\n", "dir/bad.yaml", test.text), nil)
		var problems *folder.Error
		if !errors.As(err, &problems) || len(problems.Problems) != 1 ||
			!strings.HasPrefix(problems.Problems[0], "dir/bad.yaml: ") || !strings.Contains(problems.Problems[0], test.want) {
			t.Errorf("%q: error %v, want dir/bad.yaml: …%s", test.text, err, test.want)
		}
	}
}

func TestAssemble_ReportsEveryInvalidFile(t *testing.T) {
	_, err := folder.Assemble(tree(
		"one.yaml", "workflow: {}\n",
		"two.json", `{"type":"workflow"}`,
		"three.yaml", "type: workflow\nid: three\nworkflow: {}\n",
	), nil)
	var problems *folder.Error
	if !errors.As(err, &problems) || len(problems.Problems) != 2 ||
		!strings.HasPrefix(problems.Problems[0], "one.yaml: ") || !strings.HasPrefix(problems.Problems[1], "two.json: ") {
		t.Fatalf("error = %v", err)
	}
}

func TestAssemble_SeparatesTypesSharingAnID(t *testing.T) {
	definitions := assembled(t, tree(
		"build.yaml", "type: workflow\nid: build\nworkflow: {}\n",
		"build-trigger.yaml", "type: trigger\nid: build\ndefinition: {path: /api/v1/hooks/build}\n",
	))
	if len(definitions) != 2 || definitions[0].Type != "trigger" || definitions[1].Type != "workflow" {
		t.Fatalf("definitions = %+v", definitions)
	}
}

func TestAssets_KeysArePathsBelowTheAssetsDirectory(t *testing.T) {
	assets := folder.Assets(tree(
		"assets/intent-delivery/v2/skills/x/SKILL.md", "skill",
		"assets/.DS_Store", "finder",
		"assets/skills/.cache/entry", "cache",
		"assets", "a file, not the directory",
		"jobs/assets/tool", "not top-level",
		"workflow.yaml", "type: workflow\n",
	))
	if want := map[string][]byte{"intent-delivery/v2/skills/x/SKILL.md": []byte("skill")}; !reflect.DeepEqual(assets, want) {
		t.Fatalf("assets = %v", assets)
	}
}

func TestUnwrap_FindsTheFolderInsideAnArchive(t *testing.T) {
	keys := func(files map[string][]byte) []string {
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}
	for _, test := range []struct {
		name  string
		files map[string][]byte
		want  []string
	}{
		{"root", tree("workflow.yaml", "", "assets/a.md", ""), []string{"assets/a.md", "workflow.yaml"}},
		{"single directory", tree("project/workflow.yaml", "", "project/assets/a.md", "", "__MACOSX/project/._workflow.yaml", "", ".DS_Store", ""), []string{"assets/a.md", "workflow.yaml"}},
		{"file beside the directory", tree("project/workflow.yaml", "", "README.md", ""), []string{"README.md", "project/workflow.yaml"}},
		{"two directories", tree("one/a.yaml", "", "two/b.yaml", ""), []string{"one/a.yaml", "two/b.yaml"}},
		{"assets only", tree("assets/a.md", "", "assets/b.md", ""), []string{"assets/a.md", "assets/b.md"}},
		{"empty", tree(), []string{}},
	} {
		if got := keys(folder.Unwrap(test.files)); !slices.Equal(got, test.want) {
			t.Errorf("%s: unwrapped %v, want %v", test.name, got, test.want)
		}
	}
}

func TestAssemble_ReadsPromptFilesRelativeToTheirFragment(t *testing.T) {
	files := tree(
		"workflows/build/workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nprompts:\n  plan: {file: prompts/plan.md}\n  short: Be brief.\n",
		"workflows/build/jobs/check.yaml", "type: workflow\nid: build\nprompts:\n  shared: {file: ../../../shared/rules.md}\n",
		"workflows/build/prompts/plan.md", "# Plan\nWrite the plan.\n",
		"shared/rules.md", "Rules.",
	)
	definitions := assembled(t, files)
	var prompts map[string]string
	if err := json.Unmarshal(definitions[0].Prompts, &prompts); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"plan": "# Plan\nWrite the plan.\n", "short": "Be brief.", "shared": "Rules."}
	if !reflect.DeepEqual(prompts, want) {
		t.Fatalf("prompts = %v", prompts)
	}
	for _, test := range []struct{ reference, problem string }{
		{"{file: absent.md}", `file "absent.md" does not exist`},
		{"{file: ../outside.md}", "not a path inside the folder"},
		{"{file: /etc/passwd}", "not a path inside the folder"},
		{"{file: other.yaml}", "a definition file"},
		{"{file: assets/skill.md}", "an asset"},
		{"{path: plan.md}", "must be text or {file: path}"},
	} {
		files := tree("build.yaml", "type: workflow\nid: build\nworkflow: {}\nprompts:\n  plan: "+test.reference+"\n", "other.yaml", "type: workflow\nid: other\nworkflow: {}\n", "assets/skill.md", "x")
		_, err := folder.Assemble(files, folder.MapReader(files))
		if err == nil || !strings.Contains(err.Error(), test.problem) {
			t.Errorf("%s: error = %v, want %q", test.reference, err, test.problem)
		}
	}
}

func TestReadProject_MergesTheProjectFragments(t *testing.T) {
	files := tree(
		"project.yaml", "type: project\ncontext: [{prompt: vocabulary}]\nprompts:\n  vocabulary: {file: prompts/vocabulary.md}\n",
		// The type prompts reads as project.
		"more/prompts.yaml", "type: prompts\ncontext: Answer in French.\nprompts:\n  tone: Be brief.\n",
		"prompts/vocabulary.md", "Say knowledge base.",
	)
	project, err := folder.ReadProject(files, folder.MapReader(files))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"vocabulary": "Say knowledge base.", "tone": "Be brief."}; !reflect.DeepEqual(project.Prompts, want) {
		t.Fatalf("prompts = %v", project.Prompts)
	}
	if string(project.Context) != `["Answer in French.",{"prompt":"vocabulary"}]` {
		t.Fatalf("context = %s", project.Context)
	}
	if definitions := assembled(t, files); len(definitions) != 0 {
		t.Fatalf("a project file assembled as a definition: %v", definitions)
	}
	files["again.yaml"] = []byte("type: project\nprompts:\n  tone: Be thorough.\n")
	if _, err := folder.ReadProject(files, folder.MapReader(files)); err == nil || !strings.Contains(err.Error(), `prompt "tone" is declared in again.yaml and more/prompts.yaml`) {
		t.Fatalf("duplicate prompt: %v", err)
	}
	none, err := folder.ReadProject(tree("build.yaml", "type: workflow\nid: build\nworkflow: {}\n"), nil)
	if err != nil || none.Context != nil || len(none.Prompts) != 0 {
		t.Fatalf("a folder without project files: %+v, %v", none, err)
	}
}

func TestReadProjectWithoutReaderResolvesFilesOrReportsMissing(t *testing.T) {
	files := tree("project.yaml", "type: project\nprompts: {rules: {file: rules.md}}\n", "rules.md", "Be brief.")
	project, err := folder.ReadProject(files, nil)
	if err != nil || project.Prompts["rules"] != "Be brief." {
		t.Fatalf("project: %+v, %v", project, err)
	}
	delete(files, "rules.md")
	if _, err := folder.ReadProject(files, nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing prompt file: %v", err)
	}
}

// Element declarations keep the order the project file gives their
// counters, sections and entries, through reading and writing.
func TestReadProject_ElementDeclarationsKeepTheirOrder(t *testing.T) {
	project := []byte(`type: project
elements:
  intent:
    counters:
      review-findings: {title: Review findings, mode: sum}
      coverage: {title: Coverage, mode: last, unit: "%"}
    sections:
      merge-requests: {title: Merge requests}
      acceptance: {title: Acceptance}
      links: {title: Links}
    entries:
      recette-client: {title: Recette client, section: acceptance, state: open, who: person}
      guide: {title: Delivery guide, link: "https://wiki.example/delivery"}
`)
	read, err := folder.ReadProject(map[string][]byte{"project.yaml": project}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := definitions.ElementDeclaration{
		Counters: []definitions.CounterDeclaration{{Key: "review-findings", Title: "Review findings", Mode: "sum"}, {Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%"}},
		Sections: []definitions.SectionDeclaration{{Key: "merge-requests", Title: "Merge requests"}, {Key: "acceptance", Title: "Acceptance"}, {Key: "links", Title: "Links"}},
		Entries: []definitions.EntryDeclaration{
			{Key: "recette-client", Title: "Recette client", Section: "acceptance", State: "open", Who: "person"},
			{Key: "guide", Title: "Delivery guide", Link: "https://wiki.example/delivery"},
		},
	}
	if !reflect.DeepEqual(read.Elements["intent"], want) {
		t.Fatalf("read %+v, want %+v", read.Elements["intent"], want)
	}
	written, err := folder.ProjectDocuments(nil, nil, read.Elements)
	if err != nil {
		t.Fatal(err)
	}
	again, err := folder.ReadProject(written, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Elements, read.Elements) {
		t.Fatalf("written %s read back as %+v", written[folder.ProjectFile], again.Elements)
	}
	for _, invalid := range []string{
		"type: project\nelements: [intent]\n",
		"type: project\nelements:\n  intent:\n    tiles: {}\n",
		"type: project\nelements:\n  intent:\n    sections:\n      a: {title: A, colour: red}\n",
		"type: project\nelements:\n  intent:\n    entries:\n      a: {title: A, owner: lea}\n",
	} {
		if _, err := folder.ReadProject(map[string][]byte{"project.yaml": []byte(invalid)}, nil); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	twice := map[string][]byte{"a/project.yaml": project, "b/project.yaml": project}
	if _, err := folder.ReadProject(twice, nil); err == nil || !strings.Contains(err.Error(), `element type "intent" is declared in a/project.yaml and b/project.yaml`) {
		t.Fatalf("an element type declared twice: %v", err)
	}
}
