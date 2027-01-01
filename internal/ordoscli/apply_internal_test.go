//go:build integration

package ordoscli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// writeFolder creates a project folder from slash-separated paths and texts.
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
		".git/config.json", "not a document",
	)
}

const (
	currentVersion = `{"items":[{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{}}],"next":""}`
	versionFour    = `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{"old":{"steps":[]}},"triggers":{"source":{"path":"/api/v1/hooks/source"}}}`
	newDraft       = `{"id":"draft-1","etag":"2","revision":2,"name":"project","baseVersion":4,"definitions":{"workflows":{"old":{"steps":[]}},"triggers":{"source":{"path":"/api/v1/hooks/source"}}}}`
	savedDraft     = `{"id":"draft-1","etag":"3","revision":3,"name":"project","baseVersion":4,"definitions":{"workflows":{},"triggers":{}}}`
	noRoleChanges  = `{"roleChanges":[]}`
	noAssets       = `{"items":[],"prefixes":[]}`
)

// versionAssets lists assets/skills/SKILL.md with its current content, and an
// asset the folder does not hold.
func versionAssets(t *testing.T) string {
	t.Helper()
	etag, err := objects.ContentETag(strings.NewReader("# Skill\n"))
	if err != nil {
		t.Fatal(err)
	}
	return `{"items":[{"key":"skills/SKILL.md","etag":"` + etag + `"},{"key":"stale.txt","etag":"0000"}],"prefixes":[]}`
}

