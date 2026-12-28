//go:build integration

package hooks_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	lib "code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/repository/hooks"
)

// arrived uses a non-UTC offset to exercise timestamp normalization.
var arrived = time.Date(2026, 8, 30, 14, 5, 6, 123456789, time.FixedZone("elsewhere", 2*60*60))

// openTestDatabase opens and migrates a database. Reopening simulates another server.
func openTestDatabase(t *testing.T, path string) *db.Database {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("open database %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database %s: %v", path, err)
		}
	})
	name, schema, err := hooks.Schema()
	if err != nil {
		t.Fatalf("read hook schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("migrate database %s: %v", path, err)
	}
	return database
}

// newTestStore creates a received-hook store in an isolated database.
func newTestStore(t *testing.T) *hooks.Store {
	t.Helper()
	return hooks.NewStore(openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db")))
}

// hookCall builds a hook fixture with the supplied raw body.
func hookCall(id, endpoint string, body []byte) lib.Received {
	return lib.Received{
		ID:       id,
		Endpoint: endpoint,
		Path:     endpoint + "/beneath",
		At:       arrived,
		Headers:  map[string]string{"content-type": "application/json", "x-delivery": id},
		Body:     body,
		Triggered: []lib.Triggered{{
			Workflow: "build",
			Matched:  true,
			Element:  lib.Element{Type: "issue", ID: "482"},
			Step:     "compile",
			Event:    "push",
			Run:      "run-" + id,
		}},
	}
}

// Invalid text must round-trip unchanged for sender troubleshooting.
func TestKeepReceived_BinaryBody(t *testing.T) {
	store := newTestStore(t)
	body := []byte{0x00, 0xff, 0xfe, 0x80, 'a', '\n', 0x00}
	received := hookCall("first", "/hooks/gitlab", body)
	received.Fault = "the body is not JSON"

	if err := store.KeepReceived(t.Context(), received); err != nil {
		t.Fatalf("store hook call: %v", err)
	}
	page, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 10})
	if err != nil {
		t.Fatalf("list received hooks: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("want one hook received, got %d", len(page.Items))
	}
	// Normalize the zone while preserving the instant.
	want := received
	want.At = arrived.UTC()
	detail, err := store.GetReceived(t.Context(), received.ID)
	if err != nil || !reflect.DeepEqual(detail, want) {
		t.Fatalf("detail = %+v, %v; want %+v", detail, err, want)
	}
	want.Body, want.Headers = nil, nil
	if !reflect.DeepEqual(page.Items[0], want) {
		t.Errorf("want the hook %+v, got %+v", want, page.Items[0])
	}
}

func TestKeepReceived_SharedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	received := hookCall("first", "/hooks/gitlab", []byte(`{"action":"opened"}`))

	if err := hooks.NewStore(openTestDatabase(t, path)).KeepReceived(t.Context(), received); err != nil {
		t.Fatalf("store hook call: %v", err)
	}
	page, err := hooks.NewStore(openTestDatabase(t, path)).ListReceived(t.Context(), lib.ReceivedQuery{Limit: 10})
	if err != nil {
		t.Fatalf("list received hooks through second connection: %v", err)
	}
	want := received
	want.At = arrived.UTC()
	want.Body, want.Headers = nil, nil
	if len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0], want) {
		t.Fatalf("want the hook %+v, got %+v", want, page.Items)
	}
}

func TestListReceived_InsertBetweenPages(t *testing.T) {
	store := newTestStore(t)
	for _, id := range []string{"first", "second", "third"} {
		if err := store.KeepReceived(t.Context(), hookCall(id, "/hooks/gitlab", []byte("{}"))); err != nil {
			t.Fatalf("store hook %s: %v", id, err)
		}
	}
	page, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2})
	if err != nil {
		t.Fatalf("read first hook call page: %v", err)
	}
	if want := []string{"third", "second"}; !reflect.DeepEqual(identifiers(page.Items), want) {
		t.Fatalf("want the hooks %v, got %v", want, identifiers(page.Items))
	}
	if page.Next == "" {
		t.Fatal("first page lacks a continuation cursor")
	}

	if err := store.KeepReceived(t.Context(), hookCall("fourth", "/hooks/gitlab", []byte("{}"))); err != nil {
		t.Fatalf("insert hook call between page reads: %v", err)
	}
	after, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2, Cursor: page.Next})
	if err != nil {
		t.Fatalf("read second hook call page: %v", err)
	}
	if want := []string{"first"}; !reflect.DeepEqual(identifiers(after.Items), want) {
		t.Errorf("want the hooks %v, got %v", want, identifiers(after.Items))
	}
	if after.Next != "" {
		t.Errorf("want no cursor at the end of the history, got %q", after.Next)
	}
}

func TestListReceived_EndpointFilter(t *testing.T) {
	store := newTestStore(t)
	for id, endpoint := range map[string]string{"first": "/hooks/gitlab", "second": "/hooks/github"} {
		if err := store.KeepReceived(t.Context(), hookCall(id, endpoint, []byte("{}"))); err != nil {
			t.Fatalf("store hook %s: %v", id, err)
		}
	}
	page, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Endpoint: "/hooks/github", Limit: 10})
	if err != nil {
		t.Fatalf("list hooks filtered by endpoint: %v", err)
	}
	if want := []string{"second"}; !reflect.DeepEqual(identifiers(page.Items), want) {
		t.Errorf("want the hooks %v, got %v", want, identifiers(page.Items))
	}
}

