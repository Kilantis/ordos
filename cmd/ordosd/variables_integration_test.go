//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"database/sql"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func variableWorkflow(name string) api.WorkflowSpec {
	return api.WorkflowSpec{
		Steps: []api.WorkflowStep{{Name: "compile", Jobs: []string{"build"}}},
		Jobs: map[string]api.WorkflowJob{"build": {
			Image: "alpine", Commands: []definitions.Command{{Run: new("true")}},
			Env: map[string]api.WorkflowValue{"REGION": {Variable: new(name)}},
		}},
	}
}

func TestVariables_ReadableThroughTheAPIAndProtectedWhileReferenced(t *testing.T) {
	s := definitionServer(t)
	definitionRequest(t, s, http.MethodPut, "/api/v1/variables/region?allowMissing=true", map[string]string{"value": "eu-west\nsecond line"}, http.StatusNoContent)
	var variable access.Variable
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/variables/region", nil, http.StatusOK), &variable); err != nil {
		t.Fatal(err)
	}
	if variable.Value != "eu-west\nsecond line" {
		t.Fatalf("value not returned in full: %+v", variable)
	}
	var page []access.VariableMetadata
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/variables?name=egi", nil, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Name != "region" {
		t.Fatalf("filtered listing=%+v", page)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/variables/absent", nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodPut, "/api/v1/variables/%20padded%20", map[string]string{"value": "x"}, http.StatusBadRequest)

	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = variableWorkflow("region")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodDelete, "/api/v1/variables/region", nil, http.StatusConflict)

	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	draft = createDraft(t, s)
	job := draft.Definitions.Workflows["build"].Jobs["build"]
	job.Env = nil
	job.Files = nil
	draft.Definitions.Workflows["build"].Jobs["build"] = job
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if err := s.vault.DeleteVariable(t.Context(), "region", "operator"); !errors.Is(err, access.ErrVariableInUse) || !strings.Contains(err.Error(), run.ID) {
		t.Fatalf("run snapshot not protected: %v", err)
	}
	if err := s.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	definitionRequest(t, s, http.MethodDelete, "/api/v1/variables/region", nil, http.StatusNoContent)
	// A definition naming a deleted variable can no longer be published.
	draft = createDraft(t, s)
	draft.Definitions.Workflows["build"] = variableWorkflow("region")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
}

// testRoles resolves one custom role, the way a real installation resolves
// custom grants outside the builtin role table.
type testRoles struct {
	api.Roles
	granted []access.Permission
}

func (r testRoles) ResolveGrants(context.Context, []access.Assignment) ([]access.Grant, error) {
	return []access.Grant{{Permissions: r.granted}}, nil
}

type customRoleAuthenticator struct{}

func (customRoleAuthenticator) Identify(_ context.Context, token, origin string) (access.Caller, error) {
	if token != "test-operator" {
		return access.Caller{}, api.Refuse(api.Forbidden, "invalid fixture credential")
	}
	return access.Caller{ID: "editor", Roles: access.Everywhere("config-editor"), Proof: access.ByServiceToken, Origin: origin}, nil
}

func TestVariables_PublicationUsesResolvedPermissions(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish, access.VariablesUpdate}
	for _, tc := range []struct {
		name    string
		granted []access.Permission
		want    int
	}{
		{"custom role grants variables.get", append(editing, access.VariablesGet), http.StatusOK},
		{"custom role without variables.get", editing, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := definitionServer(t, func(o *api.Options) {
				o.Authenticator = customRoleAuthenticator{}
				o.Roles = testRoles{granted: tc.granted}
			})
			definitionRequest(t, s, http.MethodPut, "/api/v1/variables/region?allowMissing=true", map[string]string{"value": "eu-west"}, http.StatusNoContent)
			draft := createDraft(t, s)
			draft.Definitions.Workflows["build"] = variableWorkflow("region")
			definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, tc.want)
		})
	}
}

func TestSecrets_PublicationUsesResolvedPermissions(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish, access.SecretsUpdate}
	for _, tc := range []struct {
		name    string
		granted []access.Permission
		want    int
	}{
		{"custom role grants secrets.use", append(editing, access.SecretsUse), http.StatusOK},
		{"custom role without secrets.use", editing, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := definitionServer(t, func(o *api.Options) {
				o.Authenticator = customRoleAuthenticator{}
				o.Roles = testRoles{granted: tc.granted}
			})
			putTestSecrets(t, s, map[string]string{"token": "credential"})
			draft := createDraft(t, s)
			spec := variableWorkflow("unused")
			job := spec.Jobs["build"]
			job.Env = nil
			job.Files = nil
			job.Env = map[string]api.WorkflowValue{"TOKEN": {Secret: new("token")}}
			spec.Jobs["build"] = job
			draft.Definitions.Workflows["build"] = spec
			definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, tc.want)
		})
	}
}

