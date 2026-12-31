//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/elements"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// intentDeclaration declares the counters and sections of intent elements.
func intentDeclaration(sections ...string) map[string]definitions.ElementDeclaration {
	declaration := definitions.ElementDeclaration{Counters: []definitions.CounterDeclaration{
		{Key: "review-findings", Title: "Review findings", Mode: "sum"},
		{Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%"},
	}}
	for _, section := range sections {
		declaration.Sections = append(declaration.Sections, definitions.SectionDeclaration{Key: section, Title: strings.ToUpper(section[:1]) + section[1:]})
	}
	return map[string]definitions.ElementDeclaration{"intent": declaration}
}

func entriesTriggers() map[string]definitions.EndpointDeclaration {
	return map[string]definitions.EndpointDeclaration{"entries": {Source: definitions.EntriesSource, Triggers: map[string]hooks.Trigger{
		"merge-ready": {ElementType: "intent", Section: "merge-requests", On: "all-done"},
		"acceptance":  {ElementType: "intent", Entry: "business-acceptance", On: "changed", When: `body.author.kind == "person"`},
	}}}
}

func elementWorkflow(grants objects.Access, subscriptions ...api.TriggerSubscription) api.WorkflowSpec {
	return api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "work", Jobs: []string{"code"}}},
		Jobs:     map[string]api.WorkflowJob{"code": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: grants}},
		Triggers: subscriptions}
}

// publishElements publishes the definitions an element page relies on and
// returns the response status.
func publishElements(t *testing.T, s *server, declared map[string]definitions.ElementDeclaration, triggers map[string]definitions.EndpointDeclaration) []byte {
	t.Helper()
	draft := createDraft(t, s)
	draft.Definitions.Elements = declared
	draft.Definitions.Triggers = triggers
	writer := objects.Access{Read: objects.ReadAccess{Entries: true}, Write: objects.WriteAccess{Entries: true, Element: true}}
	draft.Definitions.Workflows = map[string]api.WorkflowSpec{
		"development": elementWorkflow(writer),
		"announce":    elementWorkflow(objects.Access{}, api.TriggerSubscription{Endpoint: "entries", Trigger: "merge-ready"}),
		"merge":       elementWorkflow(objects.Access{}, api.TriggerSubscription{Endpoint: "entries", Trigger: "acceptance"}),
	}
	draft = saveDraft(t, s, draft)
	request := "/api/v1/definitions/drafts/" + draft.ID + ":publish?etag=" + draft.ETag
	return call(t, s, "test-operator", http.MethodPost, request, nil, publishStatus(declared, triggers))
}

// publishStatus is OK unless the definitions name what they do not declare.
func publishStatus(declared map[string]definitions.ElementDeclaration, triggers map[string]definitions.EndpointDeclaration) int {
	for _, trigger := range triggers["entries"].Triggers {
		declaration, known := declared[trigger.ElementType]
		if !known || (trigger.Section != "" && !declaration.DeclaresSection(trigger.Section)) {
			return http.StatusBadRequest
		}
	}
	return http.StatusOK
}

