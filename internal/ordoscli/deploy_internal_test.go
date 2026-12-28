//go:build integration

package ordoscli

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

// writeFolder creates a definitions folder from slash-separated paths and texts.
func writeFolder(t *testing.T, entries ...string) string {
	t.Helper()
	root := t.TempDir()
	for index := 0; index < len(entries); index += 2 {
		name := filepath.Join(root, filepath.FromSlash(entries[index]))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(entries[index+1]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func demoFolder(t *testing.T) string {
	t.Helper()
	return writeFolder(t,
		"build/workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile, jobs: [compile]}]\n",
		"build/jobs.yaml", "type: workflow\nid: build\njobs: {compile: {image: golang, commands: [{run: make}]}}\n",
		"source.json", `{"type":"trigger","id":"source","definition":{"path":"/api/v1/hooks/source"}}`,
		"assets/skills/SKILL.md", "# Skill\n",
		"assets/notes.txt", "new notes\n",
		"assets/.DS_Store", "finder",
		"README.md", "# Project\n",
		"build.sh", "#!/bin/sh\n",
		".git/config.json", "not a fragment",
	)
}

const (
	currentVersion = `{"items":[{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{}}],"next":""}`
	newDraft       = `{"id":"draft-1","etag":"2","revision":2,"name":"project","baseVersion":4,"definitions":{"workflows":{"old":{"steps":[]}},"triggers":{"source":{"path":"/api/v1/hooks/source"}}}}`
	savedDraft     = `{"id":"draft-1","etag":"3","revision":3,"definitions":{"workflows":{},"triggers":{}}}`
)

// draftAssets lists assets/skills/SKILL.md with its current content, and an
// asset the folder no longer holds.
func draftAssets(t *testing.T) string {
	t.Helper()
	etag, err := objects.ContentETag(strings.NewReader("# Skill\n"))
	if err != nil {
		t.Fatal(err)
	}
	return `{"items":[{"key":"skills/SKILL.md","etag":"` + etag + `"},{"key":"stale.txt","etag":"0000"}],"prefixes":[]}`
}

func TestDeploy_SynchronizesTheDraftWithTheFolder(t *testing.T) {
	folder := demoFolder(t)
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusOK, body: savedDraft},
		{status: http.StatusOK, body: draftAssets(t)},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusNoContent},
		{status: http.StatusOK, body: `{"roleChanges":[]}`},
		{status: http.StatusOK, body: publishedVersion},
	}, "deploy", folder, "--replace", "--publish")
	if err != nil {
		t.Fatal(err)
	}
	notes := base64.RawURLEncoding.EncodeToString([]byte("notes.txt"))
	stale := base64.RawURLEncoding.EncodeToString([]byte("stale.txt"))
	want := []string{
		"POST /api/v1/definitions/drafts",
		"PUT /api/v1/definitions/drafts/draft-1",
		"GET /api/v1/definitions/drafts/draft-1/assets/objects?pageSize=1000",
		"PUT /api/v1/definitions/drafts/draft-1/assets/objects/" + notes + "?mode=420",
		"DELETE /api/v1/definitions/drafts/draft-1/assets/objects/" + stale,
		"POST /api/v1/definitions/drafts/draft-1:validate",
		"POST /api/v1/definitions/drafts/draft-1:publish?etag=3",
	}
	if calls := calls(transport); !slices.Equal(calls, want) {
		t.Fatalf("requests = %q, want %q", calls, want)
	}
	var saved struct {
		ETag        string `json:"etag"`
		Definitions struct {
			Workflows map[string]json.RawMessage `json:"workflows"`
			Triggers  map[string]json.RawMessage `json:"triggers"`
		} `json:"definitions"`
	}
	if want := `{"name":"` + filepath.Base(folder) + `"}`; transport.bodies[0] != want {
		t.Fatalf("creation body = %s, want %s", transport.bodies[0], want)
	}
	if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ETag != "2" || saved.Definitions.Workflows["build"] == nil || len(saved.Definitions.Workflows) != 1 || len(saved.Definitions.Triggers) != 1 {
		t.Fatalf("saved draft = %s", transport.bodies[1])
	}
	if transport.bodies[3] != "new notes\n" {
		t.Fatalf("sent asset = %q", transport.bodies[3])
	}
	for _, line := range []string{`draft draft-1 "project" created from version 4`, "workflow  build            created", "workflow  old              removed", "trigger   source           unchanged", "asset     notes.txt        sent", "asset     skills/SKILL.md  unchanged", "asset     stale.txt        removed", "draft draft-1 revision 3 checked and published as version 5"} {
		if !strings.Contains(output, line) {
			t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func TestDeploy_PublishesWithMetadata(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusOK, body: savedDraft},
		{status: http.StatusOK, body: draftAssets(t)},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusOK, body: `{"roleChanges":[]}`},
		{status: http.StatusOK, body: publishedVersion},
	}, "deploy", demoFolder(t), "--publish", "--meta", "ticket=FAC-12", "--meta", "git.commit=0123abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 6 || transport.requests[5].URL.RequestURI() != "/api/v1/definitions/drafts/draft-1:publish?etag=3" {
		t.Fatalf("requests = %q", calls(transport))
	}
	if want := `{"metadata":{"git.commit":"0123abc","ticket":"FAC-12"}}`; transport.bodies[5] != want {
		t.Fatalf("publication body = %s, want %s", transport.bodies[5], want)
	}
}

