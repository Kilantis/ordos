//go:build integration

package main

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// roleCallers authenticates people by the name of the role they hold.
type roleCallers struct{}

func (roleCallers) Identify(_ context.Context, token, _ string) (access.Caller, error) {
	return access.Caller{ID: token, Roles: access.Everywhere(access.Role(token)), Proof: access.ByServiceToken}, nil
}

// rolesServer declares a workflow whose jobs hold roles in a new draft.
func rolesServer(t *testing.T, workflowRoles, jobRoles []access.Assignment) (*server, api.DefinitionsDraft) {
	t.Helper()
	s := definitionServer(t, func(o *api.Options) { o.Authenticator = roleCallers{} })
	return s, declareRoles(t, s, workflowRoles, jobRoles)
}

func declareRoles(t *testing.T, s *server, workflowRoles, jobRoles []access.Assignment) api.DefinitionsDraft {
	t.Helper()
	draft := decode[api.DefinitionsDraft](t, call(t, s, "operator", "POST", "/api/v1/definitions/drafts", nil, http.StatusCreated))
	draft.Definitions.Workflows["nightly"] = withDescriptions(api.WorkflowSpec{
		Roles: workflowRoles,
		Steps: []api.WorkflowStep{{Name: "work", Jobs: []string{"import"}}},
		Jobs:  map[string]api.WorkflowJob{"import": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Roles: jobRoles}},
	})
	return decode[api.DefinitionsDraft](t, call(t, s, "operator", "PUT", "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK))
}

func roleChanges(t *testing.T, s *server, caller string, draft api.DefinitionsDraft) []access.RoleChange {
	t.Helper()
	return decode[api.DraftCheck](t, call(t, s, caller, "POST", "/api/v1/definitions/drafts/"+draft.ID+":validate", nil, http.StatusOK)).RoleChanges
}

func publishAs(t *testing.T, s *server, caller string, draft api.DefinitionsDraft, status int) string {
	t.Helper()
	return string(call(t, s, caller, "POST", "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, status))
}

func rolesOf(t *testing.T, s *server, principal string) []access.Assignment {
	t.Helper()
	bindings, err := s.identities.ReadBindingSet(t.Context(), access.BindingScope{Principal: principal}, "", 50)
	if err != nil && !errors.Is(err, access.ErrNoBinding) {
		t.Fatal(err)
	}
	var roles []access.Assignment
	for _, one := range bindings.Items {
		roles = append(roles, one.Roles...)
	}
	return roles
}

var (
	viewers = []access.Assignment{{Role: access.RoleViewer}}
	docs    = []access.Assignment{{Role: access.RoleUser, Condition: access.Condition{Prefix: "docs/"}}}
)

func TestPublicationSettlesJobRoles(t *testing.T) {
	s, draft := rolesServer(t, viewers, docs)
	want := []access.RoleChange{
		{Principal: "wf:nightly", Workflow: "nightly", Add: viewers, Remove: []access.Assignment{}},
		{Principal: "wf:nightly:import", Workflow: "nightly", Job: "import", Add: docs, Remove: []access.Assignment{}},
	}
	if got := roleChanges(t, s, "operator", draft); !reflect.DeepEqual(got, want) {
		t.Errorf("changes %+v, want %+v", got, want)
	}

	// Someone who may publish but not assign roles sees why, and publishes nothing.
	for _, change := range roleChanges(t, s, "user", draft) {
		if !strings.Contains(change.Refused, string(access.IAMBindingsUpdate)) {
			t.Errorf("%s: refused %q", change.Principal, change.Refused)
		}
	}
	if got := publishAs(t, s, "user", draft, http.StatusForbidden); !strings.Contains(got, "wf:nightly") || !strings.Contains(got, string(access.IAMBindingsUpdate)) {
		t.Errorf("refusal %s", got)
	}
	call(t, s, "operator", "GET", "/api/v1/definitions/workflows/nightly", nil, http.StatusNotFound)
	if got := rolesOf(t, s, "wf:nightly"); len(got) != 0 {
		t.Errorf("a refused publication left the roles %v", got)
	}

	publishAs(t, s, "operator", draft, http.StatusOK)
	if got := rolesOf(t, s, "wf:nightly:import"); !slices.Equal(got, docs) {
		t.Errorf("the job holds %v", got)
	}

	// Publishing the same roles needs no permission on them.
	draft = declareRoles(t, s, viewers, docs)
	if got := roleChanges(t, s, "user", draft); len(got) != 0 {
		t.Errorf("changes without a difference: %+v", got)
	}
	publishAs(t, s, "user", draft, http.StatusOK)

	// A role changed in IAM is set back by the next publication.
	extra := []access.Binding{{Principal: "wf:nightly", Roles: []access.Assignment{{Role: access.RoleOperator}}}}
	operator := access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator)}
	if err := s.identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "wf:nightly"}, access.BindingEdit{Add: extra}, operator); err != nil {
		t.Fatal(err)
	}
	draft = declareRoles(t, s, viewers, nil)
	want = []access.RoleChange{
		{Principal: "wf:nightly", Workflow: "nightly", Add: []access.Assignment{}, Remove: []access.Assignment{{Role: access.RoleOperator}}},
		{Principal: "wf:nightly:import", Workflow: "nightly", Job: "import", Add: []access.Assignment{}, Remove: docs},
	}
	if got := roleChanges(t, s, "operator", draft); !reflect.DeepEqual(got, want) {
		t.Errorf("changes %+v, want %+v", got, want)
	}
	publishAs(t, s, "operator", draft, http.StatusOK)
	if got := rolesOf(t, s, "wf:nightly"); !slices.Equal(got, viewers) || len(rolesOf(t, s, "wf:nightly:import")) != 0 {
		t.Errorf("roles after publication: %v", got)
	}
}

