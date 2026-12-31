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

// configurationStore keeps parameters, secrets, registries and prices in
// memory; settings come from the test project.
type configurationStore struct {
	parameters map[string]string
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

func (c *configurationStore) ListParameters(_ context.Context, query access.CredentialQuery) ([]access.ParameterMetadata, error) {
	var items []access.ParameterMetadata
	for _, name := range listed(c.parameters, query) {
		items = append(items, access.ParameterMetadata{Name: name})
	}
	return items, nil
}
func (c *configurationStore) GetParameter(_ context.Context, name string) (access.Parameter, error) {
	return access.Parameter{Name: name, Value: c.parameters[name]}, nil
}
func (c *configurationStore) PutParameter(_ context.Context, name, value, _ string, _ bool) error {
	c.parameters[name] = value
	return nil
}
func (c *configurationStore) DeleteParameter(_ context.Context, name string) error {
	delete(c.parameters, name)
	return nil
}
func (c *configurationStore) ListSecrets(_ context.Context, query access.CredentialQuery) ([]access.SecretMetadata, error) {
	var items []access.SecretMetadata
	for _, name := range listed(c.secrets, query) {
		items = append(items, access.SecretMetadata{Key: name})
	}
	return items, nil
}
func (c *configurationStore) PutSecret(_ context.Context, key, value string, _ bool) error {
	c.secrets[key] = value
	return nil
}
func (c *configurationStore) DeleteSecret(_ context.Context, key string) error {
	delete(c.secrets, key)
	return nil
}
func (c *configurationStore) ListRegistries(_ context.Context, query access.CredentialQuery) ([]access.RegistryMetadata, error) {
	var items []access.RegistryMetadata
	for _, host := range listed(c.registries, query) {
		items = append(items, access.RegistryMetadata{Host: host, Username: c.registries[host]})
	}
	return items, nil
}
func (c *configurationStore) PutRegistry(_ context.Context, host, username, _ string, _ bool) error {
	c.registries[host] = username
	return nil
}
func (c *configurationStore) DeleteRegistry(_ context.Context, host string) error {
	delete(c.registries, host)
	return nil
}
func (c *configurationStore) ListSigningKeys(context.Context, string, int) ([]access.SigningKeyMetadata, error) {
	return nil, nil
}
func (c *configurationStore) RotateSigningKey(context.Context) (access.SigningKeyMetadata, error) {
	return access.SigningKeyMetadata{}, nil
}
func (c *configurationStore) DeleteSigningKey(context.Context, string, bool) error {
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
		parameters: map[string]string{"channel": "#old", "stale": "x"},
		secrets:    map[string]string{"legacy-token": "stored"},
		registries: map[string]string{},
		prices:     map[string]execution.ModelPrice{},
		settings:   configuration.Defaults(),
	}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{role}}
	server, _ := newTestServer(t, f, func(options *api.Options) {
		options.Parameters, options.Secrets, options.Registries, options.SigningKeys = store, store, store, store
		options.ModelPrices, options.Settings = store, store
	})
	return server, store
}