// shows fails unless output holds every line, its columns joined by one space.
func shows(t *testing.T, output string, lines ...string) {
	t.Helper()
	shown := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		shown[strings.Join(strings.Fields(line), " ")] = true
	}
	for _, line := range lines {
		if !shown[line] {
			t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func key64(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

func sentConfiguration(t *testing.T, body string) api.ConfigurationApply {
	t.Helper()
	var sent api.ConfigurationApply
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatal(err)
	}
	return sent
}

func TestApply_PublishesWhatTheFolderDeclares(t *testing.T) {
	folder := demoFolder(t)
	transport, output, err := callOrdos(t, slices.Concat(
		ok(currentVersion, versionFour, versionAssets(t), noRoleChanges),
		[]answer{{status: http.StatusCreated, body: newDraft}},
		ok(savedDraft, `{}`),
		[]answer{{status: http.StatusNoContent}},
		ok(publishedVersion),
	), "apply", folder, "--prune", "--meta", "ticket=FAC-12", "--meta", "git.commit=0123abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /api/v1/definitions/versions?limit=1",
		"GET /api/v1/definitions/versions/4",
		"GET /api/v1/definitions/versions/4/assets/objects?pageSize=1000",
		"POST /api/v1/definitions:validate",
		"POST /api/v1/definitions/drafts",
		"PUT /api/v1/definitions/drafts/draft-1",
		"PUT /api/v1/definitions/drafts/draft-1/assets/objects/" + key64("notes.txt") + "?mode=420",
		"DELETE /api/v1/definitions/drafts/draft-1/assets/objects/" + key64("stale.txt"),
		"POST /api/v1/definitions/drafts/draft-1:publish?etag=3",
	}
	if calls := calls(transport); !slices.Equal(calls, want) {
		t.Fatalf("requests = %q, want %q", calls, want)
	}
	var candidate api.DefinitionsCandidate
	if err := json.Unmarshal([]byte(transport.bodies[3]), &candidate); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(candidate.Resources, []string{"notes.txt", "skills/SKILL.md"}) || !slices.Equal(candidate.ChangedResources, []string{"notes.txt", "stale.txt"}) {
		t.Errorf("checked resources = %v, changed %v", candidate.Resources, candidate.ChangedResources)
	}
	if want := `{"name":"` + filepath.Base(folder) + `","from":4}`; transport.bodies[4] != want {
		t.Errorf("creation body = %s, want %s", transport.bodies[4], want)
	}
	var saved api.DraftContents
	if err := json.Unmarshal([]byte(transport.bodies[5]), &saved); err != nil {
		t.Fatal(err)
	}
	if _, held := saved.Definitions.Workflows["build"]; saved.ETag != "2" || !held || len(saved.Definitions.Workflows) != 1 || len(saved.Definitions.Triggers) != 1 {
		t.Errorf("saved draft = %s", transport.bodies[5])
	}
	if transport.requests[6].Header.Get("If-None-Match") != "*" || transport.requests[7].Header.Get("If-Match") != `"0000"` {
		t.Fatal("missing asset preconditions")
	}
	if transport.bodies[6] != "new notes\n" {
		t.Errorf("sent asset = %q", transport.bodies[6])
	}
	if want := `{"metadata":{"git.commit":"0123abc","ticket":"FAC-12"}}`; transport.bodies[8] != want {
		t.Errorf("publication body = %s, want %s", transport.bodies[8], want)
	}
	shows(t, output, "workflows/build created", "workflows/old removed", "resources/notes.txt created", "resources/stale.txt removed", "2 objects unchanged", "definitions published as version 5")
}

func TestApply_KeepsUndeclaredObjectsWithoutPrune(t *testing.T) {
	transport, output, err := callOrdos(t, ok(currentVersion, versionFour, versionAssets(t), noRoleChanges), "apply", demoFolder(t), "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if calls := calls(transport); len(calls) != 4 || calls[3] != "POST /api/v1/definitions:validate" {
		t.Fatalf("a dry run sent %q", calls)
	}
	shows(t, output, "workflows/build created", "resources/notes.txt created", "dry run: nothing was changed")
	if strings.Contains(output, "removed") {
		t.Fatalf("output = %s", output)
	}
}

func TestApply_PrunesUnderAPrefixAndIgnoresPaths(t *testing.T) {
	version := `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{"team/a":{"steps":[]},"team/b":{"steps":[]},"other":{"steps":[]}},"triggers":{},"variables":{"channel":"#old","gone":"x"}}`
	folder := writeFolder(t, "variables.yaml", "type: variables\nvariables: {channel: '#builds', region: eu}\n")
	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"only variables", []string{"--prune"}, []string{"variables/channel updated", "variables/region created", "variables/gone removed"}},
		{"prefix", []string{"--prune=workflows/team/", "--ignore", "workflows/team/b"}, []string{"variables/channel updated", "variables/region created", "workflows/team/a removed"}},
		{"ignored type", []string{"--prune", "--ignore", "workflows", "--ignore", "variables/channel"}, []string{"variables/region created", "variables/gone removed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, output, err := callOrdos(t, ok(currentVersion, version, noAssets, noRoleChanges), append([]string{"apply", folder, "--dry-run"}, test.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			shows(t, output, test.want...)
			changed := 0
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "workflows/") || strings.HasPrefix(line, "variables/") {
					changed++
				}
			}
			if changed != len(test.want) {
				t.Errorf("%d changes, want %d:\n%s", changed, len(test.want), output)
			}
		})
	}
}

func TestApply_DraftIsSavedAndNotPublished(t *testing.T) {
	check := `{"roleChanges":[{"principal":"wf:build:compile","add":[{"role":"operator"}],"remove":[],"refused":"iam.bindings.update is missing"}],"affected":[{"path":"workflows/build","refused":true}]}`
	answers := slices.Concat(ok(currentVersion, versionFour, versionAssets(t), check), []answer{{status: http.StatusCreated, body: newDraft}}, ok(savedDraft, `{}`))
	transport, output, err := callOrdos(t, answers, "apply", demoFolder(t), "--draft", "--name", "nightly")
	if err != nil {
		t.Fatal(err)
	}
	if sent := calls(transport); len(sent) != 7 || slices.ContainsFunc(sent, func(call string) bool { return strings.Contains(call, ":publish") }) {
		t.Fatalf("requests = %q", sent)
	}
	if want := `{"name":"nightly","from":4}`; transport.bodies[4] != want {
		t.Fatalf("creation body = %s, want %s", transport.bodies[4], want)
	}
	shows(t, output, "roles of wf:build:compile: +operator; you may not publish this change: iam.bindings.update is missing", `draft draft-1 "project" saved from version 4; publish it with ordos definitions publish draft-1`)

	transport, _, err = callOrdos(t, answers[:4], "apply", demoFolder(t))
	if err == nil || !strings.Contains(err.Error(), "someone who may publish these changes: workflows/build") || len(transport.requests) != 4 {
		t.Fatalf("refused publication: %v after %q", err, calls(transport))
	}
}

