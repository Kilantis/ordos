//go:build integration

package main

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	configurationstore "code.kilantis.com/ordos/internal/configuration/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/hooks"
	objectcache "code.kilantis.com/ordos/internal/objects/cache"
	"code.kilantis.com/ordos/internal/reporting"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestWorkflowAPI_RevisionValidationAndRunSnapshot(t *testing.T) {
	s := definitionServer(t)
	definition := api.WorkflowDefinition{ID: "build", Definition: api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Jobs: []string{"go"}}}, Jobs: map[string]api.WorkflowJob{"go": {Image: "golang:1", Commands: []definitions.Command{{Run: new("go build ./...")}}}}}}
	draft := createDraft(t, s)
	draft.Definitions.Workflows[definition.ID] = definition.Definition
	draft = saveDraft(t, s, draft)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusNotFound)
	draftAction(t, s, draft, "validate", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusNotFound)
	draftAction(t, s, draft, "publish", http.StatusOK)
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	draft = createDraft(t, s)
	updated := draft.Definitions.Workflows["build"].Jobs["go"]
	updated.Commands = []definitions.Command{{Run: new("go test ./...")}}
	draft.Definitions.Workflows["build"].Jobs["go"] = updated
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var historical api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/workflow", nil, http.StatusOK), &historical); err != nil {
		t.Fatal(err)
	}
	if historical.Definition.Jobs["go"].Commands[0].Run == nil || *historical.Definition.Jobs["go"].Commands[0].Run != "go build ./..." {
		t.Fatalf("run used new definition: %+v", historical)
	}
	frozen, err := s.engine.GetRunWorkflow(t.Context(), run.ID)
	if err != nil || frozen.Spec.Steps[0].Jobs[0].Spec.Commands[0].Run == nil || *frozen.Spec.Steps[0].Jobs[0].Spec.Commands[0].Run != "go build ./..." {
		t.Fatalf("queued run changed: %+v, %v", frozen, err)
	}
	var runView api.Run
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID, nil, http.StatusOK), &runView); err != nil {
		t.Fatal(err)
	}
	if runView.Workflow.Revision != 1 {
		t.Fatalf("run reports workflow revision %d, want captured revision 1", runView.Workflow.Revision)
	}
	draft = createDraft(t, s)
	updated = draft.Definitions.Workflows["build"].Jobs["go"]
	updated.Env = map[string]api.WorkflowValue{"TOKEN": {Secret: new("missing")}}
	draft.Definitions.Workflows["build"].Jobs["go"] = updated
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
	current, err := s.engine.GetWorkflow(t.Context(), "build")
	if err != nil || current.Revision != 2 {
		t.Fatalf("invalid update changed definitions: %+v, %v", current, err)
	}
	delete(draft.Definitions.Workflows, "build")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
	if err := s.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	draftAction(t, s, draft, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusNotFound)
}

// Workflows declare no asset root: a draft holding one is refused.
func TestWorkflowAPI_RefusesAnAssetsRoot(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	body := map[string]any{"etag": draft.ETag, "definitions": map[string]any{
		"workflows": map[string]any{"delivery": map[string]any{
			"assets": "intent-delivery/v2",
			"steps":  []any{map[string]any{"name": "plan", "jobs": []string{"agent"}}},
			"jobs":   map[string]any{"agent": map[string]any{"image": "alpine", "commands": []any{map[string]any{"run": "true"}}}},
		}},
		"triggers": map[string]any{},
	}}
	if got := definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, body, http.StatusUnprocessableEntity); !strings.Contains(string(got), `unknown field \"assets\"`) {
		t.Fatalf("refusal = %s", got)
	}
}

