//go:build integration

package api_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// objectActivityLog replays a fixed list of object operations the way the
// real activity table does: newest first, filtered in the backend, and paged
// by a row id the caller passes back as Before.
type objectActivityLog struct {
	objectBackend
	items []objects.Operation
}

func (b *objectActivityLog) ObjectActivity(_ context.Context, filter objects.ActivityFilter) (objects.ActivityPage, error) {
	page := objects.ActivityPage{}
	for _, item := range b.items {
		switch {
		case item.RunID != filter.RunID,
			filter.Before > 0 && item.ID >= filter.Before,
			filter.JobRunID != "" && item.JobRunID != filter.JobRunID,
			filter.Operation != "" && item.Operation != filter.Operation,
			filter.Namespace != "" && item.Namespace != filter.Namespace,
			filter.Prefix != "" && !strings.HasPrefix(item.Key, filter.Prefix),
			filter.Text != "" && !strings.Contains(strings.ToLower(item.Key), strings.ToLower(filter.Text)):
			continue
		}
		written := item.Operation == "write" || item.Operation == "delete" || item.Operation == "rename" || item.Operation == "metadata"
		if (filter.Direction == "write" && !written) || (filter.Direction == "read" && written) {
			continue
		}
		if filter.Limit > 0 && len(page.Items) == filter.Limit {
			page.Next = page.Items[len(page.Items)-1].ID
			break
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}

func (b *objectActivityLog) ForgetRun(_ context.Context, runID string) error {
	b.items = slices.DeleteFunc(b.items, func(item objects.Operation) bool { return item.RunID == runID })
	return nil
}

func (b *objectActivityLog) ActivityVersion(context.Context, string, string, int64) (objects.Object, error) {
	return objects.Object{}, objects.ErrNotFound
}

func (b *objectActivityLog) OpenActivityVersion(context.Context, string, string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error) {
	return nil, objects.Object{}, objects.ErrNotFound
}

// runActivityAPI serves a run with two recorded object operations, one
// knowledge entry its job wrote and one memory.
func runActivityAPI(t *testing.T) (*api.Server, map[string]string) {
	t.Helper()
	log := &objectActivityLog{items: []objects.Operation{
		{ID: 3, RunID: "other-run", JobRunID: "attempt", Operation: "write", Namespace: "run/other-run/storage", Key: "private.txt", At: testTime},
		{ID: 2, RunID: "own-run", JobRunID: "attempt", Operation: "write", Namespace: "run/own-run/storage", Key: "notes/design.md", ETag: "v2", BeforeETag: "v1", At: testTime},
		{ID: 1, RunID: "own-run", JobRunID: "attempt", Operation: "read", Namespace: "run/own-run/storage", Key: "input/brief.txt", ETag: "v1", At: testTime},
	}}
	f := newCorpusAPI(t, func(o *api.Options) { o.Objects = log })
	f.granted.Write = objects.WriteAccess{Memory: true, Knowledge: []string{objects.Everything}}
	f.want(http.StatusCreated, "PUT", "job/knowledge/"+key64("summary"), copyBody("page", "the summary"), createOnly)
	f.want(http.StatusCreated, "PUT", "job/memory/"+key64("plan"), documentBody("the plan"), createOnly)
	return f.server, map[string]string{"Authorization": "Bearer the-key"}
}

// activityPage reads one page and returns its items and continuation.
func activityPage(t *testing.T, server *api.Server, operator map[string]string, query string) ([]map[string]any, string) {
	t.Helper()
	status, body := requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity"+query, "", operator)
	if status != 200 {
		t.Fatalf("GET activity%s: %d %+v", query, status, body)
	}
	items := []map[string]any{}
	for _, item := range body["items"].([]any) {
		items = append(items, item.(map[string]any))
	}
	next, _ := body["next"].(string)
	return items, next
}

// allActivity follows the continuation to the end, reporting every item and how
// many pages it took, so a test can tell an exhausted store from a truncated
// answer.
func allActivity(t *testing.T, server *api.Server, operator map[string]string, query string) ([]map[string]any, int) {
	t.Helper()
	all, pages, cursor := []map[string]any{}, 0, ""
	for {
		page := query
		if cursor != "" {
			page += "&cursor=" + cursor
		}
		items, next := activityPage(t, server, operator, page)
		all = append(all, items...)
		pages++
		if next == "" {
			return all, pages
		}
		cursor = next
		if pages > 20 {
			t.Fatalf("activity paging did not terminate: %d items", len(all))
		}
	}
}

func resourcesOf(items []map[string]any) []string {
	found := []string{}
	for _, item := range items {
		found = append(found, item["resource"].(string))
	}
	return found
}

// Objects and entries number their rows apart, so the route pages them in turn.
// A caller that follows next to the end sees every call once.
func TestRunActivitySpansEveryResource(t *testing.T) {
	server, operator := runActivityAPI(t)
	want := []string{"objects", "objects", "memory", "knowledge"}
	for limit, wantPages := range map[string]int{"1": 4, "50": 2} {
		items, pages := allActivity(t, server, operator, "?limit="+limit)
		if got := resourcesOf(items); !slices.Equal(got, want) || pages != wantPages {
			t.Fatalf("pages of %s: %v over %d pages, want %v over %d", limit, got, pages, want, wantPages)
		}
	}

	items, _ := allActivity(t, server, operator, "?limit=50")
	object, call := items[0], items[2]
	if object["objects"].(map[string]any)["namespace"] != "run/own-run/storage" || object["key"] != "notes/design.md" || object["entry"] != nil {
		t.Fatalf("object call: %+v", object)
	}
	entry, _ := call["entry"].(map[string]any)
	version, _ := entry["version"].(map[string]any)
	if version["item"] == "" || version["revision"] != float64(1) || entry["element"] != "ticket/one" || call["objects"] != nil || call["key"] != "plan" {
		t.Fatalf("memory call: %+v", call)
	}
	if call["jobRunId"] != "attempt" || call["operation"] != "write" || call["outcome"] != "retained" {
		t.Fatalf("memory call: %+v", call)
	}
}

// A filter only one kind of resource has selects that kind, and a cursor
// continues only the list that produced it.
func TestRunActivityFiltersSelectResources(t *testing.T) {
	server, operator := runActivityAPI(t)

	for resource, want := range map[string]int{"objects": 2, "knowledge": 1, "memory": 1} {
		items, _ := allActivity(t, server, operator, "?limit=50&resource="+resource)
		if len(items) != want {
			t.Fatalf("resource=%s: %v, want %d items", resource, resourcesOf(items), want)
		}
		for _, item := range items {
			if item["resource"] != resource {
				t.Fatalf("resource=%s returned %+v", resource, item)
			}
		}
	}

	if items, _ := allActivity(t, server, operator, "?limit=50&direction=write"); len(items) != 3 {
		t.Fatalf("direction=write: %v", resourcesOf(items))
	}
	if items, _ := allActivity(t, server, operator, "?limit=50&direction=read"); len(items) != 1 || items[0]["resource"] != "objects" {
		t.Fatalf("direction=read: %v", resourcesOf(items))
	}
	if items, _ := allActivity(t, server, operator, "?limit=50&jobRunId=attempt"); len(items) != 4 {
		t.Fatalf("jobRunId: %v", resourcesOf(items))
	}
	if items, _ := allActivity(t, server, operator, "?limit=50&jobRunId=other"); len(items) != 0 {
		t.Fatalf("foreign job: %v", resourcesOf(items))
	}
	if items, _ := allActivity(t, server, operator, "?limit=50&q=summary"); len(items) != 1 || items[0]["resource"] != "knowledge" {
		t.Fatalf("q: %v", resourcesOf(items))
	}

	if items, _ := allActivity(t, server, operator, "?limit=50&operation=write"); len(items) != 3 {
		t.Fatalf("operation=write: %v", resourcesOf(items))
	}
	if items, next := activityPage(t, server, operator, "?limit=50&prefix=notes/"); len(items) != 1 || next != "" {
		t.Fatalf("prefix: %v next=%q", resourcesOf(items), next)
	}
	// Asking for them alongside another resource is a contradiction.
	for _, query := range []string{"?operation=search&resource=objects", "?namespace=x&resource=memory", "?prefix=n&outcome=refused"} {
		if status, body := requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity"+query, "", operator); status != 400 {
			t.Fatalf("GET activity%s: %d %+v", query, status, body)
		}
	}

	// A cursor is bound to the filters it was produced under.
	_, cursor := activityPage(t, server, operator, "?limit=1&resource=objects")
	if cursor == "" {
		t.Fatal("no continuation to rebind")
	}
	for _, query := range []string{"?limit=1&resource=knowledge", "?limit=1", "?limit=1&resource=objects&direction=write"} {
		if status, body := requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity"+query+"&cursor="+cursor, "", operator); status != 400 {
			t.Fatalf("foreign cursor on %s: %d %+v", query, status, body)
		}
	}
}

func TestForgettingRunActivity(t *testing.T) {
	server, operator := runActivityAPI(t)
	if status, body := requestJSON(t, server, "DELETE", "/api/v1/runs/own-run/activity", "", operator); status != http.StatusNoContent {
		t.Fatalf("forget: %d %+v", status, body)
	}
	if items, _ := allActivity(t, server, operator, "?limit=50"); len(items) != 0 {
		t.Fatalf("still recorded: %+v", items)
	}
}