func TestApply_NothingToChangeWritesNothing(t *testing.T) {
	folder := writeFolder(t, "source.json", `{"type":"trigger","id":"source","definition":{"path":"/api/v1/hooks/source"}}`)
	transport, output, err := callOrdos(t, ok(currentVersion, versionFour, noAssets), "apply", folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 3 {
		t.Fatalf("requests = %q", calls(transport))
	}
	shows(t, output, "1 object unchanged")
}

func TestApply_BeforeTheFirstVersion(t *testing.T) {
	first := `{"id":"draft-1","etag":"1","revision":1,"name":"project","baseVersion":0,"definitions":{"workflows":{},"triggers":{}}}`
	transport, _, err := callOrdos(t, slices.Concat(ok(`{"items":[]}`, noRoleChanges), []answer{{status: http.StatusCreated, body: first}}, ok(savedDraft, `{}`, `{}`, publishedVersion)), "apply", demoFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	if calls := calls(transport); len(calls) != 7 || calls[1] != "POST /api/v1/definitions:validate" || !strings.Contains(calls[6], ":publish") {
		t.Fatalf("requests = %q", calls)
	}
}

func TestApply_DeletesTheDraftItCannotPublish(t *testing.T) {
	prefix := ok(currentVersion, versionFour, versionAssets(t), noRoleChanges)
	for _, test := range []struct {
		name    string
		answers []answer
		want    string
	}{
		{"another version was published", []answer{{status: http.StatusCreated, body: strings.Replace(newDraft, `"baseVersion":4`, `"baseVersion":5`, 1)}, {status: http.StatusNoContent}}, "another version was published meanwhile"},
		{"the save is refused", []answer{{status: http.StatusCreated, body: newDraft}, {status: http.StatusUnprocessableEntity, body: `{"errorCode":"INVALID_REQUEST","message":"too many workflows"}`}, {status: http.StatusNoContent}}, "too many workflows"},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport, _, err := callOrdos(t, slices.Concat(prefix, test.answers), "apply", demoFolder(t))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			calls := calls(transport)
			if last := calls[len(calls)-1]; last != "DELETE /api/v1/definitions/drafts/draft-1?etag=2" {
				t.Fatalf("requests = %q", calls)
			}
		})
	}
}

// secretsFolder declares a secret read from the environment beside a workflow.
func secretsFolder(t *testing.T) string {
	t.Helper()
	return writeFolder(t,
		"workflow.yaml", "type: workflow\nid: build\nworkflow: {}\nsteps: [{name: compile, jobs: [compile]}]\njobs: {compile: {image: golang, commands: [{run: make}], env: {TOKEN: {secret: gitlab-token}}}}\n",
		"secrets.yaml", "type: secrets\nsecrets: [gitlab-token]\n",
	)
}

