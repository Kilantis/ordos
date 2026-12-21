package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

// presencePath is the presence of draft d1 unless a test names another draft.
const presencePath = "/api/v1/definitions/drafts/d1/presence"

// presenceDrafts knows the drafts d1 and d2.
type presenceDrafts struct{ api.DefinitionsDrafts }

func (presenceDrafts) GetDraft(_ context.Context, id string) (api.DefinitionsDraft, error) {
	if id != "d1" && id != "d2" {
		return api.DefinitionsDraft{}, definitions.ErrNoDraft
	}
	return api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: id}}, nil
}

// presenceServer serves presence with a clock the test sets through now.
func presenceServer(t *testing.T, f *testProject) (*api.Server, *time.Time) {
	t.Helper()
	now := testTime
	f.DefinitionsDrafts = presenceDrafts{}
	server, _ := newTestServer(t, f, func(options *api.Options) {
		options.Now = func() time.Time { return now }
	})
	return server, &now
}

func signalPresence(t *testing.T, server *api.Server, tab, open string) {
	t.Helper()
	body, err := json.Marshal(api.DraftPresenceSignal{Tab: tab, Open: open})
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := requestJSON(t, server, http.MethodPut, presencePath, string(body), operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("signal tab %s: %d, %v", tab, status, answer)
	}
}

func listPresence(t *testing.T, server *api.Server) api.DraftPresenceList {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, presencePath, nil)
	for name, value := range operatorHeaders() {
		request.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, request)
	if answer.Code != http.StatusOK {
		t.Fatalf("list presence: %d, %s", answer.Code, answer.Body)
	}
	var list api.DraftPresenceList
	if err := json.Unmarshal(answer.Body.Bytes(), &list); err != nil || list.Items == nil {
		t.Fatalf("list presence %s: %v", answer.Body, err)
	}
	return list
}

func TestDraftPresence_ListsTabsByIdentity(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleUser}}
	server, now := presenceServer(t, f)
	at := func(seconds int) time.Time { return testTime.Add(time.Duration(seconds) * time.Second) }

	f.callerID = "alice"
	signalPresence(t, server, "a1", "workflow:build")
	*now = at(10)
	signalPresence(t, server, "a2", "triggers")
	// Tab identifiers come from clients: bob's tab does not replace alice's.
	f.callerID = "bob"
	*now = at(20)
	signalPresence(t, server, "a1", "workflow:release")
	f.callerID = "alice"
	*now = at(30)
	signalPresence(t, server, "a1", "workflow:deploy")
	*now = at(40)

	want := api.DraftPresenceList{Items: []api.DraftPresence{
		{Identity: "alice", LastSeenAt: at(30), Tabs: []api.DraftPresenceTab{
			{Tab: "a1", Open: "workflow:deploy", LastSeenAt: at(30)},
			{Tab: "a2", Open: "triggers", LastSeenAt: at(10)},
		}},
		{Identity: "bob", LastSeenAt: at(20), Tabs: []api.DraftPresenceTab{
			{Tab: "a1", Open: "workflow:release", LastSeenAt: at(20)},
		}},
	}}
	if got := listPresence(t, server); !reflect.DeepEqual(got, want) {
		t.Fatalf("presence = %+v, want %+v", got, want)
	}
}

func TestDraftPresence_TabExpiresWithoutSignalFor75Seconds(t *testing.T) {
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}}
	server, now := presenceServer(t, f)
	signalPresence(t, server, "first", "triggers")
	*now = testTime.Add(30 * time.Second)
	signalPresence(t, server, "second", "")

	*now = testTime.Add(74 * time.Second)
	if items := listPresence(t, server).Items; len(items) != 1 || len(items[0].Tabs) != 2 {
		t.Fatalf("presence after 74 seconds = %+v, want both tabs", items)
	}
	*now = testTime.Add(75 * time.Second)
	items := listPresence(t, server).Items
	if len(items) != 1 || len(items[0].Tabs) != 1 || items[0].Tabs[0].Tab != "second" || !items[0].LastSeenAt.Equal(testTime.Add(30*time.Second)) {
		t.Fatalf("presence after 75 seconds = %+v, want the second tab alone", items)
	}
	*now = testTime.Add(105 * time.Second)
	if items := listPresence(t, server).Items; len(items) != 0 {
		t.Fatalf("presence after every tab expired = %+v", items)
	}
	// A later signal makes the tab present again.
	signalPresence(t, server, "first", "triggers")
	if items := listPresence(t, server).Items; len(items) != 1 || items[0].Tabs[0].Tab != "first" {
		t.Fatalf("presence after a new signal = %+v", items)
	}
}

