package folder_test

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
)

// tree builds an in-memory folder from paths and texts.
func tree(entries ...string) map[string][]byte {
	files := map[string][]byte{}
	for index := 0; index < len(entries); index += 2 {
		files[entries[index]] = []byte(entries[index+1])
	}
	return files
}

// read returns the objects the files of a folder declare.
func read(files map[string][]byte, partial bool) (map[string]folder.Object, error) {
	declared, err := documents.Read(files)
	if err != nil {
		return nil, err
	}
	return folder.Read(declared, documents.MapReader(files), partial)
}

func mustRead(t *testing.T, files map[string][]byte) map[string]folder.Object {
	t.Helper()
	objects, err := read(files, false)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return objects
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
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

func TestRead_MergesDocumentsInPathOrder(t *testing.T) {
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
	objects := mustRead(t, files)
	if len(objects) != 2 {
		t.Fatalf("objects = %+v", objects)
	}
	build := objects["workflows/build"]
	if want := []string{"build/jobs/compile.yaml", "build/jobs/test.yaml", "build/steps.yaml", "build/workflow.yaml"}; !slices.Equal(build.Places, want) {
		t.Fatalf("places = %v, want %v", build.Places, want)
	}
	sameJSON(t, build.Value, `{
		"image": "golang",
		"env": {"GOFLAGS": "-mod=readonly", "CGO_ENABLED": "0"},
		"triggers": [{"endpoint": "source", "trigger": "tag"}, {"endpoint": "source", "trigger": "push"}],
		"steps": [{"name": "test", "jobs": ["test"]}, {"name": "compile", "jobs": ["compile"]}],
		"jobs": {
			"compile": {"commands": [{"run": "go build ./..."}]},
			"test": {"commands": [{"run": "go test ./..."}]}
		},
		"prompts": {"review": "Read the change"}
	}`)
	sameJSON(t, objects["triggers/source"].Value, `{"path":"/api/v1/hooks/source"}`)
}

func TestRead_OneFileHoldsDocumentsOfAnyType(t *testing.T) {
	objects := mustRead(t, tree("project.yaml", `type: parameters
parameters: {region: eu}
---
type: workflow
id: build
workflow: {image: golang}
---
type: workflow
id: build
jobs: {compile: {}}
---
type: variables
variables: {channel: "#builds"}
---
# A document without content is skipped.
`))
	if got := slices.Sorted(maps.Keys(objects)); !slices.Equal(got, []string{"variables/channel", "workflows/build"}) {
		t.Fatalf("objects = %v", got)
	}
	if got := objects["workflows/build"].Places; !slices.Equal(got, []string{"project.yaml:4", "project.yaml:8"}) {
		t.Fatalf("places = %v", got)
	}
	sameJSON(t, objects["workflows/build"].Value, `{"image":"golang","jobs":{"compile":{}}}`)
}

func TestRead_KeepsTheDigitsOfNumbers(t *testing.T) {
	objects := mustRead(t, tree(
		"json.json", `{"type":"workflow","id":"json","workflow":{"priority":12345678901234567890},"steps":[],"jobs":{}}`,
		"yaml.yaml", "type: workflow\nid: yaml\nworkflow: {priority: 12345678901234567890}\nsteps: []\njobs: {}\n",
	))
	for _, at := range []string{"workflows/json", "workflows/yaml"} {
		if got := string(objects[at].Value); got != `{"jobs":{},"priority":12345678901234567890,"steps":[]}` {
			t.Errorf("%s = %s", at, got)
		}
	}
}

func TestRead_PartialDocuments(t *testing.T) {
	files := tree(
		"a.yaml", "type: workflow\nid: build\njobs: {compile: {image: golang}}\nprompts: {old: null}\n",
		"b.yaml", "type: trigger\nid: source\n",
		"c.yaml", "type: project\nprompts: {tone: null}\nelements: {intent: null}\n",
	)
	if _, err := read(files, false); err == nil {
		t.Fatal("incomplete documents were read as complete ones")
	}
	objects, err := read(files, true)
	if err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{"workflows/build": `{"jobs":{"compile":{"image":"golang"}},"prompts":{"old":null}}`, "triggers/source": `{}`, "prompts/tone": `null`, "elements/intent": `null`} {
		if got := string(objects[at].Value); got != want {
			t.Errorf("%s = %s, want %s", at, got, want)
		}
	}
}

func TestRead_IgnoresOtherFiles(t *testing.T) {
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
	objects := mustRead(t, files)
	if len(objects) != 1 || !slices.Equal(objects["workflows/build"].Places, []string{"build/WORKFLOW.YAML"}) {
		t.Fatalf("objects = %+v", objects)
	}
	if objects := mustRead(t, tree("README.md", "text")); len(objects) != 0 {
		t.Fatalf("folder without documents: %v", objects)
	}
}

func TestRead_NamesBothFilesOfAConflict(t *testing.T) {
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
		), `workflow "biuld": no document declares its workflow object (jobs/a.yaml, jobs/b.yaml)`},
		{"missing definition object", tree(
			"source.yaml", "type: trigger\nid: source\n",
		), `trigger "source": no document declares its definition object (source.yaml)`},
		{"variable", tree(
			"a.yaml", "type: variables\nvariables: {x: one}\n",
			"b.yaml", "type: variables\nvariables: {x: two}\n",
		), "b.yaml: variables/x is also declared in a.yaml"},
		{"project prompt", tree(
			"a.yaml", "type: project\nprompts: {tone: one}\n",
			"b.yaml", "type: project\nprompts: {tone: two}\n",
		), "b.yaml: prompts/tone is also declared in a.yaml"},
	} {
		t.Run(test.name, func(t *testing.T) {
			objects, err := read(test.files, false)
			var problems *documents.Error
			if !errors.As(err, &problems) || !slices.Contains(problems.Problems, test.want) {
				t.Fatalf("read = %v, %v; want problem %q", objects, err, test.want)
			}
		})
	}
}

