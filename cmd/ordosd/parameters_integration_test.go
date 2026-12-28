//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func parameterWorkflow(name string) api.WorkflowSpec {
	return api.WorkflowSpec{
		Steps: []api.WorkflowStep{{Name: "compile", Jobs: []string{"build"}}},
		Jobs: map[string]api.WorkflowJob{"build": {
			Image: "alpine", Commands: []definitions.Command{{Run: new("true")}},
			Env: map[string]api.WorkflowValue{"REGION": {Parameter: new(name)}},
		}},
	}
}

func TestParameters_ReadableThroughTheAPIAndProtectedWhileReferenced(t *testing.T) {
	s := definitionServer(t)
	definitionRequest(t, s, http.MethodPut, "/api/v1/parameters/region?allowMissing=true", map[string]string{"value": "eu-west\nsecond line"}, http.StatusNoContent)
	var parameter access.Parameter
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/parameters/region", nil, http.StatusOK), &parameter); err != nil {
		t.Fatal(err)
	}
	if parameter.Value != "eu-west\nsecond line" {
		t.Fatalf("value not returned in full: %+v", parameter)
	}
	var page []access.ParameterMetadata
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/parameters?name=egi", nil, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Name != "region" {
		t.Fatalf("filtered listing=%+v", page)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/parameters/absent", nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodPut, "/api/v1/parameters/%20padded%20", map[string]string{"value": "x"}, http.StatusBadRequest)

	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = parameterWorkflow("region")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodDelete, "/api/v1/parameters/region", nil, http.StatusConflict)
	pruned := decode[api.ConfigurationResult](t, definitionRequest(t, s, http.MethodPost, "/api/v1/configuration:apply", api.ConfigurationApply{
		Prune: true, Files: map[string]string{"parameters.yaml": "type: parameters\nparameters: {}\n"},
	}, http.StatusOK))
	if len(pruned.Changes) == 0 || pruned.Changes[0].Change != configfiles.Kept || !slices.Equal(pruned.Changes[0].UsedBy, []string{"workflows/build"}) {
		t.Fatalf("pruning a used parameter = %+v", pruned.Changes)
	}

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
	if err := s.vault.DeleteParameter(t.Context(), "region"); !errors.Is(err, access.ErrParameterInUse) || !strings.Contains(err.Error(), run.ID) {
		t.Fatalf("run snapshot not protected: %v", err)
	}
	if err := s.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	definitionRequest(t, s, http.MethodDelete, "/api/v1/parameters/region", nil, http.StatusNoContent)
	// A definition naming a deleted parameter can no longer be published.
	draft = createDraft(t, s)
	draft.Definitions.Workflows["build"] = parameterWorkflow("region")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
}

// testRoles resolves one custom role, the way a real installation resolves
// custom grants outside the builtin role table.
type testRoles struct {
	api.Roles
	granted []access.Permission
	limited []access.Grant
}

func (r testRoles) ResolveGrants(context.Context, []access.Assignment) ([]access.Grant, error) {
	return append([]access.Grant{{Permissions: r.granted}}, r.limited...), nil
}

type customRoleAuthenticator struct{}

func (customRoleAuthenticator) Identify(_ context.Context, token, origin string) (access.Caller, error) {
	if token != "test-operator" {
		return access.Caller{}, api.Refuse(api.Forbidden, "invalid fixture credential")
	}
	return access.Caller{ID: "editor", Roles: access.Everywhere("config-editor"), Proof: access.ByServiceToken, Origin: origin}, nil
}

func TestParameters_PublicationUsesResolvedPermissions(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish, access.ParametersUpdate}
	for _, tc := range []struct {
		name    string
		granted []access.Permission
		want    int
	}{
		{"custom role grants parameters.get", append(editing, access.ParametersGet), http.StatusOK},
		{"custom role without parameters.get", editing, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := definitionServer(t, func(o *api.Options) {
				o.Authenticator = customRoleAuthenticator{}
				o.Roles = testRoles{granted: tc.granted}
			})
			definitionRequest(t, s, http.MethodPut, "/api/v1/parameters/region?allowMissing=true", map[string]string{"value": "eu-west"}, http.StatusNoContent)
			draft := createDraft(t, s)
			draft.Definitions.Workflows["build"] = parameterWorkflow("region")
			definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, tc.want)
		})
	}
}