func TestWorkflowAPI_ProtectsHookDependenciesOnUpdateAndDelete(t *testing.T) {
	// A workflow owns its trigger dependency by declaring the subscription, so
	// the protected direction is the workflow's own reference to its step and
	// to the endpoint and trigger it names, not the endpoint referencing a
	// workflow.
	s := definitionServer(t)
	_, err := publishTestEndpoint(t, s, "source", definitions.EndpointDeclaration{Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`}}})
	if err != nil {
		t.Fatal(err)
	}
	publishTestWorkflow(t, s, "build", api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push", Step: "compile"}},
	})
	// Renaming the step a subscription starts from invalidates the subscription.
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "renamed"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push", Step: "compile"}},
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
	// Deleting the endpoint a subscription still names is rejected.
	delete(draft.Definitions.Triggers, "source")
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push", Step: "compile"}},
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
	// Removing the subscription along with the endpoint is one valid publication.
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/triggers/source", nil, http.StatusNotFound)
	var workflowView api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK), &workflowView); err != nil || len(workflowView.Definition.Triggers) != 0 {
		t.Fatalf("workflow kept a hook subscription: %+v, %v", workflowView, err)
	}
}

func createDraft(t *testing.T, s *server) api.DefinitionsDraft {
	t.Helper()
	var draft api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts", nil, http.StatusCreated), &draft); err != nil {
		t.Fatal(err)
	}
	return draft
}

// saveDraft adds the descriptions publication requires where a test has none.
func saveDraft(t *testing.T, s *server, draft api.DefinitionsDraft) api.DefinitionsDraft {
	t.Helper()
	for id, spec := range draft.Definitions.Workflows {
		draft.Definitions.Workflows[id] = withDescriptions(spec)
	}
	data := definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK)
	if err := json.Unmarshal(data, &draft); err != nil {
		t.Fatal(err)
	}
	return draft
}

func withDescriptions(spec api.WorkflowSpec) api.WorkflowSpec {
	spec.Description = cmp.Or(spec.Description, "Workflow of a test.")
	spec.Steps, spec.Jobs = slices.Clone(spec.Steps), maps.Clone(spec.Jobs)
	for at := range spec.Steps {
		spec.Steps[at].Description = cmp.Or(spec.Steps[at].Description, "Step of a test.")
	}
	for name, job := range spec.Jobs {
		job.Description = cmp.Or(job.Description, "Job of a test.")
		spec.Jobs[name] = job
	}
	return spec
}

// draftAction validates or publishes a draft. Only publication takes the ETag:
// validation changes nothing, so the route accepts no version.
func draftAction(t *testing.T, s *server, draft api.DefinitionsDraft, action string, status int) {
	t.Helper()
	path := "/api/v1/definitions/drafts/" + draft.ID + ":" + action
	if action == "publish" {
		path += "?etag=" + draft.ETag
	}
	definitionRequest(t, s, http.MethodPost, path, nil, status)
}

func definitionServer(t *testing.T, configure ...func(*api.Options)) *server {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, schema := range []schema{workflowSchema, elementsSchema, executionSchema, definitionsSchema, repositoryhooks.Schema, configurationSchema, selftestSchema, audit.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	store, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{database: database, engine: workflow.New[definitions.Job](nil, store, configuration.Defaults().WorkflowConfig()), rounds: make(chan struct{}, 1), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.workflows = store
	reports, err := selfteststore.New(database, "ordos_")
	if err != nil {
		t.Fatal(err)
	}
	s.checker = &checker{server: s, reports: reports}
	defaults := configuration.Defaults()
	s.runtimeSettings = &runtimeSettings{server: s}
	s.runtimeSettings.current.Store(&defaults)
	attachVault(t, s)
	s.audit = audit.New(database, func() audit.Settings { return s.operational().Audit }, io.Discard)
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	s.cache = objectcache.New(disk.Files())
	s.launcher = &launcher{files: disk.Files()}
	s.elementRecords, err = elementstore.New(database, workflowTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	migrateContext(t, database)
	s.openContext(disk.Files())
	s.definitionsStore, err = definitionsstore.New(database, workflowTablePrefix, s.validateDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	s.definitionsStore.SetWorkflowPublisher(store.ReplaceDefinitionsTx)
	s.definitionsStore.SetDraftAssets(draftAssets{objects: s.objects})
	store.SetDefinitionsVersionReader(s.definitionsStore.CurrentVersionTx)
	store.SetDefinitionsValidator(func(ctx context.Context, tx *sql.Tx) error {
		snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
		if err != nil {
			return err
		}
		var values map[string]string
		if s.vault != nil {
			values, err = s.vault.ResolveSecretsTx(ctx, tx)
			if err != nil {
				return err
			}
		}
		_, err = compileHookEndpoints(snapshot, values)
		if err != nil {
			return err
		}
		return nil
	})
	s.elementRecords.SetTriggers(s.entriesTriggersTx)
	s.elementRecords.SetDeclaredEntries(s.declaredEntriesTx)
	store.SetRunCapture(s.captureRunTx)
	store.SetRunInitializer(func(ctx context.Context, tx *sql.Tx, runID string) error {
		if err := s.checkRunReferencesTx(ctx, tx, runID); err != nil {
			return err
		}
		return s.openElementTx(ctx, tx, runID)
	})
	reporter, err := reporting.New(database, workflowTablePrefix, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	s.receiver = hooks.New(&runsPort{engine: s.engine, server: s}, repositoryhooks.NewStore(database))
	guard, err := access.NewGuard("http://project.example")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	settingsStore, err := configurationstore.New(database, "ordos_")
	if err != nil {
		t.Fatal(err)
	}
	options := api.Options{Settings: settingsStore, Corpus: &corpusPort{server: s}, MaxArtifactBytes: s.artifactLimit(), Guard: guard, Signer: signer, Authenticator: testOperatorAuthenticator{}, Authentication: s.identities, Roles: s.identities, IAMBindings: s.identities, Engine: &enginePort{server: s}, Trials: &trialsPort{server: s}, WorkflowDefinitions: &workflowDefinitionsPort{server: s}, DefinitionsDrafts: &definitionsPort{server: s}, DefinitionsTriggers: s.definitionsStore, Project: &projectPort{server: s}, Logs: &logsPort{server: s}, TriggerCalls: &triggerCallsPort{receiver: s.receiver}, Health: &healthPort{server: s}, Selftest: &selftestPort{server: s}, Jobs: &jobsPort{server: s}, Files: &filesPort{server: s}, Layers: s.layers, Activity: s.activity, Audit: s.audit, Lifecycle: s.items, FileLabelsLimit: s.fileLabelsLimit, Conversations: &conversationsPort{Store: s.conversations, server: s}, Cache: &cachePort{server: s}, Usage: &usagePort{server: s}, Parameters: s.vault, CredentialUses: s, Workers: &workers{}, Log: s.log,
		Reporting: reporter, Elements: &elementsPort{server: s, reports: reporter}}
	for _, change := range configure {
		change(&options)
	}
	s.api, err = api.New(options)
	if err != nil {
		t.Fatal(err)
	}
	s.api.Mount(hookRealm, http.HandlerFunc(s.receive))
	return s
}

func definitionRequest(t *testing.T, s *server, method, path string, body any, status int) []byte {
	t.Helper()
	var content []byte
	var err error
	if body != nil {
		content, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(content))
	request.Header.Set("Authorization", "Bearer test-operator")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	s.api.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
	}
	return response.Body.Bytes()
}

func TestDefinitionAPI_DocumentationExamples(t *testing.T) {
	s := definitionServer(t)
	putTestSecrets(t, s, map[string]string{"registry-pull": "registry-test", "gitlab-hook": "hook-test"})
	page, err := os.ReadFile("../../docs/formats.md")
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	draft := createDraft(t, s)
	for _, part := range strings.Split(string(page), "```json\n")[1:] {
		block, _, found := strings.Cut(part, "```")
		var declaration map[string]json.RawMessage
		if !found || json.Unmarshal([]byte(block), &declaration) != nil || (declaration["definition"] == nil && declaration["workflow"] == nil) {
			// The page also illustrates individual fields outside a complete declaration.
			continue
		}
		var id string
		if err := json.Unmarshal(declaration["id"], &id); err != nil {
			t.Fatal(err)
		}
		var kind string
		if err := json.Unmarshal(declaration["type"], &kind); err != nil {
			t.Fatal(err)
		}
		if kind == "workflow" {
			var spec api.WorkflowSpec
			if err := json.Unmarshal(declaration["workflow"], &spec); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(declaration["steps"], &spec.Steps); err != nil {
				t.Fatal(err)
			}
			if prompts := declaration["prompts"]; prompts != nil {
				if err := json.Unmarshal(prompts, &spec.Prompts); err != nil {
					t.Fatal(err)
				}
			}
			if err := json.Unmarshal(declaration["jobs"], &spec.Jobs); err != nil {
				t.Fatal(err)
			}
			draft.Definitions.Workflows[id] = spec
		} else if kind == "trigger" {
			var spec definitions.EndpointDeclaration
			if err := json.Unmarshal(declaration["definition"], &spec); err != nil {
				t.Fatal(err)
			}
			draft.Definitions.Triggers[id] = spec
		}
		created++
	}
	if created != 2 {
		t.Fatalf("published %d examples, want workflow and trigger definition", created)
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
}