func applyBody(t *testing.T, request api.ConfigurationApply) string {
	t.Helper()
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestConfigurationApply_DryRunThenApply(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{
		Files: map[string]string{
			"parameters.yaml": "type: parameters\nparameters:\n  channel: '#builds'\n",
			"secrets.yaml":    "type: secrets\nsecrets: [gitlab-token, legacy-token]\n",
			"execution.yaml":  "type: execution\nmaxConcurrentJobs: 8\n",
		},
		EnvFile: "GITLAB_TOKEN=glpat-1\n",
		Prune:   true,
		DryRun:  true,
	}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != false || store.parameters["channel"] != "#old" {
		t.Fatalf("dry run: %d %v", status, body)
	}
	changes, _ := body["changes"].([]any)
	if len(changes) != 5 {
		t.Fatalf("changes = %v", changes)
	}
	request.ExpectedRevision = body["revision"].(string)
	request.DryRun = false
	request.Ignore = []string{"parameters/stale"}
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != true {
		t.Fatalf("apply: %d %v", status, body)
	}
	if store.parameters["channel"] != "#builds" || store.parameters["stale"] != "x" || store.secrets["gitlab-token"] != "glpat-1" || store.settings.MaxConcurrentJobs != 8 {
		t.Fatalf("store = %+v", store)
	}
}

func TestConfigurationApply_MissingValuesApplyNothing(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{Files: map[string]string{
		"parameters.yaml": "type: parameters\nparameters:\n  channel: '#builds'\n",
		"secrets.yaml":    "type: secrets\nsecrets: [board-token]\n",
	}}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	missing, _ := body["missing"].([]any)
	if status != http.StatusOK || body["applied"] != false || len(missing) != 1 || store.parameters["channel"] != "#old" {
		t.Fatalf("missing value: %d %v", status, body)
	}
}

func TestConfigurationApply_ReadsAnArchive(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	var archive bytes.Buffer
	written := zip.NewWriter(&archive)
	for name, content := range map[string]string{
		"config/parameters.yaml": "type: parameters\nparameters:\n  channel: '#archive'\n",
		"config/notes.txt":       "not configuration",
	} {
		entry, _ := written.Create(name)
		_, _ = entry.Write([]byte(content))
	}
	_ = written.Close()
	request := api.ConfigurationApply{Archive: archive.Bytes()}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK || body["applied"] != true || store.parameters["channel"] != "#archive" {
		t.Fatalf("archive: %d %v", status, body)
	}
}

func TestConfigurationApply_RequiresThePermissionsOfItsChanges(t *testing.T) {
	server, store := configurationServer(t, access.RoleViewer)
	request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": "type: parameters\nparameters:\n  channel: '#builds'\n"}}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusForbidden || store.parameters["channel"] != "#old" {
		t.Fatalf("viewer apply: %d %v", status, body)
	}
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", `{"files":{"a.yaml":"type: users\n"}}`, operatorHeaders())
	if status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body["details"]), "type must be one of") {
		t.Fatalf("unknown type: %d %v", status, body)
	}
}

func TestConfigurationApply_Delete(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	store.settings.MaxConcurrentJobs = 8
	files := map[string]string{"a.yaml": "type: parameters\nparameters: {stale: x, absent: y}\n---\ntype: secrets\nsecrets: [legacy-token]\n---\ntype: execution\n"}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, api.ConfigurationApply{Files: files, Delete: true}), operatorHeaders())
	if status != http.StatusOK || body["applied"] != true {
		t.Fatalf("delete: %d %v", status, body)
	}
	if !maps.Equal(store.parameters, map[string]string{"channel": "#old"}) || len(store.secrets) != 0 || store.settings.MaxConcurrentJobs != configuration.Defaults().MaxConcurrentJobs {
		t.Fatalf("store = %+v", store)
	}
	for _, refused := range []api.ConfigurationApply{{Files: files, Patch: true, Prune: true}, {Files: files, Delete: true, Patch: true}, {Files: files, Delete: true, Prune: true}} {
		if status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, refused), operatorHeaders()); status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
			t.Errorf("%+v: %d %v", refused, status, body)
		}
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
	if want := []string{"audit.yaml", "execution.yaml", "indexing.yaml", "lifecycle.yaml", "parameters.yaml", "prices.yaml", "registries.yaml", "secrets.yaml"}; !slices.Equal(names, want) {
		t.Fatalf("archive = %v", names)
	}
}

func TestConfigurationApply_RefusesStalePreview(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": "type: parameters\nparameters: {channel: next}\n"}, Prune: true, DryRun: true}
	status, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK {
		t.Fatal(preview)
	}
	request.ExpectedRevision = preview["revision"].(string)
	// A normal API write must invalidate the preview, not just another apply.
	status, body := requestJSON(t, server, http.MethodPut, "/api/v1/parameters/new?allowMissing=true", `{"value":"keep"}`, operatorHeaders())
	if status != http.StatusNoContent {
		t.Fatalf("concurrent write: %d %v", status, body)
	}
	request.DryRun = false
	status, body = requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusConflict || store.parameters["new"] != "keep" || store.parameters["channel"] != "#old" {
		t.Fatalf("stale apply: %d %v, parameters %v", status, body, store.parameters)
	}
}

func TestConfigurationApply_ConfirmsPreviewWithExclusions(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": "type: parameters\nparameters: {channel: next}\n"}, Prune: true, DryRun: true}
	status, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK {
		t.Fatal(preview)
	}
	request.ExpectedRevision = preview["revision"].(string)
	request.DryRun = false
	request.Ignore = []string{"parameters/stale"}
	status, result := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK || result["applied"] != true || store.parameters["stale"] != "x" || store.parameters["channel"] != "next" {
		t.Fatalf("apply: %d %v, parameters %v", status, result, store.parameters)
	}
}