func TestApply_ConfiguresBeforeItPublishesAndDeletesAfter(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "glpat-1")
	preview := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"},{"subject":"secrets","name":"unused","change":"removed"},{"subject":"secrets","name":"was-used","change":"kept","usedBy":["workflows/old"]},{"subject":"secrets","name":"running","change":"kept","usedBy":["runs/run-1"]}],"missing":[],"applied":false,"revision":"revision-1"}`
	applied := `{"revision":"revision-2","changes":[{"subject":"secrets","name":"unused","change":"removed"},{"subject":"secrets","name":"was-used","change":"removed"}],"missing":[],"applied":true}`
	transport, output, err := callOrdos(t, slices.Concat(
		ok(preview, currentVersion, versionFour, noAssets, `{"roleChanges":[],"secrets":["gitlab-token"]}`, applied),
		[]answer{{status: http.StatusCreated, body: newDraft}},
		ok(savedDraft, publishedVersion, applied),
	), "apply", secretsFolder(t), "--prune")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/configuration:apply",
		"GET /api/v1/definitions/versions?limit=1",
		"GET /api/v1/definitions/versions/4",
		"GET /api/v1/definitions/versions/4/assets/objects?pageSize=1000",
		"POST /api/v1/definitions:validate",
		"POST /api/v1/configuration:apply",
		"POST /api/v1/definitions/drafts",
		"PUT /api/v1/definitions/drafts/draft-1",
		"POST /api/v1/definitions/drafts/draft-1:publish?etag=3",
		"POST /api/v1/configuration:apply",
	}
	if calls := calls(transport); !slices.Equal(calls, want) {
		t.Fatalf("requests = %q, want %q", calls, want)
	}
	if first := sentConfiguration(t, transport.bodies[0]); !first.DryRun || !first.Prune {
		t.Errorf("preview = %+v", first)
	}
	var candidate api.DefinitionsCandidate
	if err := json.Unmarshal([]byte(transport.bodies[4]), &candidate); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(candidate.Secrets, []string{"gitlab-token"}) {
		t.Errorf("the check does not know the secret the folder creates: %v", candidate.Secrets)
	}
	before := sentConfiguration(t, transport.bodies[5])
	if before.DryRun || before.ExpectedRevision != "revision-1" || before.Environment["GITLAB_TOKEN"] != "glpat-1" || !before.DeferDeletes || len(before.Ignore) != 0 {
		t.Errorf("configuration applied before the publication = %+v", before)
	}
	if after := sentConfiguration(t, transport.bodies[9]); after.DryRun || !after.Prune || after.DeferDeletes || after.ExpectedRevision != "revision-2" || !slices.Equal(after.Ignore, []string{"secrets/running"}) || len(after.Environment) != 0 {
		t.Errorf("configuration applied after the publication = %+v", after)
	}
	shows(t, output, "secrets/gitlab-token created", "secrets/unused removed", "secrets/was-used removed", "secrets/running kept, used by runs/run-1", "configuration applied", "definitions published as version 5", "configuration entries deleted: 2")
}

type brokenPublicationOutput struct{}

func (brokenPublicationOutput) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "definitions published") {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func TestApply_BrokenOutputDoesNotInterruptDeletionAfterPublication(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "glpat-1")
	transport := &recorder{answers: slices.Concat(
		ok(`{"revision":"r","changes":[{"subject":"secrets","name":"unused","change":"removed"}]}`, currentVersion, versionFour, noAssets, `{"roleChanges":[]}`),
		[]answer{{status: http.StatusCreated, body: newDraft}},
		ok(savedDraft, publishedVersion, `{"applied":true}`),
	)}
	c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
	err := run(context.Background(), c, []string{"apply", secretsFolder(t), "--prune"}, brokenPublicationOutput{}, io.Discard)
	if !errors.Is(err, io.ErrClosedPipe) || len(transport.requests) != 9 || calls(transport)[8] != "POST /api/v1/configuration:apply" {
		t.Fatalf("requests = %v, error = %v", calls(transport), err)
	}
}

func TestApply_StopsBeforeAnyChange(t *testing.T) {
	missing := `{"changes":[],"missing":[{"subject":"secrets","name":"gitlab-token","problem":"no value in GITLAB_TOKEN"}],"applied":false}`
	transport, _, err := callOrdos(t, ok(missing, currentVersion, versionFour, noAssets), "apply", secretsFolder(t))
	if err == nil || !strings.Contains(err.Error(), "secrets/gitlab-token: no value in GITLAB_TOKEN") {
		t.Fatalf("missing value: %v", err)
	}
	if calls := calls(transport); len(calls) != 4 || !sentConfiguration(t, transport.bodies[0]).DryRun {
		t.Fatalf("requests = %q", calls)
	}

	created := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"}],"missing":[],"applied":false}`
	transport, _, err = callOrdos(t, append(ok(created, currentVersion, versionFour, noAssets), answer{status: http.StatusUnprocessableEntity, body: `{"errorCode":"INVALID_REQUEST","message":"unknown image"}`}), "apply", secretsFolder(t))
	if err == nil || !strings.Contains(err.Error(), "unknown image") || len(transport.requests) != 5 {
		t.Fatalf("invalid definitions: %v after %q", err, calls(transport))
	}
}