func TestDraftPresence_NewTabReplacesTheOldestWhenFull(t *testing.T) {
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}}
	server, now := presenceServer(t, f)
	tab := func(index int) string { return fmt.Sprintf("tab%03d", index) }
	for index := range api.MaxDraftPresenceTabs {
		*now = testTime.Add(time.Duration(index) * time.Millisecond)
		signalPresence(t, server, tab(index), "")
	}
	// Refreshing a known tab removes nothing.
	*now = testTime.Add(time.Second)
	signalPresence(t, server, tab(0), "triggers")
	signalPresence(t, server, "extra", "")

	listed := map[string]bool{}
	for _, presence := range listPresence(t, server).Items {
		for _, signal := range presence.Tabs {
			listed[signal.Tab] = true
		}
	}
	if len(listed) != api.MaxDraftPresenceTabs || !listed[tab(0)] || listed[tab(1)] || !listed[tab(2)] || !listed["extra"] {
		t.Fatalf("%d tabs listed, tab000 %v, tab001 %v, extra %v; want the bound with tab001, the oldest, replaced",
			len(listed), listed[tab(0)], listed[tab(1)], listed["extra"])
	}
}

func TestDraftPresence_RefusesInvalidSignals(t *testing.T) {
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}}
	server, _ := presenceServer(t, f)
	for _, body := range []string{
		`{}`,
		`{"tab":""}`,
		`{"tab":"two words"}`,
		`{"tab":"` + strings.Repeat("a", 65) + `"}`,
		`{"tab":"a1","open":"line\nbreak"}`,
		`{"tab":"a1","open":"\u0085next line"}`,
		`{"tab":"a1","open":"` + strings.Repeat("a", 201) + `"}`,
	} {
		if status, answer := requestJSON(t, server, http.MethodPut, presencePath, body, operatorHeaders()); status != http.StatusUnprocessableEntity || answer["errorCode"] != string(api.InvalidArgument) {
			t.Errorf("signal %s: %d, %v; want a refusal", body, status, answer)
		}
	}
	if items := listPresence(t, server).Items; len(items) != 0 {
		t.Fatalf("refused signals recorded %+v", items)
	}
	signalPresence(t, server, "a1", "workflow:déploiement")
	if items := listPresence(t, server).Items; len(items) != 1 || items[0].Tabs[0].Open != "workflow:déploiement" {
		t.Fatalf("accepted signal = %+v", items)
	}
}

func TestDraftPresence_RequiresItsPermissions(t *testing.T) {
	for _, test := range []struct {
		name              string
		caller            *testProject
		signal, list      int
		signalPermission  string
		listingPermission string
	}{
		{name: "viewer", caller: &testProject{roles: []access.Role{access.RoleViewer}}, signal: http.StatusForbidden, list: http.StatusOK,
			signalPermission: string(access.DefinitionsDraftsUpdate)},
		{name: "no draft access", caller: &testProject{permissions: []access.Permission{access.DefinitionsGet}}, signal: http.StatusForbidden, list: http.StatusForbidden,
			signalPermission: string(access.DefinitionsDraftsUpdate), listingPermission: string(access.DefinitionsDraftsGet)},
		{name: "draft reader", caller: &testProject{permissions: []access.Permission{access.DefinitionsDraftsGet}}, signal: http.StatusForbidden, list: http.StatusOK,
			signalPermission: string(access.DefinitionsDraftsUpdate)},
		{name: "user", caller: &testProject{roles: []access.Role{access.RoleUser}}, signal: http.StatusNoContent, list: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.caller.authenticated, test.caller.callerID = true, "alice"
			server, _ := presenceServer(t, test.caller)
			status, body := requestJSON(t, server, http.MethodPut, presencePath, `{"tab":"a1"}`, operatorHeaders())
			if args, _ := body["args"].(map[string]any); status != test.signal || test.signalPermission != "" && args["permission"] != test.signalPermission {
				t.Errorf("signal: %d, %v; want %d", status, body, test.signal)
			}
			status, body = requestJSON(t, server, http.MethodGet, presencePath, "", operatorHeaders())
			if args, _ := body["args"].(map[string]any); status != test.list || test.listingPermission != "" && args["permission"] != test.listingPermission {
				t.Errorf("list: %d, %v; want %d", status, body, test.list)
			}
		})
	}
}

func TestDraftPresence_KeepsEachDraftsTabsApart(t *testing.T) {
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}}
	server, _ := presenceServer(t, f)
	signalPresence(t, server, "a1", "workflows")
	f.callerID = "bob"
	body := `{"tab":"b1","open":"triggers"}`
	if status, answer := requestJSON(t, server, http.MethodPut, "/api/v1/definitions/drafts/d2/presence", body, operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("signal on d2: %d, %v", status, answer)
	}
	if items := listPresence(t, server).Items; len(items) != 1 || items[0].Identity != "alice" {
		t.Fatalf("presence on d1 = %+v, want alice alone", items)
	}
	// Moving to another draft leaves the first one.
	f.callerID = "alice"
	if status, answer := requestJSON(t, server, http.MethodPut, "/api/v1/definitions/drafts/d2/presence", `{"tab":"a1"}`, operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("move to d2: %d, %v", status, answer)
	}
	if items := listPresence(t, server).Items; len(items) != 0 {
		t.Fatalf("presence on d1 after alice moved = %+v", items)
	}
	if status, _ := requestJSON(t, server, http.MethodPut, "/api/v1/definitions/drafts/gone/presence", `{"tab":"a1"}`, operatorHeaders()); status != http.StatusNotFound {
		t.Fatalf("signal on a missing draft: %d, want 404", status)
	}
}
