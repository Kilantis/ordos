//go:build integration

package api_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestActivityRespectsConfiguredPageSize(t *testing.T) {
	server, _, backend := knowledgeAPI(t)
	backend.limits.ListItems = 1
	scope := corpus.Scope{Kind: corpus.ProjectScope}
	for _, key := range []string{"first", "second"} {
		_, err := backend.knowledge.WithActor("own-run", "job").Create(t.Context(), knowledge.Identity{Scope: scope, Key: key}, knowledge.Publication{Metadata: knowledge.Metadata{Title: key, Language: "en", MediaType: "text/plain", Source: knowledge.Source{Name: "tracker", ID: key}}, Text: key}, "job")
		if err != nil {
			t.Fatal(err)
		}
		_, err = backend.memories.WithActor("own-run", "job").Create(t.Context(), memories.Identity{Scope: scope, Key: key}, memories.Publication{Metadata: memories.Metadata{Title: key, Language: "en", MediaType: "text/plain"}, Text: key}, "job")
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, resource := range []string{"knowledge", "memories"} {
		items, next := activityPage(t, server, operatorHeaders(), "?resource="+resource)
		if len(items) != 1 || next == "" {
			t.Fatalf("%s page: %+v cursor %q", resource, items, next)
		}
		items, next = activityPage(t, server, operatorHeaders(), "?resource="+resource+"&cursor="+next)
		if len(items) != 1 || next != "" {
			t.Fatalf("%s continuation: %+v cursor %q", resource, items, next)
		}
	}
}

func TestActivityVersionResponses(t *testing.T) {
	_, _, backend := knowledgeAPI(t)
	scope := corpus.Scope{Kind: corpus.ProjectScope}
	doc, err := backend.knowledge.WithActor("own-run", "job").Create(t.Context(), knowledge.Identity{Scope: scope, Key: "doc"}, knowledge.Publication{Metadata: knowledge.Metadata{Title: "Knowledge entry", Language: "en", MediaType: "text/plain", Source: knowledge.Source{Name: "tracker", ID: "one"}}, Text: "Knowledge entry text"}, "job")
	if err != nil {
		t.Fatal(err)
	}
	mem, err := backend.memories.WithActor("own-run", "job").Create(t.Context(), memories.Identity{Scope: scope, Key: "memory"}, memories.Publication{Metadata: memories.Metadata{Title: "Memory", Language: "en", MediaType: "text/plain"}, Text: "Memory text"}, "job")
	if err != nil {
		t.Fatal(err)
	}
	project := &testProject{authenticated: true, permissions: []access.Permission{access.RunsActivityList, access.RunsActivityObjectsGet, access.RunsActivityKnowledgeGet, access.RunsActivityMemoriesGet}, runs: map[string]workflow.Run{"own-run": {ID: "own-run"}, "other-run": {ID: "other-run"}}}
	server, _ := newTestServer(t, project, func(o *api.Options) { o.Corpus = backend })
	headers := operatorHeaders()
	for _, tc := range []struct{ resource, field, id, text string }{{"knowledge", "entry", doc.ID, "Knowledge entry text"}, {"memories", "memory", mem.ID, "Memory text"}} {
		t.Run(tc.resource, func(t *testing.T) {
			items, _ := activityPage(t, server, headers, "?resource="+tc.resource)
			if len(items) != 1 {
				t.Fatalf("activity: %+v", items)
			}
			version := tc.id + "/revisions/1"
			path := "/api/v1/runs/own-run/activity/" + tc.resource + "/" + version
			status, body := requestJSON(t, server, "GET", path, "", headers)
			if status != 200 || body["content"] != tc.text {
				t.Fatalf("content: %d %+v", status, body)
			}
			metadata := body[tc.field].(map[string]any)
			if metadata["id"] != tc.id || metadata["language"] != "en" || metadata["revision"] != float64(1) {
				t.Fatalf("metadata: %+v", metadata)
			}
			otherResource := "knowledge"
			if tc.resource == "knowledge" {
				otherResource = "memories"
			}
			status, _ = requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity/"+otherResource+"/"+version, "", headers)
			if status != 404 {
				t.Fatalf("wrong resource: %d", status)
			}
			status, _ = requestJSON(t, server, "GET", "/api/v1/runs/other-run/activity/"+tc.resource+"/"+version, "", headers)
			if status != 404 {
				t.Fatalf("other run: %d", status)
			}
			status, _ = requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity/"+tc.resource+"/"+tc.id, "", headers)
			if status != 404 {
				t.Fatalf("current ID: %d", status)
			}
		})
	}
}