func TestDeploy_WithoutPublishStopsAfterTheCheck(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusOK, body: savedDraft},
		{status: http.StatusOK, body: draftAssets(t)},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusOK, body: `{"roleChanges":[]}`},
	}, "deploy", demoFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	calls := calls(transport)
	if len(calls) != 5 || !strings.HasSuffix(calls[4], ":validate") {
		t.Fatalf("requests = %q", calls)
	}
	if !strings.Contains(output, "draft draft-1 revision 3 checked, not published") || strings.Contains(output, "stale.txt") {
		t.Fatalf("output = %s", output)
	}
}

func TestDeploy_CreatesItsOwnDraftFromAVersion(t *testing.T) {
	created := `{"id":"draft-9","etag":"1","revision":1,"name":"nightly","baseVersion":2,"definitions":{"workflows":{},"triggers":{}}}`
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: created},
		{status: http.StatusOK, body: savedDraft},
		{status: http.StatusOK, body: draftAssets(t)},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusOK, body: `{"roleChanges":[]}`},
	}, "deploy", demoFolder(t), "--from", "2", "--name", "nightly")
	if err != nil {
		t.Fatal(err)
	}
	calls := calls(transport)
	if calls[0] != "POST /api/v1/definitions/drafts" || slices.ContainsFunc(calls, func(call string) bool {
		return strings.Contains(call, ":restore") || call == "GET /api/v1/definitions/drafts"
	}) {
		t.Fatalf("requests = %q", calls)
	}
	if want := `{"name":"nightly","from":2}`; transport.bodies[0] != want {
		t.Fatalf("creation body = %s, want %s", transport.bodies[0], want)
	}
	if !strings.Contains(output, `draft draft-9 "nightly" created from version 2`) {
		t.Fatalf("output = %s", output)
	}
}