func TestListReceived_RequiresLimit(t *testing.T) {
	if _, err := newTestStore(t).ListReceived(t.Context(), lib.ReceivedQuery{}); err == nil {
		t.Fatal("ListReceived without a limit: want an error")
	}
}

func TestListReceived_MalformedCursor(t *testing.T) {
	if _, err := newTestStore(t).ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2, Cursor: "invalid-cursor"}); err == nil {
		t.Fatal("ListReceived with malformed cursor: want an error")
	}
}

func TestListReceived_FullFinalPage(t *testing.T) {
	store := newTestStore(t)
	for _, id := range []string{"first", "second", "third", "fourth"} {
		if err := store.KeepReceived(t.Context(), hookCall(id, "/hooks/gitlab", []byte("{}"))); err != nil {
			t.Fatalf("store hook %s: %v", id, err)
		}
	}
	page, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2})
	if err != nil {
		t.Fatalf("read first hook call page: %v", err)
	}

	last, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2, Cursor: page.Next})
	if err != nil {
		t.Fatalf("read final hook call page: %v", err)
	}

	if want := []string{"second", "first"}; !reflect.DeepEqual(identifiers(last.Items), want) {
		t.Fatalf("want the hooks %v, got %v", want, identifiers(last.Items))
	}
	if last.Next != "" {
		t.Errorf("want no cursor after the oldest hook of the history, got %q", last.Next)
	}
}

// Invalid offsets must not restart pagination at the newest page.
func TestListReceived_NonpositiveCursor(t *testing.T) {
	for _, cursor := range []string{"0", "-1"} {
		t.Run(cursor, func(t *testing.T) {
			_, err := newTestStore(t).ListReceived(t.Context(), lib.ReceivedQuery{Limit: 2, Cursor: cursor})

			if err == nil {
				t.Fatalf("ListReceived with cursor %q: want an error", cursor)
			}
			if !strings.Contains(err.Error(), "cursor") {
				t.Errorf("cursor %q: error %q does not identify the cursor field", cursor, err)
			}
		})
	}
}

func TestListReceived_ExcessiveLimit(t *testing.T) {
	_, err := newTestStore(t).ListReceived(t.Context(), lib.ReceivedQuery{Limit: 1 << 30})

	if err == nil {
		t.Fatal("ListReceived with limit 1<<30: want an error")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Errorf("error %q does not identify the excessive limit", err)
	}
}

// identifiers extracts hook IDs in input order.
func identifiers(received []lib.Received) []string {
	names := make([]string, 0, len(received))
	for _, hook := range received {
		names = append(names, hook.ID)
	}
	return names
}

func TestListReceived_ResultFilterBeforePagination(t *testing.T) {
	store := newTestStore(t)
	calls := []lib.Received{
		{ID: "started-old", Triggered: []lib.Triggered{{Run: "run-1"}, {Run: "run-2"}}},
		{ID: "empty", Triggered: nil},
		{ID: "started-error", Triggered: []lib.Triggered{{Run: "run-3", Fault: "failed after admission"}}},
		{ID: "trigger-error", Triggered: []lib.Triggered{{Fault: "invalid identifier"}}},
		{ID: "body-error", Fault: "invalid JSON"},
	}
	for _, call := range calls {
		call.At = arrived
		if err := store.KeepReceived(t.Context(), call); err != nil {
			t.Fatal(err)
		}
	}
	for filter, want := range map[string][]string{
		"started": {"started-error", "started-old"},
		"none":    {"body-error", "trigger-error", "empty"},
		"fault":   {"body-error", "trigger-error", "started-error"},
	} {
		t.Run(filter, func(t *testing.T) {
			q := lib.ReceivedQuery{Limit: 1, Result: filter}
			var ids []string
			for {
				page, err := store.ListReceived(t.Context(), q)
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, identifiers(page.Items)...)
				if page.Next == "" {
					break
				}
				q.Cursor = page.Next
				if len(ids) > len(calls) {
					t.Fatal("pagination repeated calls")
				}
			}
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("got %v, want %v", ids, want)
			}
		})
	}
}

func TestListReceivedSearchBeforePagination(t *testing.T) {
	store := newTestStore(t)
	for _, call := range []lib.Received{
		{ID: "older", Path: "/hooks/Match%", At: arrived},
		{ID: "newer", Triggered: []lib.Triggered{{Workflow: "match%"}}, At: arrived},
		{ID: "trigger-name", Triggered: []lib.Triggered{{Trigger: "match%"}}, At: arrived},
		{ID: "unrelated", Path: "/hooks/other", At: arrived},
	} {
		if err := store.KeepReceived(t.Context(), call); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 1, Search: "MATCH%"})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "trigger-name" {
		t.Fatalf("trigger name: %+v %v", page, err)
	}
	page, err = store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 1, Search: "MATCH%", Cursor: page.Next})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "newer" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = store.ListReceived(t.Context(), lib.ReceivedQuery{Limit: 1, Search: "MATCH%", Cursor: page.Next})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "older" {
		t.Fatalf("second page: %+v %v", page, err)
	}
}
