//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/objects"
)

// A job labels an object it is already allowed to write, through the real
// worker routes; that write is an operation of its run like any other, and an
// operator reads both the label and its history back through the real
// operator routes.
func TestObjectMetadata_JobWriteReachesTheRunActivity(t *testing.T) {
	s := definitionServer(t)
	permissions := objects.Access{Write: objects.WriteAccess{Objects: []objects.Scope{objects.Element}}}
	job := resourceAttempt(t, s, "labelling", permissions, nil, false)
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Issue(access.Job{Execution: job.Execution, Run: job.Run, Element: job.Element, Step: job.Step, Name: job.Name}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	jobRequest := func(method, path, contentType string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}

	content := "/api/v1/jobRuns/" + job.Execution + "/objects/" + key64("notes/design.md") + "?scope=element"
	jobRequest(http.MethodPut, content+"&allowMissing=true", "application/octet-stream", []byte("first draft"), http.StatusOK)

	metadata := "/api/v1/jobRuns/" + job.Execution + "/objects/" + key64("notes/design.md") + "/metadata?scope=element"
	answer := jobRequest(http.MethodPatch, metadata, "application/json", []byte(`{"metadata":{"description":"the design","stage":"draft"}}`), http.StatusOK)
	var labelled objects.Object
	if err := json.Unmarshal(answer.Body.Bytes(), &labelled); err != nil {
		t.Fatal(err)
	}
	if labelled.Metadata["description"] != "the design" || labelled.Metadata["stage"] != "draft" {
		t.Fatalf("the write answered %+v", labelled.Metadata)
	}
	jobRequest(http.MethodPatch, metadata, "application/json", []byte(`{"remove":["stage"]}`), http.StatusOK)

	// The operator reads the object's labels through its own scope's route.
	body := definitionRequest(t, s, http.MethodGet, "/api/v1/elements/intent/labelling/objects/"+key64("notes/design.md")+"/metadata", nil, http.StatusOK)
	var read objects.Object
	if err := json.Unmarshal(body, &read); err != nil {
		t.Fatal(err)
	}
	if read.Metadata["description"] != "the design" || len(read.Metadata) != 1 {
		t.Fatalf("operator read %+v", read.Metadata)
	}

	// ... and finds the labelling among the run's recorded operations.
	type activityItem struct {
		ID      int64 `json:"id"`
		Objects struct {
			ID       string `json:"id"`
			Revision int64  `json:"revision"`
		} `json:"objects"`
		Operation string `json:"operation"`
		Key       string `json:"key"`
	}
	var page struct {
		Items []activityItem `json:"items"`
	}
	body = definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.Run+"/activity?resource=objects&operation=metadata", nil, http.StatusOK)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].Key != "notes/design.md" {
		t.Fatalf("the run's label writes = %+v", page.Items)
	}
	body = definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/objects/%s/revisions/%d/metadata", job.Run, page.Items[1].Objects.ID, page.Items[1].Objects.Revision), nil, http.StatusOK)
	var recorded objects.Object
	if err := json.Unmarshal(body, &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.Metadata["stage"] != "draft" {
		t.Fatalf("the first labelling recorded %+v, want the state it produced", recorded.Metadata)
	}

	// The listing reports labels on request, and filters on them.
	body = definitionRequest(t, s, http.MethodGet, "/api/v1/elements/intent/labelling/objects?includeMetadata=true&meta=description%3Dthe+design", nil, http.StatusOK)
	var listing objects.Page
	if err := json.Unmarshal(body, &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Items) != 1 || listing.Items[0].Metadata["description"] != "the design" {
		t.Fatalf("filtered listing = %+v", listing.Items)
	}
	body = definitionRequest(t, s, http.MethodGet, "/api/v1/elements/intent/labelling/objects?meta=description%3Dsomething+else", nil, http.StatusOK)
	if err := json.Unmarshal(body, &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Items) != 0 {
		t.Fatalf("a label nothing carries matched %+v", listing.Items)
	}
}

func TestWorkflowObjects_GroupedAssetsRespectMetadataFilters(t *testing.T) {
	s := definitionServer(t)
	catalog := workflowObjects{ObjectCatalog: s.objects, storage: workflowStorageNamespace("build"), assets: versionAssetsNamespace(1)}
	address := objects.Address{Namespace: catalog.assets, Key: "guide.md"}
	if _, err := s.objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("guide"), 5, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.objects.SetMetadata(t.Context(), address, map[string]string{"stage": "draft"}, objects.MetadataLimits{}, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		options objects.ListOptions
		want    int
	}{
		{"matching label", objects.ListOptions{Metadata: map[string]string{"stage": "draft"}}, 1},
		{"different label", objects.ListOptions{Metadata: map[string]string{"stage": "published"}}, 0},
		{"matching prefix", objects.ListOptions{MetaPrefixes: map[string]string{"stage": "dra"}}, 1},
		{"different prefix", objects.ListOptions{MetaPrefixes: map[string]string{"stage": "pub"}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.options.Limit, tc.options.Delimiter = 10, "/"
			page, err := catalog.List(t.Context(), catalog.storage, tc.options)
			if err != nil || len(page.Items) != 0 || len(page.Prefixes) != tc.want {
				t.Fatalf("filtered workflow listing = %+v, %v; want %d prefixes", page, err, tc.want)
			}
			if tc.want != 0 && page.Prefixes[0] != workflowAssetsFolder {
				t.Fatalf("asset prefix = %q", page.Prefixes[0])
			}
		})
	}
}
