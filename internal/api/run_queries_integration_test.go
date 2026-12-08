//go:build integration

package api_test

import (
	"net/http"
	"net/url"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestRunCollectionQueryAndCursorBinding(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	params := url.Values{"q": {"run%_"}, "sort": {"workflow"}, "order": {"desc"}, "limit": {"2"}}
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs?"+params.Encode(), "", operatorHeaders())
	if status != http.StatusOK || f.query.Text != "run%_" || f.query.Sort != "workflow" || f.query.Order != "desc" || f.query.Limit != 2 {
		t.Fatalf("query status=%d body=%v captured=%+v", status, body, f.query)
	}
	params.Set("cursor", body["next"].(string))
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs?"+params.Encode(), "", operatorHeaders())
	if status != http.StatusOK || f.query.Cursor != "row-7" {
		t.Fatalf("continuation status=%d query=%+v", status, f.query)
	}
	for _, change := range []struct{ field, value string }{{"q", "run"}, {"sort", "state"}, {"order", "asc"}} {
		changed := url.Values{}
		for key, values := range params {
			changed[key] = append([]string(nil), values...)
		}
		changed.Set(change.field, change.value)
		status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs?"+changed.Encode(), "", operatorHeaders())
		if status != http.StatusBadRequest {
			t.Fatalf("changed %s accepted cursor: %d", change.field, status)
		}
	}
	for _, field := range []string{"created", "workflow", "state"} {
		status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs?sort="+field, "", operatorHeaders())
		want := "asc"
		if field == "created" {
			want = "desc"
		}
		if status != http.StatusOK || f.query.Order != want {
			t.Fatalf("default sort=%s status=%d query=%+v", field, status, f.query)
		}
	}
	for _, query := range []string{"sort=duration", "order=asc", "sort=state&order=sideways"} {
		status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs?"+query, "", operatorHeaders())
		if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
			t.Fatalf("invalid query %s accepted: %d", query, status)
		}
	}
}