func TestDraftsRefuseRolesThatGrantNothing(t *testing.T) {
	for name, roles := range map[string][]access.Assignment{
		"unknown":   {{Role: "librarian"}},
		"no effect": {{Role: "watcher", Condition: access.Condition{Prefix: "docs/"}}},
		"twice":     {{Role: access.RoleViewer}, {Role: access.RoleViewer}},
	} {
		t.Run(name, func(t *testing.T) {
			s, draft := rolesServer(t, nil, roles)
			if err := s.identities.PutRole(t.Context(), access.CustomRole{Name: "watcher", Permissions: []access.Permission{access.RunsGet}}, true); err != nil {
				t.Fatal(err)
			}
			call(t, s, "operator", "POST", "/api/v1/definitions/drafts/"+draft.ID+":validate", nil, http.StatusBadRequest)
		})
	}
}

func TestJobCallsTheStandardAPIWithItsRoles(t *testing.T) {
	s, draft := rolesServer(t, viewers, docs)
	publishAs(t, s, "operator", draft, http.StatusOK)
	run := startRun(t, s, "nightly", "one")
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	entry := `{"summary":"A guide","source":{"name":"docs","id":"1"},"content":"Text"}`
	send := func(method, path, body string, status int) []byte {
		t.Helper()
		contentType := "application/json"
		if strings.Contains(path, "files/") {
			contentType = "application/octet-stream"
		}
		headers := []string{}
		if method == "PUT" {
			headers = append(headers, newFile)
		}
		return rawRequestAs(t, s, job.token, method, "/api/v1"+path, contentType, []byte(body), status, headers...)
	}
	principal := decode[api.Principal](t, send("GET", "/auth/me", "", http.StatusOK))
	if principal.ID != "wf:nightly:import" || principal.Proof != access.ByJobToken || !slices.Equal(principal.Roles, slices.Concat(docs, viewers)) {
		t.Errorf("the job is %+v", principal)
	}
	send("GET", "/runs/"+run.ID, "", http.StatusOK)
	send("POST", "/runs/"+run.ID+":stop", "", http.StatusForbidden)
	send("PUT", "/knowledge/"+key64("docs/guide"), entry, http.StatusCreated)
	send("PUT", "/knowledge/"+key64("notes/guide"), entry, http.StatusForbidden)
	send("PUT", "/knowledge/"+key64("docs/guide")+"/files/"+key64("a.svg"), "x", http.StatusCreated)
	send("PUT", "/contexts/ticket/two/files/"+key64("docs/plan.md"), "x", http.StatusCreated)
	send("GET", "/files?prefix=docs/", "", http.StatusOK)
	send("DELETE", "/iam/serviceAccounts/builder/keys/YQ", "", http.StatusForbidden)
	send("GET", "/runs/none", "", http.StatusNotFound)

	page, err := s.activity.List(t.Context(), activity.Filter{RunID: run.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, call := range page.Calls {
		if call.API != activity.Standard || call.JobRunID != job.attempt.ID {
			t.Errorf("recorded %+v", call)
		}
		line := strings.Join([]string{string(call.Resource), call.Operation, string(call.Outcome), call.Element, call.Key}, " ")
		if call.Version != nil {
			line += " revision"
		}
		got = append(got, line)
	}
	expectLines(t, "activity", got, []string{
		"api delete refused  DELETE /iam/serviceAccounts/builder/keys/YQ",
		"files list retained  docs/",
		"files write retained ticket/two docs/plan.md revision",
		"attachments write retained  docs/guide/a.svg revision",
		"api write refused  PUT /knowledge/notes/guide",
		"knowledge write retained  docs/guide revision",
		"api write refused  POST /runs/" + run.ID + ":stop",
		"api read retained  GET /runs/" + run.ID,
		"api read retained  GET /auth/me",
	})

	filtered := decode[struct {
		Items []activity.Call `json:"items"`
	}](t, call(t, s, "operator", "GET", "/api/v1/runs/"+run.ID+"/activity?resource=api", nil, http.StatusOK))
	if len(filtered.Items) != 5 {
		t.Errorf("filtered API calls: %+v", filtered.Items)
	}

	// Roles apply at once, and end with the job.
	if err := s.identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "wf:nightly"}, access.BindingEdit{Remove: []access.Binding{{Principal: "wf:nightly", Roles: viewers}}},
		access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatal(err)
	}
	send("GET", "/runs/"+run.ID, "", http.StatusForbidden)
	job.end(workflow.JobRunSucceeded)
	send("GET", "/auth/me", "", http.StatusForbidden)
}