// A role limited to a prefix publishes definitions that read the parameters
// under it, and no other.
func TestParameters_PublicationComparesNamesWithTheCondition(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate}
	s := definitionServer(t, func(o *api.Options) {
		o.Authenticator = customRoleAuthenticator{}
		o.Roles = testRoles{granted: editing, limited: []access.Grant{{
			Assignment:  access.Assignment{Condition: access.Condition{Prefix: "build-"}},
			Permissions: []access.Permission{access.ParametersGet},
		}}}
	})
	for name, want := range map[string]int{"build-region": http.StatusOK, "region": http.StatusForbidden} {
		draft := createDraft(t, s)
		draft.Definitions.Workflows["build"] = parameterWorkflow(name)
		definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, want)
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
			spec := parameterWorkflow("unused")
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

func TestParameters_OnDemandReadsAuthorizedNamesOnly(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	for name, value := range map[string]string{"on-demand": "eu-west", "injected": "eu-central", "other": "us-east"} {
		if err := s.vault.PutParameter(t.Context(), name, value, "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	job := runningJob(t, s, "parameters", objects.Access{Read: objects.ReadAccess{Parameters: []string{"on-demand"}}})
	attempt, err := s.engine.GetJobRun(t.Context(), job.Execution)
	if err != nil {
		t.Fatal(err)
	}
	attempt.ID = "injected-attempt"
	attempt.Spec.Attempt = 2
	attempt.Spec.Job.Access = objects.Access{}
	attempt.Spec.Job.Parameters = map[string]string{"REGION": "injected"}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	port := &jobsPort{server: s}
	for _, tc := range []struct{ id, name, want string }{{job.Execution, "on-demand", "eu-west"}, {attempt.ID, "injected", "eu-central"}} {
		got, err := port.ReadParameter(t.Context(), tc.id, tc.name)
		if err != nil || got != tc.want {
			t.Fatalf("read authorized parameter: %q, %v", got, err)
		}
	}
	for _, name := range []string{"other", "injected", "missing"} {
		var failure *api.Failure
		if _, err := port.ReadParameter(t.Context(), job.Execution, name); !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
			t.Fatalf("read %s: %v", name, err)
		}
	}
}

func TestParameters_ManifestDeliversFilesAndEnvironmentWithoutMasking(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	putTestSecrets(t, s, map[string]string{"deploy": "private-deploy-value"})
	if err := s.vault.PutParameter(t.Context(), "region", "eu-west", "operator", true); err != nil {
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
	attempt.Spec.Job.Parameters = map[string]string{"REGION": "region"}
	attempt.Spec.Job.SecretFiles = []definitions.SecretFile{{Secret: "deploy", Path: "~/.token"}}
	attempt.Spec.Job.ParameterFiles = []definitions.ParameterFile{{Parameter: "region", Path: "~/.region"}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	manifest, err := (&jobsPort{server: s}).Manifest(t.Context(), attempt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"~/.gitconfig": "[user]\n  name = Demo\n", "empty": "", "~/.region": "eu-west"}; !maps.Equal(manifest.Files, want) {
		t.Fatalf("files = %v, want %v", manifest.Files, want)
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
// read the ones they reference or declare in access.read.variables. A
// parameter of the same name is another value.
func TestVariables_DefinitionsVariablesTravelWithTheVersion(t *testing.T) {
	s := definitionServer(t)
	s.launcher.lifetime, s.launcher.vault = t.Context(), s.vault
	for name, value := range map[string]string{"region": "eu-west", "channel": "#project"} {
		if err := s.vault.PutParameter(t.Context(), name, value, "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	spec := parameterWorkflow("region")
	variables := map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "unused": definitions.Plain("kept"), "on-demand": definitions.Plain("declared")}
	job := spec.Jobs["build"]
	job.Access.Read.Variables = []string{"on-demand"}
	job.Env["CHANNEL"] = api.WorkflowValue{Variable: new("channel")}
	job.Env["PROJECT_CHANNEL"] = api.WorkflowValue{Parameter: new("channel")}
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
	if err != nil || environment["CHANNEL"] != "#builds" || environment["REGION"] != "eu-west" || environment["PROJECT_CHANNEL"] != "#project" {
		t.Fatalf("environment = %v, %v", environment, err)
	}
	manifest, err := (&jobsPort{server: s}).Manifest(t.Context(), attempt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Files["~/.channel"] != "#builds" {
		t.Fatalf("files = %v", manifest.Files)
	}
	port := &jobsPort{server: s}
	for name, want := range map[string]string{"channel": "#builds", "on-demand": "declared"} {
		if got, err := port.ReadVariable(t.Context(), attempt.ID, name); err != nil || got != want {
			t.Fatalf("read %s = %q, %v", name, got, err)
		}
	}
	var failure *api.Failure
	for _, name := range []string{"unused", "region"} {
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
}

func TestVariables_DefinitionsVariablesNeedNoParameterAccess(t *testing.T) {
	editing := []access.Permission{access.DefinitionsGet, access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish}
	s := definitionServer(t, func(o *api.Options) {
		o.Authenticator = customRoleAuthenticator{}
		o.Roles = testRoles{granted: editing}
	})
	spec := parameterWorkflow("unused")
	spec.Jobs["build"].Env["REGION"] = api.WorkflowValue{Variable: new("channel")}
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = spec
	draft.Definitions.Variables = map[string]definitions.Variable{"channel": definitions.Plain("#builds")}
	definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK)
}

func TestParameterPrefixAcrossAPIAndConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fullRead bool
	}{
		{"limited reads", false},
		{"limited writes", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := []access.Permission{access.ParametersList, access.ParametersGet}
			write := []access.Permission{access.ParametersUpdate, access.ParametersDelete}
			roles := testRoles{limited: []access.Grant{{Assignment: access.Assignment{Condition: access.Condition{Prefix: "build-"}}, Permissions: append(write, read...)}}}
			if tc.fullRead {
				roles.granted = read
			}
			s := definitionServer(t, func(o *api.Options) {
				o.Authenticator = customRoleAuthenticator{}
				o.Roles = roles
			})
			for _, name := range []string{"build-url", "other"} {
				if err := s.vault.PutParameter(t.Context(), name, "original", "operator", true); err != nil {
					t.Fatal(err)
				}
			}
			request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": "type: parameters\nparameters: {build-url: changed}\n"}}
			if !tc.fullRead {
				for _, path := range []string{"/parameters", "/parameters?name=build-", "/parameters/other", "/configuration/files?subject=parameters", "/configuration:export"} {
					definitionRequest(t, s, http.MethodGet, "/api/v1"+path, nil, http.StatusForbidden)
				}
				var page []access.ParameterMetadata
				if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/parameters?prefix=build-", nil, http.StatusOK), &page); err != nil || len(page) != 1 || page[0].Name != "build-url" {
					t.Fatalf("page %v: %v", page, err)
				}
				request.DryRun = true
				definitionRequest(t, s, http.MethodPost, "/api/v1/configuration:apply", request, http.StatusForbidden)
				return
			}
			definitionRequest(t, s, http.MethodDelete, "/api/v1/parameters/other", nil, http.StatusForbidden)
			definitionRequest(t, s, http.MethodPut, "/api/v1/parameters/other", map[string]string{"value": "changed"}, http.StatusForbidden)
			request.Prune = true
			definitionRequest(t, s, http.MethodPost, "/api/v1/configuration:apply", request, http.StatusForbidden)
			if got, err := s.vault.GetParameter(t.Context(), "build-url"); err != nil || got.Value != "original" {
				t.Fatalf("partial update %v: %v", got, err)
			}
			request.Prune = false
			definitionRequest(t, s, http.MethodPost, "/api/v1/configuration:apply", request, http.StatusOK)
			request.Files["parameters.yaml"] = "type: parameters\nparameters: {other: changed}\n"
			definitionRequest(t, s, http.MethodPost, "/api/v1/configuration:apply", request, http.StatusForbidden)
		})
	}
}
