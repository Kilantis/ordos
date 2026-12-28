package api_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
)

type auditLog struct {
	records []audit.Record
	err     error
}

func (l *auditLog) Recorder() audit.Recorder { return l.add }

func (l *auditLog) add(_ context.Context, record audit.Record) error {
	l.records = append(l.records, record)
	return l.err
}

func (l *auditLog) List(context.Context, audit.Filter) (audit.Page, error) { return audit.Page{}, nil }

func (l *auditLog) take(t *testing.T) audit.Record {
	t.Helper()
	if len(l.records) != 1 {
		t.Fatalf("records = %+v, want one", l.records)
	}
	record := l.records[0]
	if record.At.IsZero() {
		t.Errorf("record without a time: %+v", record)
	}
	record.At = time.Time{}
	l.records = nil
	return record
}

func TestAuditRecordsRequestsByClass(t *testing.T) {
	log, store := &auditLog{}, &configurationStore{parameters: map[string]string{}, secrets: map[string]string{}, registries: map[string]string{}, settings: configuration.Defaults()}
	f := &testProject{authenticated: true, callerID: "alice", proof: access.ByCLIToken}
	server, _ := newTestServer(t, f, func(options *api.Options) {
		options.Audit, options.Parameters, options.Secrets, options.Registries, options.SigningKeys = log, store, store, store, store
		options.ModelPrices, options.Settings = store, store
	})
	apply := func(dryRun bool) string {
		return applyBody(t, api.ConfigurationApply{Files: map[string]string{
			"p.yaml": "type: parameters\nparameters: {channel: '#builds'}\n",
			"e.yaml": "type: execution\nmaxConcurrentJobs: 8\ncleanupTimeout: 1m\n",
		}, DryRun: dryRun})
	}
	for name, test := range map[string]struct {
		role         access.Role
		method, path string
		body         string
		want         audit.Record
	}{
		"read":            {access.RoleViewer, "GET", "/settings", "", audit.Record{Class: audit.Reads, Operation: "read-settings", Path: "/settings", Status: 200}},
		"a read's query":  {access.RoleOperator, "GET", "/secrets?name=deploy", "", audit.Record{Class: audit.Reads, Operation: "list-secrets", Path: "/secrets", Status: 200}},
		"write":           {access.RoleOperator, "PUT", "/secrets/deploy?allowMissing=true", `{"value":"s3cret"}`, audit.Record{Class: audit.Writes, Operation: "put-secret", Path: "/secrets/deploy?allowMissing=true", Status: 204}},
		"unknown query":   {access.RoleOperator, "PUT", "/secrets/deploy?allowMissing=true&token=private", `{"value":"s3cret"}`, audit.Record{Class: audit.Writes, Operation: "put-secret", Path: "/secrets/deploy?allowMissing=true", Status: 422}},
		"invalid write":   {access.RoleOperator, "PUT", "/secrets/deploy", `{}`, audit.Record{Class: audit.Writes, Operation: "put-secret", Path: "/secrets/deploy", Status: 422}},
		"refused write":   {access.RoleViewer, "PUT", "/secrets/deploy", `{"value":"s3cret"}`, audit.Record{Class: audit.Refusals, Operation: "put-secret", Path: "/secrets/deploy", Status: 403}},
		"refused read":    {access.RoleViewer, "GET", "/secrets", "", audit.Record{Class: audit.Refusals, Operation: "list-secrets", Path: "/secrets", Status: 403}},
		"invalid dry run": {access.RoleOperator, "POST", "/configuration:apply", `{"dryRun":true}`, audit.Record{Class: audit.Reads, Operation: "apply-configuration", Path: "/configuration:apply", Status: 400}},
		"dry run":         {access.RoleOperator, "POST", "/configuration:apply", apply(true), audit.Record{Class: audit.Reads, Operation: "apply-configuration", Path: "/configuration:apply", Status: 200}},
		"several objects": {access.RoleOperator, "POST", "/configuration:apply", apply(false), audit.Record{Class: audit.Writes, Operation: "apply-configuration", Path: "/configuration:apply", Status: 200, Objects: []string{"/parameters/channel", "/settings"}}},
	} {
		t.Run(name, func(t *testing.T) {
			f.roles = []access.Role{test.role}
			response := authRequest(t, server, test.method, test.path, test.body, operatorHeaders())
			if response.Code != test.want.Status {
				t.Errorf("status = %d, want %d", response.Code, test.want.Status)
			}
			want := test.want
			want.Method, want.Principal, want.Proof = test.method, "alice", "cli-token"
			if got := log.take(t); !reflect.DeepEqual(got, want) {
				t.Errorf("record = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAuditIgnoresCallersWithoutIdentity(t *testing.T) {
	log := &auditLog{}
	server, _ := newTestServer(t, &testProject{}, func(options *api.Options) { options.Audit = log })
	if status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/settings", "", operatorHeaders()); status != http.StatusForbidden || len(log.records) != 0 {
		t.Fatalf("status = %d, records = %+v", status, log.records)
	}
}

func TestAuditExcludesDraftPresence(t *testing.T) {
	log := &auditLog{}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}, DefinitionsDrafts: presenceDrafts{}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Audit = log })
	signalPresence(t, server, "tab", "")
	listPresence(t, server)
	if len(log.records) != 0 {
		t.Fatalf("presence recorded: %+v", log.records)
	}
}

func TestAuditReadAccess(t *testing.T) {
	log := &auditLog{}
	f := &testProject{authenticated: true, callerID: "alice", proof: access.BySession}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Audit = log })
	for _, role := range access.Roles() {
		f.roles = []access.Role{role}
		status, _ := requestJSON(t, server, "GET", "/api/v1/audit", "", operatorHeaders())
		want, class := http.StatusForbidden, audit.Refusals
		if role == access.RoleOperator {
			want, class = http.StatusOK, audit.Reads
		}
		if record := log.take(t); status != want || record.Class != class {
			t.Errorf("%s: %d, %+v", role, status, record)
		}
	}
	f.roles = nil
	f.permissions = []access.Permission{access.AuditList}
	if status, _ := requestJSON(t, server, "GET", "/api/v1/audit", "", operatorHeaders()); status != http.StatusOK {
		t.Errorf("custom role with the permission: %d", status)
	}
}