func TestRead_NamesEachInvalidFile(t *testing.T) {
	for _, test := range []struct{ text, want string }{
		{"workflow: {}\nsteps: []\n", "type must be one of workflow, trigger"},
		{"type: workflow\nworkflow: {}\n", "a workflow states its id"},
		{"type: workflow\nid: \"\"\nworkflow: {}\n", "a workflow states its id"},
		{"type: hook\nid: build\n", `got "hook"`},
		{"[1, 2]", "must be an object stating its type"},
		{"# nothing\n", "holds no document"},
		{"type: workflow\nid: build\nworkflow: {}\nstpes: []\n", `unknown field "stpes" in a workflow document`},
		{"type: trigger\nid: source\ndefinition: {}\nsteps: []\n", `unknown field "steps" in a trigger document`},
		{"type: workflow\nid: build\nworkflow: {steps: []}\n", "belong at the document root"},
		{"type: workflow\nid: build\nworkflow: {}\nsteps: {}\n", "steps must be a list"},
		{"type: workflow\nid: build\nworkflow: {}\nsteps:\n", "steps must be a list"},
		{"type: workflow\nid: build\nworkflow: []\n", "workflow must be an object"},
		{"type: workflow\nid: build\nworkflow: {}\njobs: []\n", "jobs must be an object"},
		{"type: trigger\nid: source\ndefinition: null\n", "definition must be an object"},
		{"type: workflow\nid: build\nworkflow: &settings {}\njobs: {a: *settings}\n", "aliases are not supported"},
		{"type: variables\nid: x\nvariables: {x: one}\n", `unknown field "id" in a variables document`},
		{"type: variables\nvariables: [x]\n", "variables must be an object"},
		{"type: project\nprompts: {tone: null}\n", `prompt "tone" must be text`},
		{"type: workflow\nid: build\nworkflow: {description: \"" + strings.Repeat("x", folder.MaxFileBytes) + "\"}\n", "holds at most 1048576 bytes"},
	} {
		_, err := read(tree("good.yaml", "type: workflow\nid: good\nworkflow: {}\n", "dir/bad.yaml", test.text), false)
		var problems *documents.Error
		if !errors.As(err, &problems) || len(problems.Problems) != 1 ||
			!strings.HasPrefix(problems.Problems[0], "dir/bad.yaml: ") || !strings.Contains(problems.Problems[0], test.want) {
			t.Errorf("%q: error %v, want dir/bad.yaml: …%s", test.text, err, test.want)
		}
	}
}

func TestRead_ReportsEveryInvalidFile(t *testing.T) {
	_, err := read(tree(
		"one.yaml", "type: workflow\nworkflow: {}\n",
		"two.json", `{"type":"workflow"}`,
		"three.yaml", "type: workflow\nid: three\nworkflow: {}\n",
	), false)
	var problems *documents.Error
	if !errors.As(err, &problems) || len(problems.Problems) != 2 ||
		!strings.HasPrefix(problems.Problems[0], "one.yaml: ") || !strings.HasPrefix(problems.Problems[1], "two.json: ") {
		t.Fatalf("error = %v", err)
	}
}

func TestRead_SeparatesTypesSharingAnID(t *testing.T) {
	objects := mustRead(t, tree(
		"build.yaml", "type: workflow\nid: build\nworkflow: {}\n",
		"build-trigger.yaml", "type: trigger\nid: build\ndefinition: {path: /api/v1/hooks/build}\n",
	))
	if len(objects) != 2 || objects["workflows/build"].Value == nil || objects["triggers/build"].Value == nil {
		t.Fatalf("objects = %+v", objects)
	}
}

