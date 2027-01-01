//go:build integration

package api_test

import (
	"bytes"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

func TestAuditSettingsApplyToSubsequentRequests(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	name, files, err := audit.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	settings := &configurationStore{settings: configuration.Defaults()}
	settings.settings.Audit.Stdout = true
	var output bytes.Buffer
	store := audit.New(database, func() audit.Settings { return settings.settings.Audit }, &output)
	f := &testProject{authenticated: true, callerID: "alice", proof: access.ByCLIToken, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Settings = settings; o.Audit = store })
	for _, body := range []string{`{"audit":{"classes":[],"stdout":false}}`, `{"logs":{"stdout":true}}`} {
		if status, _ := requestJSON(t, server, "PATCH", "/api/v1/settings", body, operatorHeaders()); status != 200 {
			t.Fatalf("patch: %d", status)
		}
	}
	page, err := store.List(t.Context(), audit.Filter{Limit: 10})
	if err != nil || len(page.Records) != 1 || page.Records[0].Operation != "update-settings" || !strings.HasPrefix(output.String(), audit.LinePrefix) || strings.Count(output.String(), "\n") != 1 {
		t.Fatalf("page %+v, %v, stdout %q", page, err, output.String())
	}
}
