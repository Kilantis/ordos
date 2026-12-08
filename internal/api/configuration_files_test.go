package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/execution"
)

// configurationStore keeps variables, secrets, registries and prices in
// memory; settings come from the test project.
type configurationStore struct {
	variables  map[string]string
	secrets    map[string]string
	registries map[string]string
	prices     map[string]execution.ModelPrice
	settings   configuration.Settings
}

func listed[V any](values map[string]V, query access.CredentialQuery) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if name > query.After && len(names) < query.Limit {
			names = append(names, name)
		}
	}
	return names
}

func (c *configurationStore) ListVariables(_ context.Context, query access.CredentialQuery) ([]access.VariableMetadata, error) {
	var items []access.VariableMetadata
	for _, name := range listed(c.variables, query) {
		items = append(items, access.VariableMetadata{Name: name})
	}
	return items, nil
}
func (c *configurationStore) GetVariable(_ context.Context, name string) (access.Variable, error) {
	return access.Variable{Name: name, Value: c.variables[name]}, nil
}
func (c *configurationStore) PutVariable(_ context.Context, name, value, _ string, _ bool) error {
	c.variables[name] = value
	return nil
}
func (c *configurationStore) DeleteVariable(_ context.Context, name, _ string) error {
	delete(c.variables, name)
	return nil
}
func (c *configurationStore) ListSecrets(_ context.Context, query access.CredentialQuery) ([]access.SecretMetadata, error) {
	var items []access.SecretMetadata
	for _, name := range listed(c.secrets, query) {
		items = append(items, access.SecretMetadata{Key: name})
	}
	return items, nil
}
func (c *configurationStore) PutSecret(_ context.Context, key, value, _ string, _ bool) error {
	c.secrets[key] = value
	return nil
}
func (c *configurationStore) DeleteSecret(_ context.Context, key, _ string) error {
	delete(c.secrets, key)
	return nil
}
func (c *configurationStore) ListAudit(context.Context, access.AuditQuery) ([]access.SecretAudit, error) {
	return nil, nil
}
func (c *configurationStore) ListRegistries(_ context.Context, query access.CredentialQuery) ([]access.RegistryMetadata, error) {
	var items []access.RegistryMetadata
	for _, host := range listed(c.registries, query) {
		items = append(items, access.RegistryMetadata{Host: host, Username: c.registries[host]})
	}
	return items, nil
}
func (c *configurationStore) PutRegistry(_ context.Context, host, username, _, _ string, _ bool) error {
	c.registries[host] = username
	return nil
}
func (c *configurationStore) DeleteRegistry(_ context.Context, host, _ string) error {
	delete(c.registries, host)
	return nil
}
func (c *configurationStore) ListSigningKeys(context.Context, string, int) ([]access.SigningKeyMetadata, error) {
	return nil, nil
}
func (c *configurationStore) RotateSigningKey(context.Context, string) (access.SigningKeyMetadata, error) {
	return access.SigningKeyMetadata{}, nil
}
func (c *configurationStore) DeleteSigningKey(context.Context, string, string, bool) error {
	return nil
}
func (c *configurationStore) ListModelPrices(_ context.Context, after string, limit int) ([]execution.ModelPrice, error) {
	var items []execution.ModelPrice
	for _, name := range listed(c.prices, access.CredentialQuery{After: after, Limit: limit}) {
		items = append(items, c.prices[name])
	}
	return items, nil
}
func (c *configurationStore) GetModelPrice(_ context.Context, name string) (execution.ModelPrice, error) {
	return c.prices[name], nil
}
func (c *configurationStore) PutModelPrice(_ context.Context, price execution.ModelPrice, _ bool) error {
	c.prices[price.Model] = price
	return nil
}
func (c *configurationStore) DeleteModelPrice(_ context.Context, name string) error {
	delete(c.prices, name)
	return nil
}
func (c *configurationStore) Get(context.Context) (configuration.Settings, error) {
	return c.settings, nil
}
func (c *configurationStore) Patch(_ context.Context, patch configuration.Patch) (configuration.Settings, error) {
	next, err := patch.Apply(c.settings)
	if err == nil {
		c.settings = next
	}
	return next, err
}