func TestDeploy_DryRunReadsOnly(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: currentVersion},
		{status: http.StatusOK, body: `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{"build":{"steps":[]}},"triggers":{}}`},
		{status: http.StatusOK, body: draftAssets(t)},
	}, "deploy", demoFolder(t), "--dry-run", "--replace")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls(transport) {
		if !strings.HasPrefix(call, "GET ") {
			t.Fatalf("dry run sent %s", call)
		}
	}
	for _, line := range []string{"workflow  build            updated", "trigger   source           created", "asset     notes.txt        sent", "asset     skills/SKILL.md  unchanged", "asset     stale.txt        removed", "dry run from version 4: nothing was changed"} {
		if !strings.Contains(output, line) {
			t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func TestDeploy_LocalProblemsContactNoServer(t *testing.T) {
	conflicting := writeFolder(t,
		"a.yaml", "type: workflow\nid: build\nworkflow: {image: golang}\n",
		"b.yaml", "type: workflow\nid: build\nworkflow: {image: alpine}\n",
	)
	linked := writeFolder(t, "workflow.yaml", "type: workflow\nid: build\nworkflow: {}\n")
	if err := os.Symlink(filepath.Join(linked, "workflow.yaml"), filepath.Join(linked, "copy.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"deploy", conflicting}, "b.yaml: workflow.image is also declared in a.yaml"},
		{[]string{"deploy", linked}, "not links or devices"},
		{[]string{"deploy", filepath.Join(linked, "workflow.yaml"), "--replace"}, "deploy requires a directory"},
		{[]string{"deploy", writeFolder(t, "x.yaml", "workflow: {}\n")}, "x.yaml: a definition file must state type and id"},
		{[]string{"deploy", conflicting, "--output", t.TempDir()}, "--output applies only to --dry-run"},
		{[]string{"deploy", conflicting, "--dry-run", "--output", t.TempDir(), "--replace"}, "--replace and --from do not apply"},
		{[]string{"deploy", demoFolder(t), "--dry-run", "--publish"}, "--publish does not apply"},
		{[]string{"deploy", demoFolder(t), "--from", "-1"}, "--from takes a version number"},
		{[]string{"deploy", demoFolder(t), "--publish", "--meta", "Ticket=FAC-12"}, "field metadata: want keys"},
		{[]string{"deploy", demoFolder(t), "--meta", "ticket=FAC-12"}, "they require --publish"},
		{[]string{"deploy", demoFolder(t), "--version-name", "Cypress 15"}, "they require --publish"},
		{[]string{"deploy", demoFolder(t), "--publish", "--version-name", " padded"}, "--version-name: field name"},
		{[]string{"deploy", writeFolder(t, "w.yaml", "type: workflow\nid: build\nworkflow: {assets: demo/v1}\n")}, "assets"},
	} {
		transport, _, err := callOrdos(t, nil, test.args...)
		if err == nil || !strings.Contains(err.Error(), test.want) || len(transport.requests) != 0 {
			t.Errorf("%v: error %v, %d requests; want %q", test.args, err, len(transport.requests), test.want)
		}
	}
}

func TestDeploy_DryRunWritesTheAssembledDefinitions(t *testing.T) {
	output := filepath.Join(t.TempDir(), "assembled")
	transport, shown, err := callOrdos(t, nil, "deploy", demoFolder(t), "--dry-run", "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 0 {
		t.Fatalf("dry run sent %d requests", len(transport.requests))
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"trigger.source.json", "workflow.build.json"}) {
		t.Fatalf("written files = %v", names)
	}
	data, err := os.ReadFile(filepath.Join(output, "workflow.build.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"type":"workflow","id":"build","workflow":{},
		"steps":[{"name":"compile","jobs":["compile"]}],
		"jobs":{"compile":{"image":"golang","commands":[{"run":"make"}]}}}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("workflow.build.json = %s", data)
	}
	for _, line := range []string{"workflow  build   build/jobs.yaml, build/workflow.yaml", "skills/SKILL.md  8"} {
		if !strings.Contains(shown, line) {
			t.Errorf("output lacks %q:\n%s", line, shown)
		}
	}
	// The written files are complete definitions that definitions sync accepts.
	transport, _, err = callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", output)
	if err != nil || len(transport.requests) != 2 {
		t.Fatalf("sync of the dry-run output: %v", err)
	}
	if _, _, err := callOrdos(t, nil, "deploy", demoFolder(t), "--dry-run", "--output", output); err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Fatalf("dry run over existing output: %v", err)
	}
}

func TestDeploy_ExampleFolderAssembles(t *testing.T) {
	output := filepath.Join(t.TempDir(), "assembled")
	_, shown, err := callOrdos(t, nil, "deploy", "../../examples/definitions", "--dry-run", "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(output, "workflow.review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var review struct {
		Workflow struct {
			Description string `json:"description"`
		} `json:"workflow"`
		Steps []json.RawMessage          `json:"steps"`
		Jobs  map[string]json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(data, &review); err != nil {
		t.Fatal(err)
	}
	if review.Workflow.Description == "" || len(review.Steps) != 1 || review.Jobs["review"] == nil {
		t.Fatalf("example workflow = %s", data)
	}
	for _, want := range []string{"review/jobs.yaml, review/workflow.yaml", "trigger   demo-source", "skills/review/SKILL.md"} {
		if !strings.Contains(shown, want) {
			t.Errorf("output lacks %q:\n%s", want, shown)
		}
	}
	if _, err := os.Stat(filepath.Join(output, "trigger.demo-source.json")); err != nil {
		t.Fatal(err)
	}
}

func TestDeploy_DryRunRejectsOversizedOutputBeforeWriting(t *testing.T) {
	root := writeFolder(t,
		"small.json", `{"type":"trigger","id":"small","definition":{}}`,
		"workflow.json", `{"type":"workflow","id":"large","workflow":{},"prompts":{"first":"`+strings.Repeat("a", 600000)+`"}}`,
		"prompts.json", `{"type":"workflow","id":"large","prompts":{"second":"`+strings.Repeat("b", 600000)+`"}}`,
	)
	output := t.TempDir()
	transport, _, err := callOrdos(t, nil, "deploy", root, "--dry-run", "--output", output)
	if err == nil || !strings.Contains(err.Error(), "assembled output exceeds") {
		t.Fatalf("expected an export size error, got %v", err)
	}
	if len(transport.requests) != 0 {
		t.Fatal("dry run contacted the server")
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed export left files: %v, %v", entries, err)
	}
}

func TestDeploy_DryRunListsVariables(t *testing.T) {
	folder := writeFolder(t,
		"build/workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile, jobs: [compile]}]\njobs: {compile: {image: golang, commands: [{run: make}]}}\n",
		"variables.yaml", "type: variables\nvariables:\n  channel: '#builds'\n  region: eu\n",
	)
	_, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: currentVersion},
		{status: http.StatusOK, body: `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{},"triggers":{},"variables":{"channel":"#old","gone":"x"}}`},
		{status: http.StatusOK, body: `{"items":[],"prefixes":[]}`},
	}, "deploy", folder, "--dry-run", "--replace")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		rows[strings.Join(strings.Fields(line), " ")] = true
	}
	for _, row := range []string{"variable channel updated", "variable region created", "variable gone removed", "workflow build created"} {
		if !rows[row] {
			t.Errorf("output lacks %q:\n%s", row, output)
		}
	}
}