func TestAuditFailurePreservesWrite(t *testing.T) {
	log := &auditLog{err: errors.New("audit unavailable")}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}}
	store := &configurationStore{settings: configuration.Defaults()}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Audit = log; o.Settings = store })
	status, _ := requestJSON(t, server, "PATCH", "/api/v1/settings", `{"audit":{"classes":[],"stdout":true},"logs":{"stdout":true}}`, operatorHeaders())
	if status != 200 || !store.settings.Logs.Stdout || !store.settings.Audit.Stdout || !reflect.DeepEqual(store.settings.Audit.Classes, []audit.Class{}) || !strings.Contains(f.serverLog.String(), log.err.Error()) {
		t.Fatalf("status %d settings %+v log %s", status, store.settings, f.serverLog)
	}
}

type validationDrafts struct{ api.DefinitionsDrafts }

func (validationDrafts) CheckDraft(context.Context, string, access.Caller) (api.DraftCheck, error) {
	return api.DraftCheck{}, nil
}

func TestAuditDraftValidationOnlyReads(t *testing.T) {
	log := &auditLog{}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}, DefinitionsDrafts: validationDrafts{}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Audit = log })
	response := authRequest(t, server, http.MethodPost, "/definitions/drafts/draft:validate", "", operatorHeaders())
	if record := log.take(t); response.Code != 200 || record.Class != audit.Reads {
		t.Fatalf("status %d, record %+v", response.Code, record)
	}
}
