//go:build integration

package api_test

import (
	"strconv"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
)

func TestGlobalCorpusReadPermissions(t *testing.T) {
	_, _, backend := knowledgeAPI(t)
	scope := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "42"}
	publication := knowledge.Publication{Metadata: knowledge.Metadata{Title: "Original", Language: "fr", MediaType: "text/plain", Source: knowledge.Source{Name: "tracker", ID: "42"}}, Text: "ab🌍fin"}
	doc, err := backend.knowledge.Create(t.Context(), knowledge.Identity{Scope: scope, Key: "design"}, publication, "writer")
	if err != nil {
		t.Fatal(err)
	}
	publication.Title, publication.Language, publication.Text = "Current", "en", "current searchable"
	updatedDoc, err := backend.knowledge.Replace(t.Context(), doc.ID, doc.Revision, publication, "writer")
	if err != nil {
		t.Fatal(err)
	}
	memoryPublication := memories.Publication{Metadata: memories.Metadata{Title: "Original", Language: "fr", MediaType: "text/plain"}, Text: "ab🌍fin"}
	memory, err := backend.memories.Create(t.Context(), memories.Identity{Scope: scope, Key: "notes"}, memoryPublication, "writer")
	if err != nil {
		t.Fatal(err)
	}
	memoryPublication.Title, memoryPublication.Language, memoryPublication.Text = "Current", "en", "current searchable"
	updatedMemory, err := backend.memories.Replace(t.Context(), memory.ID, memory.Revision, memoryPublication, "writer")
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer the-key"}
	for _, test := range []struct {
		family, id                     string
		revision                       int64
		get, revisions, scoped, search access.Permission
	}{
		{"knowledge", doc.ID, updatedDoc.Entry.Revision, access.KnowledgeGet, access.KnowledgeRevisionsGet, access.ElementsKnowledgeGet, access.KnowledgeSearch},
		{"memories", memory.ID, updatedMemory.Memory.Revision, access.MemoriesGet, access.MemoriesRevisionsGet, access.ElementsMemoriesGet, access.MemoriesSearch},
	} {
		t.Run(test.family, func(t *testing.T) {
			base := "/api/v1/" + test.family + "/" + test.id
			current := knowledgeServerFor(t, backend, test.get)
			status, body := requestJSON(t, current, "GET", base, "", headers)
			if status != 200 || body["title"] != "Current" || body["revision"] != float64(test.revision) {
				t.Fatalf("current %d: %+v", status, body)
			}
			history := knowledgeServerFor(t, backend, test.revisions)
			revisionURL := base + "/revisions/1"
			status, body = requestJSON(t, history, "GET", revisionURL+"?limit=4", "", headers)
			page, _ := body["content"].(map[string]any)
			if status != 200 || body["title"] != "Original" || body["language"] != "fr" || page["content"] != "ab" || page["nextOffset"] != float64(2) {
				t.Fatalf("revision %d: %+v", status, body)
			}
			status, body = requestJSON(t, history, "GET", revisionURL+"?offset=2&limit=4", "", headers)
			page, _ = body["content"].(map[string]any)
			if status != 200 || page["content"] != "🌍" {
				t.Fatalf("revision page %d: %+v", status, body)
			}
			for _, denied := range []struct {
				permission access.Permission
				path       string
			}{
				{test.scoped, base}, {test.scoped, revisionURL}, {test.get, revisionURL}, {test.revisions, base},
			} {
				server := knowledgeServerFor(t, backend, denied.permission)
				if status, body := requestJSON(t, server, "GET", denied.path, "", headers); status != 403 {
					t.Fatalf("permission %s: %d %+v", denied.permission, status, body)
				}
			}
			for _, path := range []string{base + "/revisions/" + strconv.FormatInt(test.revision+1, 10), "/api/v1/" + test.family + "/missing/revisions/1"} {
				if status, body := requestJSON(t, history, "GET", path, "", headers); status != 404 {
					t.Fatalf("missing %d: %+v", status, body)
				}
			}
			if status, body := requestJSON(t, current, "GET", "/api/v1/"+test.family+"/missing", "", headers); status != 404 {
				t.Fatalf("missing current %d: %+v", status, body)
			}

			scoped := knowledgeServerFor(t, backend, test.scoped)
			if status, body := requestJSON(t, scoped, "POST", "/api/v1/"+test.family+":search", `{"query":"searchable","mode":"text"}`, headers); status != 403 {
				t.Fatalf("scoped search %d: %+v", status, body)
			}
			search := knowledgeServerFor(t, backend, test.search)
			status, body = requestJSON(t, search, "POST", "/api/v1/"+test.family+":search", `{"query":"searchable","mode":"text"}`, headers)
			results, _ := body["results"].([]any)
			if status != 200 || len(results) != 1 {
				t.Fatalf("global search %d: %+v", status, body)
			}
		})
	}
}