// runsOf returns the runs of a workflow for intent/element, oldest first.
func runsOf(t *testing.T, s *server, workflowID, element string) []workflow.Run {
	t.Helper()
	page, err := s.engine.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: workflowID, Element: &workflow.Element{Type: "intent", ID: element}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

// Publication refuses an entries trigger naming an element type or section
// the project does not declare, and a counter declared in two modes.
func TestElementDeclarations_PublicationRefusesUndeclaredNames(t *testing.T) {
	s := elementServer(t)
	undeclaredSection := entriesTriggers()
	undeclaredSection["entries"].Triggers["merge-ready"] = hooks.Trigger{ElementType: "intent", Section: "reviews", On: "all-done"}
	if body := publishElements(t, s, intentDeclaration("merge-requests"), undeclaredSection); !strings.Contains(string(body), "triggers.entries.triggers.merge-ready.section") {
		t.Fatalf("refusal = %s", body)
	}
	undeclaredType := entriesTriggers()
	undeclaredType["entries"].Triggers["acceptance"] = hooks.Trigger{ElementType: "gitlab-mr", Entry: "business-acceptance", On: "changed"}
	if body := publishElements(t, s, intentDeclaration("merge-requests"), undeclaredType); !strings.Contains(string(body), "triggers.entries.triggers.acceptance.elementType") {
		t.Fatalf("refusal = %s", body)
	}
	conflicting := intentDeclaration("merge-requests")
	conflicting["gitlab-mr"] = definitions.ElementDeclaration{Counters: []definitions.CounterDeclaration{{Key: "coverage", Title: "Coverage", Mode: "sum"}}}
	draft := createDraft(t, s)
	draft.Definitions.Elements = conflicting
	draft = saveDraft(t, s, draft)
	if body := call(t, s, "test-operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest); !strings.Contains(string(body), "mode last, as element type gitlab-mr declares") && !strings.Contains(string(body), "mode sum, as element type") {
		t.Fatalf("refusal = %s", body)
	}
	mixed := entriesTriggers()
	withPath := mixed["entries"]
	withPath.Path = "/api/v1/hooks/entries"
	mixed["entries"] = withPath
	draft = createDraft(t, s)
	draft.Definitions.Elements, draft.Definitions.Triggers = intentDeclaration("merge-requests"), mixed
	draft = saveDraft(t, s, draft)
	call(t, s, "test-operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)
	publishElements(t, s, intentDeclaration("merge-requests"), entriesTriggers())
	published := decode[api.Definitions](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/definitions", nil, http.StatusOK))
	if len(published.Elements["intent"].Sections) != 1 || published.Triggers["entries"].Source != "entries" {
		t.Fatalf("published = %+v", published)
	}
}

// An entry in an undeclared section succeeds with a warning and appears
// under Other until its section is declared; declared counters show their
// latest value or total in order, and the others only in the statistics.
func TestElementDeclarations_SectionsCountersAndWarnings(t *testing.T) {
	s := elementServer(t)
	executions, err := executionstore.New(s.database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	s.executions = executions
	publishElements(t, s, intentDeclaration("merge-requests", "acceptance"), entriesTriggers())
	execution, token := elementJob(t, s, "development", "acme-21")
	jobs := "/api/v1/jobRuns/" + execution
	const element = "/api/v1/elements/intent/acme-21"

	written := decode[api.EntryView](t, call(t, s, token, http.MethodPut, jobs+"/entries/link-allure", map[string]any{"title": "Allure report", "section": "links", "link": "https://reports.example/acme-21/"}, http.StatusOK))
	if len(written.Warnings) != 1 || !strings.Contains(written.Warnings[0], "declares no section links") {
		t.Fatalf("warnings = %v", written.Warnings)
	}
	call(t, s, token, http.MethodPut, jobs+"/entries/business-acceptance", map[string]any{"title": "Business acceptance", "section": "acceptance", "state": "open", "who": "person"}, http.StatusOK)
	list := decode[api.EntryList](t, call(t, s, "test-viewer", http.MethodGet, element+"/entries", nil, http.StatusOK))
	if len(list.Sections) != 2 || list.Sections[0].Key != "merge-requests" || list.Sections[1].Key != "acceptance" {
		t.Fatalf("sections = %+v", list.Sections)
	}
	if len(list.Sections[0].Watchers) != 1 || list.Sections[0].Watchers[0].Trigger != "merge-ready" || list.Sections[0].Watchers[0].Workflows[0] != "announce" {
		t.Fatalf("section watchers = %+v", list.Sections[0].Watchers)
	}
	if list.Entries[1].Key != "business-acceptance" || len(list.Entries[1].Watchers) != 1 || list.Entries[1].Watchers[0].On != "changed" || list.Entries[0].Watchers != nil {
		t.Fatalf("entry watchers = %+v", list.Entries)
	}
	publishElements(t, s, intentDeclaration("merge-requests", "acceptance", "links"), entriesTriggers())
	list = decode[api.EntryList](t, call(t, s, "test-viewer", http.MethodGet, element+"/entries", nil, http.StatusOK))
	if len(list.Sections) != 3 || list.Sections[2].Key != "links" {
		t.Fatalf("sections after declaring links = %+v", list.Sections)
	}

	report := func(id byte, kind string, values map[string]float64) []string {
		t.Helper()
		body := map[string]any{"id": strings.Repeat(string(id), 32), kind: values}
		receipt := decode[struct{ Warnings []string }](t, call(t, s, token, http.MethodPost, jobs+"/usage", body, http.StatusOK))
		return receipt.Warnings
	}
	if warnings := report('a', "counts", map[string]float64{"review-findings": 2}); len(warnings) != 0 {
		t.Fatalf("a declared count warned: %v", warnings)
	}
	report('b', "counts", map[string]float64{"review-findings": 3})
	report('c', "values", map[string]float64{"coverage": 70})
	report('d', "values", map[string]float64{"coverage": 78.4})
	if warnings := report('e', "counts", map[string]float64{"mr-opened": 3, "coverage": 1}); len(warnings) != 2 || !strings.Contains(warnings[0], "in mode last") || !strings.Contains(warnings[1], "declares no counter mr-opened") {
		t.Fatalf("warnings = %v", warnings)
	}
	detail := decode[api.ElementDetail](t, call(t, s, "test-viewer", http.MethodGet, element, nil, http.StatusOK))
	if len(detail.Counters) != 2 || detail.Counters[0] != (api.Counter{Key: "review-findings", Title: "Review findings", Mode: "sum", Value: "5"}) ||
		detail.Counters[1] != (api.Counter{Key: "coverage", Title: "Coverage", Mode: "last", Unit: "%", Value: "78.4"}) {
		t.Fatalf("counters = %+v", detail.Counters)
	}
	stats := decode[struct {
		Counters []struct{ Key, Mode, Value string }
	}](t, call(t, s, "test-viewer", http.MethodGet, element+"/statistics", nil, http.StatusOK))
	got := []string{}
	for _, counter := range stats.Counters {
		got = append(got, counter.Key+" "+counter.Mode+" "+counter.Value)
	}
	if want := "coverage sum 1,coverage last 78.4,mr-opened sum 3,review-findings sum 5"; strings.Join(got, ",") != want {
		t.Fatalf("statistics counters = %v, want %s", got, want)
	}
}

// An all-done trigger fires once when the last open entry of its section is
// settled, whatever the element's status, and again after an entry is
// reopened and settled again. Delivering the same event twice starts one run.
func TestEntriesTriggers_AllDoneFiresOnSettlement(t *testing.T) {
	s := elementServer(t)
	publishElements(t, s, intentDeclaration("merge-requests", "acceptance"), entriesTriggers())
	execution, token := elementJob(t, s, "development", "acme-22")
	jobs := "/api/v1/jobRuns/" + execution
	put := func(key string, fields map[string]any) {
		t.Helper()
		call(t, s, token, http.MethodPut, jobs+"/entries/"+key, fields, http.StatusOK)
	}
	put("mr-client", map[string]any{"title": "client !12", "section": "merge-requests", "state": "open", "who": "ordos"})
	put("mr-server", map[string]any{"title": "server !8", "section": "merge-requests", "state": "open", "who": "ordos"})
	put("mr-notes", map[string]any{"title": "Release notes", "section": "merge-requests"})
	put("mr-client", map[string]any{"state": "done"})
	if runs := runsOf(t, s, "announce", "acme-22"); len(runs) != 0 {
		t.Fatalf("a section with an open entry fired: %+v", runs)
	}
	call(t, s, "test-operator", http.MethodPost, "/api/v1/elements/intent/acme-22:close", map[string]string{"note": "waiting"}, http.StatusOK)
	put("mr-server", map[string]any{"state": "failed", "detail": "refused in review"})
	runs := runsOf(t, s, "announce", "acme-22")
	if len(runs) != 1 {
		t.Fatalf("announce runs = %d, want one when the last entry settled", len(runs))
	}
	input := runs[0].Spec.Events[0]
	if input.Source.Kind != "entries" || input.Source.Endpoint != "entries" || input.Source.Trigger != "merge-ready" {
		t.Fatalf("input = %+v", input)
	}
	var event elements.TriggerEvent
	if err := json.Unmarshal([]byte(input.Content), &event); err != nil {
		t.Fatal(err)
	}
	if event.Element.ID != "acme-22" || event.Entry.Key != "mr-server" || event.Entry.Before.State != "open" || event.Entry.After.State != "failed" ||
		event.Author.Workflow != "development" || len(event.Entries) != 2 {
		t.Fatalf("event = %+v", event)
	}
	put("mr-server", map[string]any{"state": "failed"})
	put("mr-notes", map[string]any{"detail": "drafted"})
	if runs = runsOf(t, s, "announce", "acme-22"); len(runs) != 1 {
		t.Fatalf("an unchanged section fired again: %d runs", len(runs))
	}
	put("mr-client", map[string]any{"state": "open"})
	put("mr-client", map[string]any{"state": "cancelled"})
	if runs = runsOf(t, s, "announce", "acme-22"); len(runs) != 2 {
		t.Fatalf("announce runs = %d, want a second one after a reopen and a new settlement", len(runs))
	}
	origins := decode[struct {
		Runs []struct {
			Workflow string
			Origin   map[string]any
		}
	}](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements/intent/acme-22/runs", nil, http.StatusOK))
	if origins.Runs[0].Workflow != "announce" || origins.Runs[0].Origin["kind"] != "entries" || origins.Runs[0].Origin["trigger"] != "merge-ready" {
		t.Fatalf("origin = %+v", origins.Runs[0])
	}

	endpoints, err := s.entriesEndpoints(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again := elementstore.TriggerCall{ID: "entries-delivered-twice", ElementType: "intent", ElementID: "acme-22", Endpoint: "entries",
		Body: []byte(`{}`), Fired: map[string][]byte{"merge-ready": []byte(runs[1].Spec.Events[0].Content)}, At: runs[1].Spec.Events[0].At}
	for range 2 {
		if retry, err := s.deliverEntryCall(t.Context(), endpoints, again); retry || err != nil {
			t.Fatalf("retry %v, error %v", retry, err)
		}
	}
	if runs = runsOf(t, s, "announce", "acme-22"); len(runs) != 3 {
		t.Fatalf("delivering a call twice started %d runs, want one more", len(runs)-2)
	}
}

// A changed trigger fires at each change of its entry; its when expression
// keeps a person's decision and drops the job's writes. The call history
// shows each change with the trigger's result, like a webhook call.
func TestEntriesTriggers_ChangedFiltersWithWhen(t *testing.T) {
	s := elementServer(t)
	publishElements(t, s, intentDeclaration("merge-requests", "acceptance"), entriesTriggers())
	execution, token := elementJob(t, s, "development", "acme-23")
	entry := "/api/v1/jobRuns/" + execution + "/entries/business-acceptance"
	call(t, s, token, http.MethodPut, entry, map[string]any{"title": "Business acceptance", "section": "acceptance", "state": "open", "who": "person"}, http.StatusOK)
	ready := decode[api.EntryView](t, call(t, s, token, http.MethodPut, entry, map[string]any{"detail": "Ready for review"}, http.StatusOK))
	if runs := runsOf(t, s, "merge", "acme-23"); len(runs) != 0 {
		t.Fatalf("a job's write passed the when expression: %d runs", len(runs))
	}
	call(t, s, "test-approver", http.MethodPost, "/api/v1/elements/intent/acme-23/entries/business-acceptance:refuse", map[string]string{"expectedVersion": ready.Version, "comment": "Dates use the US format"}, http.StatusOK)
	runs := runsOf(t, s, "merge", "acme-23")
	if len(runs) != 1 {
		t.Fatalf("merge runs = %d, want one for the refusal", len(runs))
	}
	var event elements.TriggerEvent
	if err := json.Unmarshal([]byte(runs[0].Spec.Events[0].Content), &event); err != nil {
		t.Fatal(err)
	}
	if event.Action != elements.EntryRefused || event.Comment != "Dates use the US format" || event.Author != elements.PersonAuthor("lea") ||
		event.Entry.After.State != "failed" || event.On != "changed" {
		t.Fatalf("event = %s", fmt.Sprint(event))
	}
	history := decode[struct{ Calls []api.TriggerCall }](t, call(t, s, "test-operator", http.MethodGet, "/api/v1/triggers/calls?limit=10", nil, http.StatusOK))
	var acceptance []bool
	for _, received := range history.Calls {
		if received.Endpoint != "entries" || received.Path != "" {
			t.Fatalf("call = %+v, want the entries definition without a path", received)
		}
		for _, result := range received.Triggered {
			if result.Trigger == "acceptance" {
				acceptance = append(acceptance, result.Matched && result.Run != "")
			}
		}
	}
	if fmt.Sprint(acceptance) != "[true false false]" {
		t.Fatalf("acceptance results, newest first = %v, want the refusal only", acceptance)
	}
}

// A call whose subscribing workflow is refused, or whose definition is gone,
// is recorded with the fault and not retried.
func TestEntriesTriggers_RefusedCallsAreNotRetried(t *testing.T) {
	s := elementServer(t)
	publishElements(t, s, intentDeclaration("merge-requests", "acceptance"), entriesTriggers())
	endpoints, err := s.entriesEndpoints(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := hooks.CompileEntries("entries", entriesTriggers()["entries"].Triggers, func(string, string) []hooks.Subscription {
		return []hooks.Subscription{{Workflow: "unpublished"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	endpoints["entries"] = compiledEntries{endpoint: compiled}
	refused := elementstore.TriggerCall{ID: "entries-refused", ElementType: "intent", ElementID: "acme-24", Endpoint: "entries",
		Body: []byte(`{}`), Fired: map[string][]byte{"merge-ready": []byte(`{}`)}}
	if retry, err := s.deliverEntryCall(t.Context(), endpoints, refused); retry || err == nil {
		t.Fatalf("retry %v, error %v; want a recorded refusal", retry, err)
	}
	missing := refused
	missing.Endpoint = "removed"
	if retry, err := s.deliverEntryCall(t.Context(), endpoints, missing); retry || err == nil {
		t.Fatalf("retry %v, error %v; want a recorded fault for a removed definition", retry, err)
	}
	history := decode[struct{ Calls []api.TriggerCall }](t, call(t, s, "test-operator", http.MethodGet, "/api/v1/triggers/calls?result=fault", nil, http.StatusOK))
	if len(history.Calls) != 2 || history.Calls[0].Fault != "the trigger definition no longer exists" || !strings.Contains(history.Calls[1].Triggered[1].Fault, "workflow") {
		t.Fatalf("faults = %+v", history.Calls)
	}
}

// A published entry declaration reaches an element at its run, from the
// project, and fires the triggers watching it like any new entry.
func TestElementDeclarations_DeclaredEntriesReachTheRunsElement(t *testing.T) {
	s := elementServer(t)
	declared := intentDeclaration("merge-requests", "acceptance")
	intent := declared["intent"]
	intent.Entries = []definitions.EntryDeclaration{{Key: "business-acceptance", Title: "Business acceptance", Section: "acceptance", State: "open", Who: "person"}}
	declared["intent"] = intent
	triggers := entriesTriggers()
	triggers["entries"].Triggers["acceptance"] = hooks.Trigger{ElementType: "intent", Entry: "business-acceptance", On: "changed", When: `body.action == "created"`}
	publishElements(t, s, declared, triggers)
	elementJob(t, s, "development", "acme-25")
	list := decode[api.EntryList](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements/intent/acme-25/entries", nil, http.StatusOK))
	if len(list.Entries) != 1 || list.Entries[0].Key != "business-acceptance" || list.Entries[0].UpdatedBy != elements.OrdosAuthor() || !list.Entries[0].AwaitsPerson() {
		t.Fatalf("entries = %+v", list.Entries)
	}
	s.deliverElementEvents(t.Context())
	if runs := runsOf(t, s, "merge", "acme-25"); len(runs) != 1 {
		t.Fatalf("merge runs = %d, want one for the declared entry's creation", len(runs))
	}

	undeclared := intentDeclaration("merge-requests", "acceptance")
	intent = undeclared["intent"]
	intent.Entries = []definitions.EntryDeclaration{{Key: "notes", Title: "Notes", Section: "links"}}
	undeclared["intent"] = intent
	draft := createDraft(t, s)
	draft.Definitions.Elements, draft.Definitions.Triggers = undeclared, entriesTriggers()
	draft = saveDraft(t, s, draft)
	refusal := call(t, s, "test-operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)
	if !strings.Contains(string(refusal), "elements.intent.entries[0].section") {
		t.Fatalf("refusal = %s", refusal)
	}
}