func TestStandardJobCannotUseAuthenticatedRoutes(t *testing.T) {
	s, draft := rolesServer(t, nil, nil)
	publishAs(t, s, "user", draft, http.StatusOK)
	run := startRun(t, s, "nightly", "one")
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	rawRequestAs(t, s, job.token, "GET", "/api/v1/auth/me", "", nil, http.StatusForbidden)
}

func TestWorkflowRoleCeiling(t *testing.T) {
	s, draft := rolesServer(t, viewers, nil)
	role := access.CustomRole{Name: "publisher", Permissions: []access.Permission{access.DefinitionsDraftsUpdate, access.DefinitionsDraftsPublish, access.IAMBindingsUpdate}}
	if err := s.identities.PutRole(t.Context(), role, true); err != nil {
		t.Fatal(err)
	}
	changes := roleChanges(t, s, role.Name, draft)
	if len(changes) != 1 || changes[0].Refused == "" {
		t.Fatalf("missing ceiling refusal: %+v", changes)
	}
	publishAs(t, s, role.Name, draft, http.StatusForbidden)
	publishAs(t, s, "operator", draft, http.StatusOK)
	draft = declareRoles(t, s, nil, nil)
	publishAs(t, s, "user", draft, http.StatusForbidden)
	publishAs(t, s, role.Name, draft, http.StatusOK)
}