func TestApply_SaysWhatRemainsAppliedWhenThePublicationFails(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "glpat-1")
	created := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"}],"missing":[],"applied":true}`
	_, _, err := callOrdos(t, slices.Concat(
		ok(created, currentVersion, versionFour, noAssets, noRoleChanges, created),
		[]answer{{status: http.StatusCreated, body: newDraft}},
		ok(savedDraft),
		[]answer{{status: http.StatusConflict, body: `{"errorCode":"CONFLICT","message":"the publication is refused"}`}, {status: http.StatusNoContent}},
	), "apply", secretsFolder(t))
	if err == nil || !strings.Contains(err.Error(), "the configuration is applied, but the definitions are not") || !strings.Contains(err.Error(), "the publication is refused") {
		t.Fatalf("error = %v", err)
	}
}

func TestApply_SendsOnlyTheValuesTheFilesReference(t *testing.T) {
	folder := writeFolder(t,
		"team/secrets.yaml", "type: secrets\nsecrets:\n  gitlab-token:\n  signing-key: {file: keys/signing.pem}\n",
		"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n  tracker-url: {env: ORDOS_TEST_TRACKER}\n",
		"team/keys/signing.pem", "-----BEGIN-----\n",
		"notes.txt", "not configuration",
		".env", "GITLAB_TOKEN=glpat-1\nUNRELATED=must-not-be-sent\n",
	)
	t.Setenv("ORDOS_TEST_TRACKER", "https://tracker:8443")
	t.Setenv("GITLAB_TOKEN", "from-the-environment")
	reply := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"},{"subject":"execution","name":"maxConcurrentJobs","change":"updated","before":"4","after":"8"}],"missing":[],"applied":true,"revision":"revision-1"}`
	transport, output, err := callOrdos(t, ok(reply, reply), "apply", folder, "--env-file", filepath.Join(folder, ".env"), "--prune=parameters/", "--ignore", "parameters/manual", "--ignore", "execution/limits.job")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /api/v1/configuration:apply", "POST /api/v1/configuration:apply"}; !slices.Equal(calls(transport), want) {
		t.Fatalf("requests = %q", calls(transport))
	}
	sent := sentConfiguration(t, transport.bodies[1])
	if got := slices.Sorted(maps.Keys(sent.Files)); !slices.Equal(got, []string{"parameters.yaml", "team/secrets.yaml"}) {
		t.Errorf("files = %v", got)
	}
	if want := map[string]string{"GITLAB_TOKEN": "glpat-1", "ORDOS_TEST_TRACKER": "https://tracker:8443"}; !maps.Equal(sent.Environment, want) {
		t.Errorf("environment = %v, want only the referenced values, --env-file first", sent.Environment)
	}
	if want := map[string]string{"team/keys/signing.pem": "-----BEGIN-----\n"}; !maps.Equal(sent.Attachments, want) {
		t.Errorf("attachments = %v", sent.Attachments)
	}
	if !sent.Prune || sent.Prefix != "parameters/" || sent.DryRun || sent.ExpectedRevision != "revision-1" || !slices.Equal(sent.Ignore, []string{"parameters/manual", "execution/limits.job"}) {
		t.Errorf("request = %+v", sent)
	}
	shows(t, output, "secrets/gitlab-token created", "execution/maxConcurrentJobs 4 → 8")
}

