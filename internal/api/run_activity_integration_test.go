//go:build integration

package api_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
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

// runActivityAPI serves a run that touched all three resources: two recorded
// object operations, one knowledge entry the worker published and one memory it
// wrote.
func runActivityAPI(t *testing.T) (*api.Server, map[string]string) {
	t.Helper()
	log := &objectActivityLog{items: []objects.Operation{
		{ID: 3, RunID: "other-run", JobRunID: "attempt", Operation: "write", Namespace: "run/other-run/storage", Key: "private.txt", At: testTime},
		{ID: 2, RunID: "own-run", JobRunID: "attempt", Operation: "write", Namespace: "run/own-run/storage", Key: "notes/design.md", ETag: "v2", BeforeETag: "v1", At: testTime},
		{ID: 1, RunID: "own-run", JobRunID: "attempt", Operation: "read", Namespace: "run/own-run/storage", Key: "input/brief.txt", ETag: "v1", At: testTime},
	}}
	server, signer, _ := knowledgeAPI(t, func(o *api.Options) { o.Objects = log })
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	worker := map[string]string{"Authorization": "Bearer " + token}
	entry := "/api/v1/jobRuns/attempt/knowledge/" + key64("summary") + "?scope=project&allowMissing=true"
	if status, body := requestJSON(t, server, "PUT", entry, `{"source":{"name":"ordos-board","id":"topic-1"},"mediaType":"text/plain","content":"Summary"}`, worker); status != 200 && status != 201 {
		t.Fatalf("publish knowledge entry: %d %+v", status, body)
	}
	memory := "/api/v1/jobRuns/attempt/memories/" + key64("plan") + "?scope=element&allowMissing=true"
	if status, body := requestJSON(t, server, "PUT", memory, `{"mediaType":"text/plain","content":"Plan"}`, worker); status != 200 && status != 201 {
		t.Fatalf("write memory: %d %+v", status, body)
	}
	return server, map[string]string{"Authorization": "Bearer the-key"}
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

// TestRunActivitySpansAllThreeResources checks that one route enumerates
// everything a run touched. The three stores number their own rows, so the
// route pages them in turn rather than merging them; a caller that follows
// `next` to the end still sees every operation exactly once, including across
// the boundary between two stores.
func TestRunActivitySpansAllThreeResources(t *testing.T) {
	server, operator := runActivityAPI(t)

	items, pages := allActivity(t, server, operator, "?limit=1")
	if got := resourcesOf(items); len(got) != 4 || got[0] != "objects" || got[1] != "objects" || got[2] != "knowledge" || got[3] != "memories" {
		t.Fatalf("one item per page: %v over %d pages", got, pages)
	}
	if pages != 4 {
		t.Fatalf("one item per page took %d pages for %d items", pages, len(items))
	}
	// The same rows, whatever the page size.
	whole, pages := allActivity(t, server, operator, "?limit=50")
	if len(whole) != 4 || pages != 3 {
		t.Fatalf("whole history: %v over %d pages", resourcesOf(whole), pages)
	}

	// Each half of an item is the part only its own store records, and
	// `resource` says which is present.
	object, item := whole[0], whole[2]
	if object["objects"].(map[string]any)["namespace"] != "run/own-run/storage" || object["key"] != "notes/design.md" || object["entry"] != nil {
		t.Fatalf("object item: %+v", object)
	}
	entry, ok := item["entry"].(map[string]any)
	entryID, _ := entry["entry"].(string)
	if !ok || entryID == "" || entry["revision"] != float64(1) || item["objects"] != nil || item["key"] != "summary" {
		t.Fatalf("knowledge entry item: %+v", item)
	}
	if item["jobRunId"] != "attempt" || item["operation"] == "" {
		t.Fatalf("knowledge entry attribution: %+v", item)
	}
}

// TestRunActivityFiltersSelectResources checks that the filters every store
// understands reach all three, that the objects-only filters narrow the answer
// to objects instead of silently dropping the other two, and that a cursor is
// refused under a different filter set.
func TestRunActivityFiltersSelectResources(t *testing.T) {
	server, operator := runActivityAPI(t)

	for resource, want := range map[string]int{"objects": 2, "knowledge": 1, "memories": 1} {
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

	// direction, jobRunId and q apply to all three stores.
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

	// An objects-only filter narrows the answer to objects: the answer ends
	// there rather than continuing into knowledge entries and memories.
	items, next := activityPage(t, server, operator, "?limit=50&operation=write")
	if len(items) != 1 || items[0]["resource"] != "objects" || next != "" {
		t.Fatalf("operation=write: %v next=%q", resourcesOf(items), next)
	}
	if items, next = activityPage(t, server, operator, "?limit=50&prefix=notes/"); len(items) != 1 || next != "" {
		t.Fatalf("prefix: %v next=%q", resourcesOf(items), next)
	}
	// Asking for them alongside another resource is a contradiction.
	for _, query := range []string{"?operation=write&resource=knowledge", "?namespace=x&resource=memories", "?prefix=n&resource=knowledge"} {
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

// TestRunActivityDeleteForgetsAllThreeAttributions checks the claim the DELETE
// description makes: it forgets the knowledge entry and memory attribution as well as
// the object attribution.
func TestRunActivityDeleteForgetsAllThreeAttributions(t *testing.T) {
	server, operator := runActivityAPI(t)
	if status, body := requestJSON(t, server, "DELETE", "/api/v1/runs/own-run/activity", "", operator); status != http.StatusNoContent {
		t.Fatalf("forget: %d %+v", status, body)
	}
	for _, resource := range []string{"objects", "knowledge", "memories"} {
		if items, _ := allActivity(t, server, operator, "?limit=50&resource="+resource); len(items) != 0 {
			t.Fatalf("%s still attributed: %+v", resource, items)
		}
	}

}

func TestRunActivityScopeFilter(t *testing.T) {
	server, headers := runActivityAPI(t)
	for _, tc := range []struct {
		resource, scope string
		want            int
	}{
		{"knowledge", "project", 1}, {"knowledge", "element", 0},
		{"memories", "element", 1}, {"memories", "project", 0},
	} {
		rows, _ := activityPage(t, server, headers, "?resource="+tc.resource+"&scope="+tc.scope)
		if len(rows) != tc.want {
			t.Fatalf("%s/%s: %+v", tc.resource, tc.scope, rows)
		}
	}
	// Run and workflow remain object scopes only.
	for _, resource := range []string{"knowledge", "memories"} {
		for _, scope := range []string{"run", "workflow"} {
			if status, body := requestJSON(t, server, "GET", "/api/v1/runs/own-run/activity?resource="+resource+"&scope="+scope, "", headers); status != 400 {
				t.Fatalf("%s/%s: %d %+v", resource, scope, status, body)
			}
		}
	}
}