func TestDeploy_ExperimentsTravelWithTheirVariables(t *testing.T) {
	folder := writeFolder(t,
		"build/workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile, jobs: [compile]}]\njobs: {compile: {image: golang, commands: [{run: make}]}}\n",
		"variables.yaml", "type: variables\nexperiments:\n  depth: {short: 80, long: 20}\nvariables:\n  model:\n    experiment: depth\n    arms: {short: small, long: large}\n",
	)
	assembled := filepath.Join(t.TempDir(), "assembled")
	_, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: currentVersion},
		{status: http.StatusOK, body: `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{},"triggers":{},"variables":{"model":"small"},"experiments":{"depth":{"short":50,"long":50},"gone":{"a":1}}}`},
		{status: http.StatusOK, body: `{"items":[],"prefixes":[]}`},
	}, "deploy", folder, "--dry-run", "--replace")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		rows[strings.Join(strings.Fields(line), " ")] = true
	}
	for _, row := range []string{"variable model updated", "experiment depth updated", "experiment gone removed"} {
		if !rows[row] {
			t.Errorf("output lacks %q:\n%s", row, output)
		}
	}

	if _, _, err := callOrdos(t, nil, "deploy", folder, "--dry-run", "--output", assembled); err != nil {
		t.Fatal(err)
	}
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", assembled)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Definitions struct {
			Variables, Experiments json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
		t.Fatal(err)
	}
	if got, want := string(saved.Definitions.Experiments), `{"depth":{"long":20,"short":80}}`; got != want {
		t.Errorf("saved experiments = %s, want %s", got, want)
	}
	if got, want := string(saved.Definitions.Variables), `{"model":{"experiment":"depth","arms":{"long":"large","short":"small"}}}`; got != want {
		t.Errorf("saved variables = %s, want %s", got, want)
	}
}