func TestApply_ProblemsOfTheFolderContactNoServer(t *testing.T) {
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
		{[]string{"apply"}, "got 0 positional arguments"},
		{[]string{"apply", conflicting}, "b.yaml: workflow.image is also declared in a.yaml"},
		{[]string{"apply", linked}, "not links or devices"},
		{[]string{"apply", filepath.Join(linked, "absent.yaml")}, "no such file"},
		{[]string{"apply", writeFolder(t, "x.yaml", "workflow: {}\n")}, "x.yaml: "},
		{[]string{"apply", demoFolder(t), "--name", "nightly"}, "it requires --draft"},
		{[]string{"apply", demoFolder(t), "--draft", "--meta", "ticket=FAC-12"}, "do not apply to --draft"},
		{[]string{"apply", demoFolder(t), "--draft", "--version-name", "Cypress 15"}, "do not apply to --draft"},
		{[]string{"apply", demoFolder(t), "--meta", "Ticket=FAC-12"}, "field metadata: want keys"},
		{[]string{"apply", demoFolder(t), "--version-name", " padded"}, "--version-name: field name"},
		{[]string{"apply", demoFolder(t), "--prune", "--ignore", ""}, "empty ignore path"},
		{[]string{"apply", demoFolder(t), "--prune="}, "empty prune prefix"},
		{[]string{"apply", demoFolder(t), "--draft", "--name", " trailing "}, "no space"},
		{[]string{"apply", demoFolder(t), "--prune=users/"}, "users"},
		{[]string{"apply", demoFolder(t), "--ignore", "users/alice"}, "users"},
		{[]string{"patch", demoFolder(t), "--prune"}, "prune"},
		{[]string{"delete", demoFolder(t), "--prune"}, "prune"},
	} {
		transport, _, err := callOrdos(t, nil, test.args...)
		if err == nil || !strings.Contains(err.Error(), test.want) || len(transport.requests) != 0 {
			t.Errorf("%v: error %v, %d requests; want %q", test.args, err, len(transport.requests), test.want)
		}
	}
}