func TestVariables_OnDemandReadsAuthorizedNamesOnly(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	for name, value := range map[string]string{"on-demand": "eu-west", "injected": "eu-central", "other": "us-east"} {
		if err := s.vault.PutVariable(t.Context(), name, value, "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	job := runningJob(t, s, "variables", objects.Access{Read: objects.ReadAccess{Variables: []string{"on-demand"}}})
	attempt, err := s.engine.GetJobRun(t.Context(), job.Execution)
	if err != nil {
		t.Fatal(err)
	}
	attempt.ID = "injected-attempt"
	attempt.Spec.Attempt = 2
	attempt.Spec.Job.Access = objects.Access{}
	attempt.Spec.Job.Variables = map[string]string{"REGION": "injected"}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	port := &jobsPort{server: s}
	for _, tc := range []struct{ id, name, want string }{{job.Execution, "on-demand", "eu-west"}, {attempt.ID, "injected", "eu-central"}} {
		got, err := port.ReadVariable(t.Context(), tc.id, tc.name)
		if err != nil || got != tc.want {
			t.Fatalf("read authorized variable: %q, %v", got, err)
		}
	}
	for _, name := range []string{"other", "injected", "missing"} {
		var failure *api.Failure
		if _, err := port.ReadVariable(t.Context(), job.Execution, name); !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
			t.Fatalf("read %s: %v", name, err)
		}
	}
}

func TestVariables_ManifestDeliversFilesAndEnvironmentWithoutMasking(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	putTestSecrets(t, s, map[string]string{"deploy": "private-deploy-value"})
	if err := s.vault.PutVariable(t.Context(), "region", "eu-west", "operator", true); err != nil {
		t.Fatal(err)
	}
	job := runningJob(t, s, "manifest", objects.Access{})
	attachExecutions(t, s, job.Run)
	attempt, err := s.engine.GetJobRun(t.Context(), job.Execution)
	if err != nil {
		t.Fatal(err)
	}
	attempt.ID = "manifest-attempt"
	attempt.Spec.Attempt = 2
	attempt.Spec.Job.Env = map[string]string{"LEVEL": "job"}
	attempt.Spec.Job.Files = map[string]string{"~/.gitconfig": "[user]\n  name = Demo\n", "empty": ""}
	attempt.Spec.Job.Secrets = map[string]string{"TOKEN": "deploy"}
	attempt.Spec.Job.Variables = map[string]string{"REGION": "region"}
	attempt.Spec.Job.SecretFiles = []definitions.SecretFile{{Secret: "deploy", Path: "~/.token"}}
	attempt.Spec.Job.VariableFiles = []definitions.VariableFile{{Variable: "region", Path: "~/.region"}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	manifest, err := (&jobsPort{server: s}).Manifest(t.Context(), attempt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Files["~/.gitconfig"] != "[user]\n  name = Demo\n" || len(manifest.Files) != 2 {
		t.Fatalf("literal files lost: %v", manifest.Files)
	}
	want := []protocol.VariableFileValue{{Path: "~/.region", Value: "eu-west"}}
	if len(manifest.VariableFiles) != 1 || manifest.VariableFiles[0] != want[0] {
		t.Fatalf("variable files=%+v", manifest.VariableFiles)
	}
	if len(manifest.SecretFiles) != 1 || manifest.SecretFiles[0].Value != "private-deploy-value" {
		t.Fatalf("secret files=%+v", manifest.SecretFiles)
	}
	for _, name := range []string{"LEVEL", "TOKEN", "REGION"} {
		if !contains(manifest.Environment, name) {
			t.Fatalf("environment %v omits %s", manifest.Environment, name)
		}
	}
	if !contains(manifest.MaskValues, "private-deploy-value") || contains(manifest.MaskValues, "eu-west") {
		t.Fatalf("masking covers the wrong values: %v", manifest.MaskValues)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// attachExecutions adds the execution state the manifest reads for a run.
func attachExecutions(t *testing.T, s *server, runID string) {
	t.Helper()
	name, files, err := executionSchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	s.executions, err = executionstore.New(s.database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Write(t.Context(), func(tx *sql.Tx) error {
		return s.executions.CaptureRunContextTx(t.Context(), tx, runID, corpus.DefaultLanguages())
	}); err != nil {
		t.Fatal(err)
	}
}

// The variables of the definitions are published with each version. Jobs
// read the ones they reference or declare in access.read.variables,
// and a name never belongs to both the definitions and ordos.
func TestVariables_DefinitionsVariablesTravelWithTheVersion(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	for name, value := range map[string]string{"region": "eu-west", "other": "us-east"} {
		if err := s.vault.PutVariable(t.Context(), name, value, "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	spec := variableWorkflow("region")
	variables := map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "unused": definitions.Plain("kept"), "on-demand": definitions.Plain("declared")}
	job := spec.Jobs["build"]
	job.Access.Read.Variables = []string{"on-demand"}
	job.Env["CHANNEL"] = api.WorkflowValue{Variable: new("channel")}
	job.Files = map[string]api.WorkflowFile{"~/.channel": {WorkflowValue: api.WorkflowValue{Variable: new("channel")}}}
	spec.Jobs["build"] = job
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = spec
	draft.Definitions.Variables = variables
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)

	var published api.Definitions
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(published.Variables, variables) {
		t.Fatalf("published variables = %v", published.Variables)
	}
	var version api.DefinitionsVersion
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/1", nil, http.StatusOK), &version); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(version.Definitions.Variables, variables) {
		t.Fatalf("version 1 variables = %v", version.Definitions.Variables)
	}
	definitionRequest(t, s, http.MethodPut, "/api/v1/variables/channel?allowMissing=true", map[string]string{"value": "project"}, http.StatusConflict)

	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatalf("a run of a workflow using the variables of its definitions: %v", err)
	}
	attachExecutions(t, s, run.ID)
	definition, err := s.engine.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	resolved := definition.Spec.Steps[0].Jobs[0].Spec
	attempt := workflow.JobRun[definitions.Job]{ID: "own-variables", Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "compile", StepEntry: 1, JobName: "build", Attempt: 1, Element: run.Spec.Element, Job: resolved}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	values, err := s.launcher.attemptValues(attempt.ID, resolved)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := resolveEnvironment(resolved, values)
	if err != nil || environment["CHANNEL"] != "#builds" || environment["REGION"] != "eu-west" {
		t.Fatalf("environment = %v, %v", environment, err)
	}
	manifest, err := (&jobsPort{server: s}).Manifest(t.Context(), attempt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.VariableFiles) != 1 || manifest.VariableFiles[0] != (protocol.VariableFileValue{Path: "~/.channel", Value: "#builds"}) {
		t.Fatalf("variable files = %+v", manifest.VariableFiles)
	}
	port := &jobsPort{server: s}
	for name, want := range map[string]string{"channel": "#builds", "region": "eu-west", "on-demand": "declared"} {
		if got, err := port.ReadVariable(t.Context(), attempt.ID, name); err != nil || got != want {
			t.Fatalf("read %s = %q, %v", name, got, err)
		}
	}
	var failure *api.Failure
	for _, name := range []string{"unused", "other"} {
		if _, err := port.ReadVariable(t.Context(), attempt.ID, name); !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
			t.Fatalf("read %s, which the job does not declare: %v", name, err)
		}
	}

	// The run keeps the values of its version.
	draft = createDraft(t, s)
	if !reflect.DeepEqual(draft.Definitions.Variables, variables) {
		t.Fatalf("a new draft starts with variables %v", draft.Definitions.Variables)
	}
	draft.Definitions.Variables = map[string]definitions.Variable{"channel": definitions.Plain("#releases"), "unused": definitions.Plain("kept"), "on-demand": definitions.Plain("declared")}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if got, err := port.ReadVariable(t.Context(), attempt.ID, "channel"); err != nil || got != "#builds" {
		t.Fatalf("read after a new version = %q, %v", got, err)
	}

	// A variable of the definitions cannot take a project variable's name.
	draft = createDraft(t, s)
	draft.Definitions.Variables = map[string]definitions.Variable{"other": definitions.Plain("shadow")}
	draft = saveDraft(t, s, draft)
	if body := string(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)); !strings.Contains(body, "variables.other") {
		t.Fatalf("clash refusal = %s", body)
	}
}

func TestVariables_DefinitionsVariablesNeedNoProjectVariableAccess(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish}
	s := definitionServer(t, func(o *api.Options) {
		o.Authenticator = customRoleAuthenticator{}
		o.Roles = testRoles{granted: editing}
	})
	spec := variableWorkflow("channel")
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = spec
	draft.Definitions.Variables = map[string]definitions.Variable{"channel": definitions.Plain("#builds")}
	definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK)
}