func TestPublicationKeepsUnchangedAssignmentAfterRoleEdit(t *testing.T) {
	limited := []access.Assignment{{Role: "reader", Condition: access.Condition{Prefix: "docs/"}}}
	s, draft := rolesServer(t, limited, nil)
	role := access.CustomRole{Name: "reader", Permissions: []access.Permission{access.KnowledgeGet}}
	if err := s.identities.PutRole(t.Context(), role, true); err != nil {
		t.Fatal(err)
	}
	publishAs(t, s, "operator", draft, http.StatusOK)
	role.Permissions = []access.Permission{access.RunsGet}
	if err := s.identities.PutRole(t.Context(), role, false); err != nil {
		t.Fatal(err)
	}
	draft = declareRoles(t, s, limited, nil)
	if changes := roleChanges(t, s, "user", draft); len(changes) != 0 {
		t.Fatalf("unexpected changes: %+v", changes)
	}
	publishAs(t, s, "user", draft, http.StatusOK)
}

func TestPublicationRollsBackRoleChangesIfVersionFails(t *testing.T) {
	s, draft := rolesServer(t, viewers, docs)
	recoverySQL(t, s.database, `CREATE TRIGGER refuse_version BEFORE INSERT ON ordos_definitions_versions BEGIN SELECT RAISE(ABORT, 'version unavailable'); END`)
	publishAs(t, s, "operator", draft, http.StatusInternalServerError)
	call(t, s, "operator", "GET", "/api/v1/definitions/workflows/nightly", nil, http.StatusNotFound)
	if len(rolesOf(t, s, "wf:nightly")) != 0 || len(rolesOf(t, s, "wf:nightly:import")) != 0 {
		t.Fatal("assignments survived a failed publication")
	}
	recoverySQL(t, s.database, "DROP TRIGGER refuse_version")
	publishAs(t, s, "operator", draft, http.StatusOK)
}

func TestPublicationMovesRolesWhenJobIsRenamed(t *testing.T) {
	s, draft := rolesServer(t, nil, docs)
	publishAs(t, s, "operator", draft, http.StatusOK)
	draft = declareRoles(t, s, nil, docs)
	spec := draft.Definitions.Workflows["nightly"]
	spec.Jobs["load"] = spec.Jobs["import"]
	delete(spec.Jobs, "import")
	spec.Steps[0].Jobs = []string{"load"}
	draft = decode[api.DefinitionsDraft](t, call(t, s, "user", "PUT", "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK))
	changes := roleChanges(t, s, "user", draft)
	if len(changes) != 2 || changes[0].Job != "import" || !slices.Equal(changes[0].Remove, docs) || changes[1].Job != "load" || !slices.Equal(changes[1].Add, docs) {
		t.Fatalf("job rename: %+v", changes)
	}
	publishAs(t, s, "user", draft, http.StatusForbidden)
	publishAs(t, s, "operator", draft, http.StatusOK)
	if len(rolesOf(t, s, "wf:nightly:import")) != 0 || !slices.Equal(rolesOf(t, s, "wf:nightly:load"), docs) {
		t.Fatal("roles did not follow the job")
	}
}

func TestJobStartsRunsOnlyWithPermission(t *testing.T) {
	for _, tc := range []struct {
		role   access.Role
		status int
	}{{access.RoleViewer, http.StatusForbidden}, {access.RoleUser, http.StatusCreated}} {
		t.Run(string(tc.role), func(t *testing.T) {
			s, draft := rolesServer(t, access.Everywhere(tc.role), nil)
			publishAs(t, s, "operator", draft, http.StatusOK)
			run := startRun(t, s, "nightly", "one")
			job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
			call(t, s, job.token, "POST", "/api/v1/runs", api.StartRun{Workflow: "nightly", Element: api.Element{Type: "ticket", ID: "two"}}, tc.status)
		})
	}
}