func TestRead_PromptFilesRelativeToTheirDocument(t *testing.T) {
	files := tree(
		"workflows/build/workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nprompts:\n  plan: {file: prompts/plan.md}\n  short: Be brief.\n",
		"workflows/build/jobs/check.yaml", "type: workflow\nid: build\nprompts:\n  shared: {file: ../../../shared/rules.md}\n",
		"workflows/build/prompts/plan.md", "# Plan\nWrite the plan.\n",
		"shared/rules.md", "Rules.",
	)
	var build struct{ Prompts map[string]string }
	if err := json.Unmarshal(mustRead(t, files)["workflows/build"].Value, &build); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"plan": "# Plan\nWrite the plan.\n", "short": "Be brief.", "shared": "Rules."}
	if !reflect.DeepEqual(build.Prompts, want) {
		t.Fatalf("prompts = %v", build.Prompts)
	}
	for _, test := range []struct{ reference, problem string }{
		{"{file: absent.md}", `file "absent.md" does not exist`},
		{"{file: ../outside.md}", "not a path inside the folder"},
		{"{file: /etc/passwd}", "not a path inside the folder"},
		{"{file: other.yaml}", "a file of documents"},
		{"{file: assets/skill.md}", "an asset"},
		{"{path: plan.md}", "must be text or {file: path}"},
	} {
		files := tree("build.yaml", "type: workflow\nid: build\nworkflow: {}\nprompts:\n  plan: "+test.reference+"\n", "other.yaml", "type: workflow\nid: other\nworkflow: {}\n", "assets/skill.md", "x")
		_, err := read(files, false)
		if err == nil || !strings.Contains(err.Error(), test.problem) {
			t.Errorf("%s: error = %v, want %q", test.reference, err, test.problem)
		}
	}
}

func TestRead_ConcatenatesTheContexts(t *testing.T) {
	objects := mustRead(t, tree(
		"project.yaml", "type: project\ncontext: [{prompt: vocabulary}]\nprompts:\n  vocabulary: {file: prompts/vocabulary.md}\n",
		"more/project.yaml", "type: project\ncontext: Answer in French.\n",
		"prompts/vocabulary.md", "Say knowledge base.",
	))
	if got := objects["context"]; string(got.Value) != `["Answer in French.",{"prompt":"vocabulary"}]` || !slices.Equal(got.Places, []string{"more/project.yaml", "project.yaml"}) {
		t.Fatalf("context = %s %v", got.Value, got.Places)
	}
	if got := string(objects["prompts/vocabulary"].Value); got != `"Say knowledge base."` {
		t.Fatalf("prompt = %s", got)
	}
}

// Element declarations keep the order the document gives their counters,
// sections and entries, through reading and writing.
func TestRead_ElementDeclarationsKeepTheirOrder(t *testing.T) {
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
	declaration := func(files map[string][]byte) definitions.ElementDeclaration {
		t.Helper()
		read, err := folder.ReadElement("intent", mustRead(t, files)["elements/intent"].Value)
		if err != nil {
			t.Fatal(err)
		}
		return read
	}
	got := declaration(map[string][]byte{"project.yaml": project})
	want := definitions.ElementDeclaration{
		Counters: []definitions.CounterDeclaration{{Key: "review-findings", Title: "Review findings", Mode: "sum"}, {Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%"}},
		Sections: []definitions.SectionDeclaration{{Key: "merge-requests", Title: "Merge requests"}, {Key: "acceptance", Title: "Acceptance"}, {Key: "links", Title: "Links"}},
		Entries: []definitions.EntryDeclaration{
			{Key: "recette-client", Title: "Recette client", Section: "acceptance", State: "open", Who: "person"},
			{Key: "guide", Title: "Delivery guide", Link: "https://wiki.example/delivery"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("read %+v, want %+v", got, want)
	}
	written, err := folder.ProjectDocuments(nil, nil, map[string]definitions.ElementDeclaration{"intent": got})
	if err != nil {
		t.Fatal(err)
	}
	if again := declaration(written); !reflect.DeepEqual(again, want) || strings.ReplaceAll(string(written[folder.ProjectFile]), "'", `"`) != string(project) {
		t.Fatalf("written %s read back as %+v", written[folder.ProjectFile], again)
	}
	for _, invalid := range []string{
		"type: project\nelements: [intent]\n",
		"type: project\nelements:\n  intent:\n    tiles: {}\n",
		"type: project\nelements:\n  intent:\n    sections:\n      a: {title: A, TITLE: B}\n",
		"type: project\nelements:\n  intent:\n    sections:\n      a: {title: A, colour: red}\n",
		"type: project\nelements:\n  intent:\n    sections:\n      a: {title: A, key: b}\n",
		"type: project\nelements:\n  intent:\n    entries:\n      a: {title: A, owner: lea}\n",
	} {
		if _, err := read(map[string][]byte{"project.yaml": []byte(invalid)}, false); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	twice := map[string][]byte{"a/project.yaml": project, "b/project.yaml": project}
	if _, err := read(twice, false); err == nil || !strings.Contains(err.Error(), "b/project.yaml: elements/intent is also declared in a/project.yaml") {
		t.Fatalf("an element type declared twice: %v", err)
	}
}