func configurationServer(t *testing.T, role access.Role) (*api.Server, *configurationStore) {
	t.Helper()
	store := &configurationStore{
		variables:  map[string]string{"channel": "#old", "stale": "x"},
		secrets:    map[string]string{"legacy-token": "stored"},
		registries: map[string]string{},
		prices:     map[string]execution.ModelPrice{},
		settings:   configuration.Defaults(),
	}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{role}}
	server, _ := newTestServer(t, f, func(options *api.Options) {
		options.Variables, options.Secrets, options.Registries, options.SigningKeys = store, store, store, store
		options.ModelPrices, options.Settings = store, store
	})
	return server, store
}

func syncBody(t *testing.T, sync api.ConfigurationSync) string {
	t.Helper()
	encoded, err := json.Marshal(sync)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestConfigurationSync_DryRunThenApply(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{
		Files: map[string]string{
			"variables.yaml": "type: variables\nvariables:\n  channel: '#builds'\n",
			"secrets.yaml":   "type: secrets\nsecrets: [gitlab-token, legacy-token]\n",
			"execution.yaml": "type: execution\nmaxConcurrentJobs: 8\n",
		},
		EnvFile: "GITLAB_TOKEN=glpat-1\n",
		Replace: true,
		DryRun:  true,
	}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != false || store.variables["channel"] != "#old" {
		t.Fatalf("dry run: %d %v", status, body)
	}
	changes, _ := body["changes"].([]any)
	if len(changes) != 5 {
		t.Fatalf("changes = %v", changes)
	}
	request.DryRun = false
	request.Ignore = []string{"variables/stale"}
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != true {
		t.Fatalf("apply: %d %v", status, body)
	}
	if store.variables["channel"] != "#builds" || store.variables["stale"] != "x" || store.secrets["gitlab-token"] != "glpat-1" || store.settings.MaxConcurrentJobs != 8 {
		t.Fatalf("store = %+v", store)
	}
}

func TestConfigurationSync_MissingValuesApplyNothing(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{Files: map[string]string{
		"variables.yaml": "type: variables\nvariables:\n  channel: '#builds'\n",
		"secrets.yaml":   "type: secrets\nsecrets: [board-token]\n",
	}}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	missing, _ := body["missing"].([]any)
	if status != http.StatusOK || body["applied"] != false || len(missing) != 1 || store.variables["channel"] != "#old" {
		t.Fatalf("missing value: %d %v", status, body)
	}
}

func TestConfigurationSync_ReadsAnArchive(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	var archive bytes.Buffer
	written := zip.NewWriter(&archive)
	for name, content := range map[string]string{
		"config/variables.yaml": "type: variables\nvariables:\n  channel: '#archive'\n",
		"config/notes.txt":      "not configuration",
	} {
		entry, _ := written.Create(name)
		_, _ = entry.Write([]byte(content))
	}
	_ = written.Close()
	request := api.ConfigurationSync{Archive: archive.Bytes()}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != true || store.variables["channel"] != "#archive" {
		t.Fatalf("archive: %d %v", status, body)
	}
}

func TestConfigurationSync_RequiresThePermissionsOfItsChanges(t *testing.T) {
	server, store := configurationServer(t, access.RoleViewer)
	request := api.ConfigurationSync{Files: map[string]string{"variables.yaml": "type: variables\nvariables:\n  channel: '#builds'\n"}}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusForbidden || store.variables["channel"] != "#old" {
		t.Fatalf("viewer sync: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", `{"files":{"a.yaml":"type: users\n"}}`, operatorHeaders())
	if status != http.StatusBadRequest || !strings.Contains(body["message"].(string), "type must be one of") {
		t.Fatalf("unknown type: %d %v", status, body)
	}
}

func TestConfigurationFiles_ReadAndExport(t *testing.T) {
	server, _ := configurationServer(t, access.RoleOperator)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/configuration/files?subject=secrets", "", operatorHeaders())
	files, _ := body["files"].(map[string]any)
	if status != http.StatusOK || len(files) != 1 || files["secrets.yaml"] != "type: secrets\nsecrets:\n  legacy-token: {env: LEGACY_TOKEN}\n" {
		t.Fatalf("secrets file: %d %v", status, body)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/configuration:export", nil)
	for name, value := range operatorHeaders() {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	content, _ := io.ReadAll(recorder.Body)
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if recorder.Code != http.StatusOK || err != nil {
		t.Fatalf("export: %d %v %q", recorder.Code, err, base64.StdEncoding.EncodeToString(content[:min(len(content), 40)]))
	}
	var names []string
	for _, entry := range archive.File {
		names = append(names, entry.Name)
	}
	if want := []string{"execution.yaml", "indexing.yaml", "prices.yaml", "registries.yaml", "secrets.yaml", "variables.yaml"}; !slices.Equal(names, want) {
		t.Fatalf("archive = %v", names)
	}
}

func TestConfigurationSyncRefusesStalePreview(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{Files: map[string]string{"variables.yaml": "type: variables\nvariables: {channel: next}\n"}, Replace: true, DryRun: true}
	status, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK {
		t.Fatal(preview)
	}
	request.ExpectedRevision = preview["revision"].(string)
	// A normal API write must invalidate the preview, not just another sync.
	status, body := requestJSON(t, server, http.MethodPut, "/api/v1/variables/new?allowMissing=true", `{"value":"keep"}`, operatorHeaders())
	if status != http.StatusNoContent {
		t.Fatalf("concurrent write: %d %v", status, body)
	}
	request.DryRun = false
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusConflict || store.variables["new"] != "keep" || store.variables["channel"] != "#old" {
		t.Fatalf("stale apply: %d %v, variables %v", status, body, store.variables)
	}
}

func TestConfigurationSyncConfirmsPreviewWithExclusions(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{Files: map[string]string{"variables.yaml": "type: variables\nvariables: {channel: next}\n"}, Replace: true, DryRun: true}
	status, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK {
		t.Fatal(preview)
	}
	request.ExpectedRevision = preview["revision"].(string)
	request.DryRun = false
	request.Ignore = []string{"variables/stale"}
	status, result := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK || result["applied"] != true || store.variables["stale"] != "x" || store.variables["channel"] != "next" {
		t.Fatalf("apply: %d %v, variables %v", status, result, store.variables)
	}
}

func TestConfigurationSyncSerializesConfirmations(t *testing.T) {
	server, _ := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{Files: map[string]string{"variables.yaml": "type: variables\nvariables: {channel: changed}\n"}, DryRun: true}
	_, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	request.ExpectedRevision = preview["revision"].(string)
	request.DryRun = false
	body := syncBody(t, request)
	start := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:sync", body, operatorHeaders())
			results <- status
		}()
	}
	close(start)
	statuses := []int{<-results, <-results}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusConflict}) {
		t.Fatalf("concurrent confirmations: %v", statuses)
	}
}

func TestConfigurationExportOverOneMiBCanBeImported(t *testing.T) {
	source, store := configurationServer(t, access.RoleOperator)
	store.variables = map[string]string{}
	for index := 0; index < 17; index++ {
		store.variables[fmt.Sprintf("value-%02d", index)] = strings.Repeat("x", 64<<10)
	}
	status, exported := requestJSON(t, source, http.MethodGet, "/api/v1/configuration/files?subject=variables", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("export: %d %v", status, exported)
	}
	files := exported["files"].(map[string]any)
	target, targetStore := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationSync{Files: map[string]string{"variables.yaml": files["variables.yaml"].(string)}, Replace: true}
	status, result := requestJSON(t, target, http.MethodPost, "/api/v1/configuration:sync", syncBody(t, request), operatorHeaders())
	if status != http.StatusOK || result["applied"] != true || !maps.Equal(store.variables, targetStore.variables) {
		t.Fatalf("import: %d %v", status, result)
	}
}
