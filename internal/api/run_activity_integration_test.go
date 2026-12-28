//go:build integration

package api_test

import (
	"net/http"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// journal is a server whose job made one call to each kind of resource.
func journal(t *testing.T) *corpusAPI {
	t.Helper()
	f := newCorpusAPI(t)
	f.granted.Write = objects.WriteAccess{Files: true, Memory: true, Knowledge: []string{objects.Everything}}
	f.send(http.StatusCreated, "job/files/"+key64("notes/design.md"), "design", createOnly)
	f.want(http.StatusCreated, "PUT", "job/knowledge/"+key64("summary"), copyBody("page", "the summary"), createOnly)
	f.want(http.StatusCreated, "PUT", "job/memory/"+key64("plan"), documentBody("the plan"), createOnly)
	f.want(http.StatusNotFound, "GET", "job/scratch/"+key64("absent"), "")
	f.want(http.StatusOK, "GET", "job/files/"+key64("notes/design.md"), "")
	return f
}

// calls follows the list to its end and returns the calls as resource and
// operation, and the number of pages.
func (f *corpusAPI) list(query string) ([]string, int) {
	f.Helper()
	calls, pages := []string{}, 0
	for token := ""; ; {
		page := f.want(http.StatusOK, "GET", "runs/own-run/activity?"+query+"&pageToken="+token, "")
		for _, item := range page.body["items"].([]any) {
			call := item.(map[string]any)
			calls = append(calls, call["resource"].(string)+" "+call["operation"].(string))
		}
		pages++
		if token, _ = page.body["nextPageToken"].(string); token == "" {
			return calls, pages
		}
	}
}

func TestRunActivityIsOneList(t *testing.T) {
	f := journal(t)
	want := []string{"files read", "memory write", "knowledge write", "files write"}
	for size, wantPages := range map[string]int{"1": 4, "3": 2, "50": 1} {
		if got, pages := f.list("pageSize=" + size); !slices.Equal(got, want) || pages != wantPages {
			t.Errorf("pages of %s: %q over %d pages, want %q over %d", size, got, pages, want, wantPages)
		}
	}
	for query, want := range map[string][]string{
		"resource=files":            {"files read", "files write"},
		"resource=knowledge":        {"knowledge write"},
		"direction=write&q=SUM":     {"knowledge write"},
		"direction=read":            {"files read"},
		"operation=write&q=notes":   {"files write"},
		"prefix=notes/":             {"files read", "files write"},
		"key=plan":                  {"memory write"},
		"api=standard":              {},
		"outcome=refused":           {},
		"jobRunId=attempt&key=plan": {"memory write"},
		"jobRunId=other":            {},
	} {
		if got, _ := f.list(query); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}

	items := f.want(http.StatusOK, "GET", "runs/own-run/activity", "").body["items"].([]any)
	memory := items[1].(map[string]any)
	version, _ := memory["version"].(map[string]any)
	if memory["jobRunId"] != "attempt" || memory["api"] != "context" || memory["outcome"] != "retained" || memory["element"] != "ticket/one" || memory["key"] != "plan" || version["revision"] != float64(1) {
		t.Fatalf("memory call %v", memory)
	}
	if got, _ := f.list("item=" + version["item"].(string)); !slices.Equal(got, []string{"memory write"}) {
		t.Errorf("calls to the entry: %q", got)
	}
	if entry := f.want(http.StatusOK, "GET", "runs/own-run/activity/entries/"+version["item"].(string)+"/revisions/1", ""); entry.body["content"] != "the plan" {
		t.Errorf("recorded entry %v", entry.body)
	}
	f.want(http.StatusNotFound, "GET", "runs/own-run/activity/entries/"+version["item"].(string)+"/revisions/2", "")

	token := f.want(http.StatusOK, "GET", "runs/own-run/activity?pageSize=1&resource=files", "").body["nextPageToken"].(string)
	for _, query := range []string{"resource=knowledge&", "", "resource=files&direction=write&"} {
		f.want(http.StatusBadRequest, "GET", "runs/own-run/activity?"+query+"pageToken="+token, "")
	}
	f.want(http.StatusUnprocessableEntity, "GET", "runs/own-run/activity?resource=objects", "")
	f.want(http.StatusNotFound, "GET", "runs/missing/activity", "")
	f.want(http.StatusNotFound, "DELETE", "runs/missing/activity", "")

	f.want(http.StatusNoContent, "DELETE", "runs/own-run/activity", "")
	if got, _ := f.list(""); len(got) != 0 {
		t.Errorf("still recorded: %q", got)
	}
}

func TestRunActivityOfOneStepEntry(t *testing.T) {
	f := journal(t)
	f.project.runs["other"] = workflow.Run{ID: "other"}
	f.project.attempts = []api.JobRun{
		{ID: "first", RunID: "own-run", StepName: "review", StepEntry: 1},
		{ID: "attempt", RunID: "own-run", StepName: "review", StepEntry: 3},
		{ID: "elsewhere", RunID: "other", StepName: "review", StepEntry: 1},
	}
	for query, want := range map[string]int{"stepEntry=3": 4, "stepEntry=3&jobRunId=attempt": 4, "stepEntry=1": 0, "stepEntry=2": 0, "stepEntry=1&jobRunId=attempt": 0} {
		if got, _ := f.list(query); len(got) != want {
			t.Errorf("%s: %q, want %d calls", query, got, want)
		}
	}
	token := f.want(http.StatusOK, "GET", "runs/own-run/activity?pageSize=1&stepEntry=3", "").body["nextPageToken"].(string)
	f.want(http.StatusBadRequest, "GET", "runs/own-run/activity?stepEntry=1&pageToken="+token, "")
}