func TestConfigurationApply_SerializesConfirmations(t *testing.T) {
	server, _ := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": "type: parameters\nparameters: {channel: changed}\n"}, DryRun: true}
	_, preview := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	request.ExpectedRevision = preview["revision"].(string)
	request.DryRun = false
	body := applyBody(t, request)
	start := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", body, operatorHeaders())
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
	store.parameters = map[string]string{}
	for index := 0; index < 17; index++ {
		store.parameters[fmt.Sprintf("value-%02d", index)] = strings.Repeat("x", 64<<10)
	}
	status, exported := requestJSON(t, source, http.MethodGet, "/api/v1/configuration/files?subject=parameters", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("export: %d %v", status, exported)
	}
	files := exported["files"].(map[string]any)
	target, targetStore := configurationServer(t, access.RoleOperator)
	request := api.ConfigurationApply{Files: map[string]string{"parameters.yaml": files["parameters.yaml"].(string)}, Prune: true}
	status, result := requestJSON(t, target, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusOK || result["applied"] != true || !maps.Equal(store.parameters, targetStore.parameters) {
		t.Fatalf("import: %d %v", status, result)
	}
}

func TestConfigurationApply_DeferredDeletionChecksResultingRevision(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		server, store := configurationServer(t, access.RoleOperator)
		request := api.ConfigurationApply{Files: map[string]string{"project.yaml": "type: parameters\nparameters: {channel: next}\n"}, Prune: true, DeferDeletes: true}
		apply := func() (int, map[string]any) {
			return requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
		}
		status, result := apply()
		if status != http.StatusOK || store.parameters["channel"] != "next" || store.parameters["stale"] != "x" {
			t.Fatalf("first phase: %d %v %v", status, result, store.parameters)
		}
		request.DeferDeletes = false
		request.ExpectedRevision = result["revision"].(string)
		if concurrent {
			store.parameters["new"] = "keep"
			store.parameters["channel"] = "newer"
		}
		status, result = apply()
		if concurrent {
			if status != http.StatusConflict || store.parameters["channel"] != "newer" || store.parameters["new"] != "keep" || store.parameters["stale"] != "x" {
				t.Fatalf("concurrent change: %d %v %v", status, result, store.parameters)
			}
		} else if status != http.StatusOK || len(store.parameters) != 1 || store.parameters["channel"] != "next" {
			t.Fatalf("deferred deletion: %d %v %v", status, result, store.parameters)
		}
	}
}

type configurationUses struct{}

func (configurationUses) CredentialUses(context.Context) (map[string][]string, map[string][]string, error) {
	return map[string][]string{"channel": {"workflows/private", "runs/private", "runs/second"}}, nil, nil
}

func TestConfigurationApply_LimitedReaderCannotSeeUsers(t *testing.T) {
	store := &configurationStore{parameters: map[string]string{"channel": "value"}}
	server, _ := newTestServer(t, &testProject{authenticated: true, callerID: "reader", permissions: []access.Permission{access.ParametersGet, access.ParametersList}}, func(o *api.Options) { o.Parameters = store; o.CredentialUses = configurationUses{} })
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", `{"prune":true,"prefix":"parameters/","dryRun":true}`, operatorHeaders())
	if status != http.StatusOK || strings.Contains(fmt.Sprint(body), "private") || !strings.Contains(fmt.Sprint(body), "[definitions runs/*]") {
		t.Fatalf("%d: %v", status, body)
	}
}

func TestConfigurationApply_TotalSizeOfConfigurationFiles(t *testing.T) {
	server, store := configurationServer(t, access.RoleOperator)
	padding := "#" + strings.Repeat("x", 4<<20)
	request := api.ConfigurationApply{Files: map[string]string{"a.yaml": "type: parameters\nparameters: {channel: next}\n" + padding, "b.yaml": "type: secrets\n" + padding}}
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/configuration:apply", applyBody(t, request), operatorHeaders())
	if status != http.StatusBadRequest || store.parameters["channel"] != "#old" {
		t.Fatalf("%d: %v", status, body)
	}
}