func TestApply_ExecutableAssets(t *testing.T) {
	root := writeFolder(t, "assets/build.sh", "#!/bin/sh\necho build\n")
	if err := os.Chmod(filepath.Join(root, "assets", "build.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	etag, err := objects.ContentETag(strings.NewReader("#!/bin/sh\necho build\n"))
	if err != nil {
		t.Fatal(err)
	}
	stored := func(mode string) string {
		return `{"items":[{"key":"build.sh","etag":"` + etag + `","mode":` + mode + `}],"prefixes":[]}`
	}
	_, output, err := callOrdos(t, ok(currentVersion, versionFour, stored("493")), "apply", root)
	if err != nil {
		t.Fatal(err)
	}
	shows(t, output, "1 object unchanged")

	transport, output, err := callOrdos(t, slices.Concat(ok(currentVersion, versionFour, stored("420"), noRoleChanges), []answer{{status: http.StatusCreated, body: newDraft}}, ok(`{}`, publishedVersion)), "apply", root)
	if err != nil {
		t.Fatal(err)
	}
	shows(t, output, "resources/build.sh updated")
	if transport.requests[5].Header.Get("If-Match") != `"`+etag+`"` {
		t.Fatal("missing asset update precondition")
	}
	if got := transport.requests[5].URL.Query().Get("mode"); got != "493" {
		t.Fatalf("uploaded mode = %s, want 493 (0755)", got)
	}
}

func TestPatch_ChangesOnlyTheDeclaredFields(t *testing.T) {
	version := `{"version":4,"publishedAt":"2026-10-17T10:00:00Z","author":"ci","metadata":{},"workflows":{"build":{"description":"Builds","priority":2,"steps":[]},"old":{"steps":[]}},"triggers":{}}`
	folder := writeFolder(t, "build.yaml", "type: workflow\nid: build\nworkflow: {priority: 5, description: null}\n")
	transport, output, err := callOrdos(t, slices.Concat(ok(currentVersion, version, noAssets, noRoleChanges), []answer{{status: http.StatusCreated, body: newDraft}}, ok(savedDraft, publishedVersion)), "patch", filepath.Join(folder, "build.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Definitions struct{ Workflows map[string]map[string]any }
	}
	if err := json.Unmarshal([]byte(transport.bodies[5]), &saved); err != nil {
		t.Fatal(err)
	}
	build := saved.Definitions.Workflows["build"]
	if _, described := build["description"]; described || build["priority"] != float64(5) || build["steps"] == nil || saved.Definitions.Workflows["old"] == nil {
		t.Fatalf("saved definitions = %s", transport.bodies[5])
	}
	shows(t, output, "workflows/build updated")
}

func TestDelete_DeletesTheDeclaredObjects(t *testing.T) {
	folder := writeFolder(t,
		"old.yaml", "type: workflow\nid: old\nprompts: {tone: {file: missing.md}}\n---\ntype: workflow\nid: absent\n",
		"parameters.yaml", "type: parameters\nparameters: {channel: {env: CHANNEL}}\n",
	)
	t.Setenv("CHANNEL", "must-not-be-sent")
	preview := `{"changes":[{"subject":"parameters","name":"channel","change":"removed"}],"missing":[],"applied":false,"revision":"revision-1"}`
	transport, output, err := callOrdos(t, slices.Concat(ok(preview, currentVersion, versionFour, noAssets, noRoleChanges), []answer{{status: http.StatusCreated, body: newDraft}}, ok(savedDraft, publishedVersion, strings.Replace(preview, `"applied":false`, `"applied":true`, 1))), "delete", folder)
	if err != nil {
		t.Fatal(err)
	}
	if first := sentConfiguration(t, transport.bodies[0]); !first.Delete || !first.DryRun || len(first.Environment) != 0 {
		t.Fatalf("preview = %+v", first)
	}
	if calls := calls(transport); len(calls) != 9 || calls[8] != "POST /api/v1/configuration:apply" {
		t.Fatalf("requests = %q", calls)
	}
	var saved api.DraftContents
	if err := json.Unmarshal([]byte(transport.bodies[6]), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Definitions.Workflows) != 0 || len(saved.Definitions.Triggers) != 1 {
		t.Fatalf("saved definitions = %s", transport.bodies[6])
	}
	shows(t, output, "parameters/channel removed", "workflows/old removed", "configuration entries deleted: 1")
}

func TestApply_StopsIfConfigurationWasNotApplied(t *testing.T) {
	preview := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"}],"revision":"before","applied":false}`
	transport, output, err := callOrdos(t, ok(preview, currentVersion, versionFour, noAssets, noRoleChanges, `{"applied":false,"missing":[{"subject":"secrets","name":"gitlab-token"}]}`), "apply", secretsFolder(t))
	if err == nil || !strings.Contains(err.Error(), "not applied") || strings.Contains(output, "configuration applied") || len(transport.requests) != 6 {
		t.Fatalf("%v %s %v", err, output, calls(transport))
	}
}

func TestApply_EmptyVariablesDocumentPrunesOnlyItsType(t *testing.T) {
	folder := writeFolder(t, "v.yaml", "type: variables\nvariables: {}\n")
	version := `{"version":4,"variables":{"obsolete":"x"},"workflows":{"keep":{"steps":[]}}}`
	_, output, err := callOrdos(t, ok(currentVersion, version, versionAssets(t), noRoleChanges), "apply", folder, "--prune", "--dry-run")
	if err != nil || strings.Count(output, "removed") != 1 {
		t.Fatalf("%v %s", err, output)
	}
	shows(t, output, "variables/obsolete removed")
}

func TestApply_NamesTheDraftItCouldNotDelete(t *testing.T) {
	answers := slices.Concat(ok(currentVersion, versionFour, versionAssets(t), noRoleChanges), []answer{
		{status: http.StatusCreated, body: newDraft},
		{status: http.StatusUnprocessableEntity, body: `{"errorCode":"INVALID_ARGUMENT","message":"too many workflows"}`},
		{status: http.StatusConflict, body: `{"errorCode":"CONFLICT","message":"draft changed"}`},
	})
	_, _, err := callOrdos(t, answers, "apply", demoFolder(t))
	const want = "invalid request: too many workflows; draft draft-1 was left: operation conflicts with current state: draft changed"
	if err == nil || showRefusal(err) != want {
		t.Errorf("shown = %q, want %q", showRefusal(err), want)
	}
}