func TestDeploy_ExecutableAssets(t *testing.T) {
	root := writeFolder(t, "assets/build.sh", "#!/bin/sh\necho build\n")
	name := filepath.Join(root, "assets", "build.sh")
	if err := os.Chmod(name, 0o755); err != nil {
		t.Fatal(err)
	}
	etag, err := objects.ContentETag(strings.NewReader("#!/bin/sh\necho build\n"))
	if err != nil {
		t.Fatal(err)
	}
	remote := map[string]objects.Object{"build.sh": {ETag: etag, Mode: 0o644}}
	plan, err := planAssets(map[string]string{"build.sh": name}, remote, false)
	if err != nil || !slices.Equal(plan.sent, []string{"build.sh"}) {
		t.Fatalf("permission change: plan=%+v, err=%v", plan, err)
	}
	remote["build.sh"] = objects.Object{ETag: etag, Mode: 0o755}
	plan, err = planAssets(map[string]string{"build.sh": name}, remote, false)
	if err != nil || !slices.Equal(plan.unchanged, []string{"build.sh"}) {
		t.Fatalf("unchanged executable: plan=%+v, err=%v", plan, err)
	}
	transport, _, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusOK, body: `{"items":[]}`},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusOK, body: `{"roleChanges":[]}`},
	}, "deploy", root)
	if err != nil {
		t.Fatal(err)
	}
	if got := transport.requests[2].URL.Query().Get("mode"); got != "493" {
		t.Fatalf("uploaded mode=%s, want 493 (0755)", got)
	}
}

func TestDeployChecksRolesAfterRebase(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusOK, body: savedDraft},
		{status: http.StatusOK, body: draftAssets(t)},
		{status: http.StatusOK, body: `{}`},
		{status: http.StatusOK, body: `{"id":"draft-1","revision":4,"etag":"4"}`},
		{status: http.StatusOK, body: `{"roleChanges":[{"principal":"wf:build","add":[{"role":"viewer"}],"remove":[]}]}`},
		{status: http.StatusOK, body: publishedVersion},
	}, "deploy", demoFolder(t), "--publish", "--rebase")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/definitions/drafts/draft-1:rebase",
		"POST /api/v1/definitions/drafts/draft-1:validate",
		"POST /api/v1/definitions/drafts/draft-1:publish?etag=4",
	}
	if got := calls(transport); len(got) != 7 || !slices.Equal(got[4:], want) || !strings.Contains(output, "wf:build: +viewer") || !strings.Contains(output, "revision 4 checked") {
		t.Fatalf("requests %v, output %q", got, output)
	}
}

func TestDeploy_WritesNestedWorkflowInOneFile(t *testing.T) {
	root := writeFolder(t, "workflow.yaml", "type: workflow\nid: team/build\nworkflow: {}\n")
	output := t.TempDir()
	if _, _, err := callOrdos(t, nil, "deploy", root, "--dry-run", "--output", output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(output, "workflow.team.build.json"))
	if err != nil || !strings.Contains(string(data), `"id": "team/build"`) {
		t.Fatalf("assembled workflow = %s, %v", data, err)
	}
}
