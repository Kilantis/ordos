package configfiles

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/workflow"
)

// memory is a project configuration held in memory.
type memory struct {
	parameters map[string]string
	secrets    map[string]string
	registries map[string][2]string
	prices     map[string]execution.ModelPrice
	settings   configuration.Settings
	writes     []string
}

func newMemory() *memory {
	return &memory{parameters: map[string]string{}, secrets: map[string]string{}, registries: map[string][2]string{}, prices: map[string]execution.ModelPrice{}, settings: configuration.Defaults()}
}

func (m *memory) store() Store {
	return Store{Parameters: m, Secrets: m, Registries: m, Prices: m, Settings: m}
}

func after[V any](values map[string]V, query access.CredentialQuery) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if name > query.After && len(names) < query.Limit {
			names = append(names, name)
		}
	}
	return names
}

func (m *memory) ListParameters(_ context.Context, query access.CredentialQuery) ([]access.ParameterMetadata, error) {
	var listed []access.ParameterMetadata
	for _, name := range after(m.parameters, query) {
		listed = append(listed, access.ParameterMetadata{Name: name})
	}
	return listed, nil
}
func (m *memory) GetParameter(_ context.Context, name string) (access.Parameter, error) {
	return access.Parameter{Name: name, Value: m.parameters[name]}, nil
}
func (m *memory) PutParameter(_ context.Context, name, value, _ string, _ bool) error {
	m.writes = append(m.writes, "parameter "+name)
	m.parameters[name] = value
	return nil
}
func (m *memory) DeleteParameter(_ context.Context, name string) error {
	m.writes = append(m.writes, "delete parameter "+name)
	delete(m.parameters, name)
	return nil
}
func (m *memory) ListSecrets(_ context.Context, query access.CredentialQuery) ([]access.SecretMetadata, error) {
	var listed []access.SecretMetadata
	for _, name := range after(m.secrets, query) {
		listed = append(listed, access.SecretMetadata{Key: name})
	}
	return listed, nil
}
func (m *memory) PutSecret(_ context.Context, key, value string, _ bool) error {
	m.writes = append(m.writes, "secret "+key)
	m.secrets[key] = value
	return nil
}
func (m *memory) DeleteSecret(_ context.Context, key string) error {
	m.writes = append(m.writes, "delete secret "+key)
	delete(m.secrets, key)
	return nil
}
func (m *memory) ListRegistries(_ context.Context, query access.CredentialQuery) ([]access.RegistryMetadata, error) {
	var listed []access.RegistryMetadata
	for _, host := range after(m.registries, query) {
		listed = append(listed, access.RegistryMetadata{Host: host, Username: m.registries[host][0]})
	}
	return listed, nil
}
func (m *memory) PutRegistry(_ context.Context, host, username, password string, _ bool) error {
	m.writes = append(m.writes, "registry "+host)
	m.registries[host] = [2]string{username, password}
	return nil
}
func (m *memory) DeleteRegistry(_ context.Context, host string) error {
	m.writes = append(m.writes, "delete registry "+host)
	delete(m.registries, host)
	return nil
}
func (m *memory) ListModelPrices(_ context.Context, start string, limit int) ([]execution.ModelPrice, error) {
	var listed []execution.ModelPrice
	for _, name := range after(m.prices, access.CredentialQuery{After: start, Limit: limit}) {
		listed = append(listed, m.prices[name])
	}
	return listed, nil
}
func (m *memory) PutModelPrice(_ context.Context, price execution.ModelPrice, _ bool) error {
	m.writes = append(m.writes, "price "+price.Model)
	m.prices[price.Model] = price
	return nil
}
func (m *memory) DeleteModelPrice(_ context.Context, name string) error {
	m.writes = append(m.writes, "delete price "+name)
	delete(m.prices, name)
	return nil
}
func (m *memory) Get(context.Context) (configuration.Settings, error) { return m.settings, nil }
func (m *memory) Patch(_ context.Context, patch configuration.Patch) (configuration.Settings, error) {
	m.writes = append(m.writes, "settings")
	next, err := patch.Apply(m.settings)
	if err == nil {
		err = next.Check()
	}
	if err != nil {
		return configuration.Settings{}, err
	}
	m.settings = next
	return next, nil
}

// files names configuration files by name, content pairs.
func files(pairs ...string) map[string][]byte {
	contents := map[string][]byte{}
	for at := 0; at+1 < len(pairs); at += 2 {
		contents[pairs[at]] = []byte(pairs[at+1])
	}
	return contents
}

// planned plans what the documents of files change.
func planned(m *memory, contents map[string][]byte, request Request) (*Plan, error) {
	var err error
	if request.Documents, err = documents.Read(contents); err != nil {
		return nil, err
	}
	return NewPlan(context.Background(), m.store(), request)
}

func apply(t *testing.T, m *memory, contents map[string][]byte, request Request) (*Plan, error) {
	t.Helper()
	plan, err := planned(m, contents, request)
	if err != nil {
		return nil, err
	}
	return plan, plan.Apply(context.Background())
}

func prune(ignore ...string) documents.Selection {
	return documents.Selection{Prune: true, Ignore: ignore}
}

// changes writes each change as subject name change, with a setting's values.
func changes(plan *Plan) []string {
	var lines []string
	for _, change := range plan.Changes {
		line := change.Subject + " " + change.Name + " " + change.Change
		if change.Before != "" {
			line += " " + change.Before + " → " + change.After
		}
		if len(change.UsedBy) > 0 {
			line += " used by " + strings.Join(change.UsedBy, ", ")
		}
		lines = append(lines, line)
	}
	return lines
}

func contains(t *testing.T, plan *Plan, want ...string) {
	t.Helper()
	got := changes(plan)
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("changes lack %q: %q", line, got)
		}
	}
}

func TestApply_SetsDeclaredValuesAndKeepsTheOthers(t *testing.T) {
	m := newMemory()
	m.parameters = map[string]string{"channel": "#old", "region": "eu"}
	m.secrets = map[string]string{"legacy-token": "stored"}
	plan, err := apply(t, m,
		files(
			"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n  tracker-url: {env: TRACKER}\n",
			"secrets.yaml", "type: secrets\nsecrets: [gitlab-token, legacy-token]\n",
			"registries.yaml", "type: registries\nregistries:\n  registry.example.com:\n    username: bot\n    password: {file: keys/registry.txt}\n",
			"execution.yaml", "type: execution\nmaxConcurrentJobs: 8\nlimits:\n  job: 2h\n",
		), Request{Values: Values{
			Environment: map[string]string{"GITLAB_TOKEN": "glpat-1", "TRACKER": "https://tracker:8443"},
			Files:       map[string]string{"keys/registry.txt": "p@ss\n"},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"channel": "#builds", "region": "eu", "tracker-url": "https://tracker:8443"}; !maps.Equal(m.parameters, want) {
		t.Errorf("parameters = %v", m.parameters)
	}
	if want := map[string]string{"gitlab-token": "glpat-1", "legacy-token": "stored"}; !maps.Equal(m.secrets, want) {
		t.Errorf("secrets = %v", m.secrets)
	}
	if got := m.registries["registry.example.com"]; got != [2]string{"bot", "p@ss"} {
		t.Errorf("registry = %v", got)
	}
	if m.settings.MaxConcurrentJobs != 8 || m.settings.Limits.Job != workflow.Duration(2*time.Hour) || m.settings.MaxRetryDelay != configuration.Defaults().MaxRetryDelay {
		t.Errorf("settings = %+v", m.settings)
	}
	contains(t, plan, "parameters channel updated", "parameters tracker-url created", "secrets gitlab-token created", "secrets legacy-token kept", "registries registry.example.com created", "execution limits.job updated 0s → 2h0m0s", "execution maxConcurrentJobs updated 4 → 8")
}

func TestApply_PruneDeletesUndeclaredExceptIgnored(t *testing.T) {
	m := newMemory()
	m.parameters = map[string]string{"channel": "#builds", "manual": "kept by hand", "stale": "x"}
	m.secrets = map[string]string{"old-token": "o", "hand-token": "h"}
	m.prices = map[string]execution.ModelPrice{"vertex_ai/old": {Model: "vertex_ai/old", Currency: "USD", Prices: map[string]string{"input": "1"}}, "openai/gpt-6-sol": {Model: "openai/gpt-6-sol", Currency: "USD", Prices: map[string]string{"input": "2"}}}
	m.settings.MaxRetryDelay = workflow.Duration(time.Hour)
	m.settings.CleanupTimeout = workflow.Duration(time.Minute)
	m.settings.Compute.Maximum.CPU = "4"
	plan, err := apply(t, m,
		files(
			"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n",
			"secrets.yaml", "type: secrets\nsecrets: {}\n",
			"prices.yaml", "type: prices\nmodels:\n  openai/gpt-6-sol: {currency: EUR, prices: {input: 1.9}}\n",
			"execution.yaml", "type: execution\nmaxConcurrentJobs: 6\n",
		), Request{Selection: prune("parameters/manual", "secrets/hand-token", "execution/cleanupTimeout", "prices/vertex_ai/old")})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"channel": "#builds", "manual": "kept by hand"}; !maps.Equal(m.parameters, want) {
		t.Errorf("parameters = %v", m.parameters)
	}
	if want := map[string]string{"hand-token": "h"}; !maps.Equal(m.secrets, want) {
		t.Errorf("secrets = %v", m.secrets)
	}
	if _, kept := m.prices["vertex_ai/old"]; !kept || m.prices["openai/gpt-6-sol"].Prices["input"] != "1.9" {
		t.Errorf("prices = %v", m.prices)
	}
	defaults := configuration.Defaults()
	if m.settings.MaxConcurrentJobs != 6 || m.settings.MaxRetryDelay != defaults.MaxRetryDelay || m.settings.Compute.Maximum.CPU != "" || m.settings.CleanupTimeout != workflow.Duration(time.Minute) {
		t.Errorf("settings = %+v", m.settings)
	}
	contains(t, plan, "parameters stale removed", "secrets old-token removed", "prices openai/gpt-6-sol updated", "execution compute.maximum.cpu updated 4 → unset")
}

func TestApply_StopsBeforeAnyChangeWhenAValueIsMissing(t *testing.T) {
	m := newMemory()
	m.registries = map[string][2]string{"registry.example.com": {"bot", "p"}}
	plan, err := planned(m, files(
		"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n",
		"secrets.yaml", "type: secrets\nsecrets:\n  board-token: {env: BOARD_API_TOKEN}\n",
		"registries.yaml", "type: registries\nregistries:\n  registry.example.com: {username: other}\n",
	), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []Missing{
		{Subject: "secrets", Name: "board-token", Problem: "no value in BOARD_API_TOKEN"},
		{Subject: "registries", Name: "registry.example.com", Problem: "the username changes, which needs the password in REGISTRY_EXAMPLE_COM_PASSWORD"},
	}; !slices.Equal(plan.Missing, want) {
		t.Fatalf("missing = %+v", plan.Missing)
	}
	if err := plan.Apply(context.Background()); err == nil || len(m.writes) != 0 {
		t.Fatalf("applied with missing values: %v, writes %v", err, m.writes)
	}
}

func TestPlan_RejectsInvalidConfiguration(t *testing.T) {
	m := newMemory()
	for _, test := range []struct{ file, problem string }{
		{"type: execution\nlanguages: {exchange: fr}\n", `config.yaml: unknown field "languages" in the type execution`},
		{"type: execution\nlimits: {jobs: 1h}\n", `unknown field "jobs"`},
		{"type: execution\nmaxConcurrentJobs: 0\n", "maxConcurrentJobs must be positive"},
		{"type: secrets\nsecrets:\n  token: plain\n", "never in the configuration"},
		{"type: parameters\nparameters:\n  port: 8080\n", "quote numbers and booleans"},
		{"type: prices\nmodels:\n  bad: {currency: usd, prices: {input: 1}}\n", "currency must contain three uppercase"},
		{"type: registries\nregistries:\n  registry.example.com: {password: }\n", "username is required"},
		{"type: parameters\nparameters: {a: x}\n---\ntype: parameters\nparameters: {a: y}\n", "config.yaml:4: parameters/a is also declared in config.yaml:1"},
		{"type: execution\nmaxConcurrentJobs: 2\n---\ntype: execution\nmaxConcurrentJobs: 3\n", "config.yaml:4: maxConcurrentJobs is also declared in config.yaml:1"},
		{"type: settings\n", "type must be one of"},
	} {
		_, err := planned(m, files("config.yaml", test.file), Request{})
		var problems *documents.Error
		if !errors.As(err, &problems) || !strings.Contains(err.Error(), test.problem) {
			t.Errorf("%q: error %v, want %q", test.file, err, test.problem)
		}
	}
	if len(m.writes) != 0 {
		t.Fatalf("refused files changed ordos: %v", m.writes)
	}
}

func TestDocuments_ApplyBackWithoutChanges(t *testing.T) {
	m := newMemory()
	m.parameters = map[string]string{"channel": "#builds", "motd": "line one\nline two\n", "empty": ""}
	m.secrets = map[string]string{"gitlab-token": "g"}
	m.registries = map[string][2]string{"registry.example.com": {"bot", "p"}}
	m.prices = map[string]execution.ModelPrice{"azure/gpt-6-luna": {Model: "azure/gpt-6-luna", Currency: "USD", Prices: map[string]string{"input": "0.1", "cached input": "0.000001"}}}
	m.settings.MaxConcurrentJobs = 8
	m.settings.Compute.Defaults.Requests.CPU = "500m"
	written, err := Documents(context.Background(), m.store(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(written)); !slices.Equal(got, []string{"audit.yaml", "execution.yaml", "indexing.yaml", "lifecycle.yaml", "parameters.yaml", "prices.yaml", "registries.yaml", "secrets.yaml"}) {
		t.Fatalf("files = %v", got)
	}
	if got := string(written["secrets.yaml"]); got != "type: secrets\nsecrets:\n  gitlab-token: {env: GITLAB_TOKEN}\n" {
		t.Fatalf("secrets.yaml = %q", got)
	}
	if got := string(written["audit.yaml"]); got != "type: audit\nclasses:\n  - writes\n  - refusals\nstdout: false\n" {
		t.Fatalf("audit.yaml = %q", got)
	}
	if got := string(written["prices.yaml"]); !strings.Contains(got, "cached input: 0.000001") {
		t.Fatalf("prices.yaml = %s", got)
	}
	plan, err := apply(t, m, written, Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != 0 {
		t.Fatalf("an export changed ordos: %v %q", m.writes, changes(plan))
	}
	contains(t, plan, "execution - unchanged", "indexing - unchanged", "audit - unchanged", "parameters motd unchanged", "secrets gitlab-token kept", "prices azure/gpt-6-luna unchanged")
	only, err := Documents(context.Background(), m.store(), []string{SecretsKind})
	if err != nil || len(only) != 1 || only["secrets.yaml"] == nil {
		t.Fatalf("one subject: %v, %v", only, err)
	}
}

func TestApply_AuditDocumentHoldsTheFieldsOfOneSetting(t *testing.T) {
	m := newMemory()
	m.settings.Audit.Stdout = true
	plan, err := apply(t, m, files("audit.yaml", "type: audit\nclasses: [reads]\n"), Request{Patch: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.settings.Audit.Classes, []audit.Class{audit.Reads}) || !m.settings.Audit.Stdout {
		t.Fatalf("audit = %+v", m.settings.Audit)
	}
	contains(t, plan, `audit classes updated ["writes","refusals"] → ["reads"]`)

	plan, err = apply(t, m, files("audit.yaml", "type: audit\n"), Request{Selection: documents.Selection{Ignore: []string{"audit/classes"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.settings.Audit.Classes, []audit.Class{audit.Reads}) || m.settings.Audit.Stdout {
		t.Fatalf("audit = %+v", m.settings.Audit)
	}
	contains(t, plan, "audit stdout updated true → false")

	for _, content := range []string{"type: audit\naudit: {stdout: true}\n", "type: audit\nlogs: {stdout: true}\n", "type: execution\naudit: {stdout: true}\n", "type: audit\nclasses: [writes, writes]\n", "type: audit\nclasses: [everything]\n"} {
		if _, err := apply(t, m, files("a.yaml", content), Request{}); err == nil {
			t.Errorf("%q was accepted", content)
		}
	}
}

func TestApply_LifecycleDocumentReplacesRulesAndMergesLimits(t *testing.T) {
	m := newMemory()
	plan, err := apply(t, m, files("lifecycle.yaml", "type: lifecycle\nrules:\n  - {kind: runs, runEndedFor: 90d}\nlimits:\n  scratch: {runGiB: 5}\n"), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.settings.Lifecycle; len(got.Rules) != 1 || got.Rules[0].RunEndedFor.String() != "90d" || got.Limits.Scratch.RunGiB != 5 || got.Limits.Memory != lifecycle.Defaults().Limits.Memory {
		t.Fatalf("lifecycle = %+v", got)
	}
	contains(t, plan, "lifecycle limits.scratch.runGiB updated 10 → 5")
	written, err := Documents(context.Background(), m.store(), []string{LifecycleKind})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(written["lifecycle.yaml"]); got != "type: lifecycle\nrules:\n  - kind: runs\n    runEndedFor: 90d\nlimits:\n  memory:\n    entryKiB: 64\n  knowledge:\n    entryKiB: 1024\n  scratch:\n    runGiB: 5\n  conversations:\n    conversationMiB: 16\n" {
		t.Fatalf("lifecycle.yaml = %q", got)
	}
	if _, err = apply(t, m, files("lifecycle.yaml", "type: lifecycle\n"), Request{}); err != nil || !reflect.DeepEqual(m.settings.Lifecycle, lifecycle.Defaults()) {
		t.Fatalf("lifecycle = %+v, %v", m.settings.Lifecycle, err)
	}
	for _, content := range []string{"rules: [{kind: runs, endedFor: 90d, elementClosedFor: 1d}]", "rules: [{kind: runs}]", "rules: [{kind: runs, runEndedFor: 90}]", "limits: {scratch: {runGiB: 0}}", "limits: {files: {entryKiB: 1}}"} {
		if _, err := apply(t, m, files("a.yaml", "type: lifecycle\n"+content+"\n"), Request{}); err == nil {
			t.Errorf("%q was accepted", content)
		}
	}
}

// uses answers what still uses each credential.
type uses struct{ parameters, secrets map[string][]string }

func (u uses) CredentialUses(context.Context) (map[string][]string, map[string][]string, error) {
	return u.parameters, u.secrets, nil
}

func TestApply_GivesDeclaredSettingsExactlyTheDeclaredState(t *testing.T) {
	defaults := configuration.Defaults()
	for _, test := range []struct {
		name    string
		request Request
		retry   workflow.Duration
		limit   workflow.Duration
	}{
		{"apply", Request{}, defaults.MaxRetryDelay, defaults.Limits.Job},
		{"patch", Request{Patch: true}, workflow.Duration(time.Hour), defaults.Limits.Job},
	} {
		m := newMemory()
		m.settings.MaxRetryDelay, m.settings.Limits.Job = workflow.Duration(time.Hour), workflow.Duration(time.Hour)
		m.settings.Audit.Stdout = true
		// The two documents declare one object; null returns a field to its default.
		_, err := apply(t, m, files("a.yaml", "type: execution\nmaxConcurrentJobs: 6\n---\ntype: execution\nlimits: {job: null}\n"), test.request)
		if err != nil {
			t.Fatal(err)
		}
		if m.settings.MaxConcurrentJobs != 6 || m.settings.MaxRetryDelay != test.retry || m.settings.Limits.Job != test.limit || !m.settings.Audit.Stdout {
			t.Errorf("%s: settings = %+v", test.name, m.settings)
		}
	}
}

func TestPatch_ChangesOnlyTheDeclaredFields(t *testing.T) {
	m := newMemory()
	m.registries["registry.example.com"] = [2]string{"bot", "old"}
	m.prices["m"] = execution.ModelPrice{Model: "m", Currency: "USD", Prices: map[string]string{"input": "1", "output": "2"}}
	_, err := apply(t, m, files("a.yaml", "type: registries\nregistries: {registry.example.com: {password: {env: NEW}}}\n---\ntype: prices\nmodels: {m: {prices: {input: 3}}}\n"),
		Request{Patch: true, Values: Values{Environment: map[string]string{"NEW": "new"}}})
	if err != nil {
		t.Fatal(err)
	}
	if m.registries["registry.example.com"] != [2]string{"bot", "new"} {
		t.Errorf("registries = %v", m.registries)
	}
	if got := m.prices["m"]; got.Currency != "USD" || got.Prices["input"] != "3" || got.Prices["output"] != "2" {
		t.Errorf("price = %+v", got)
	}
}

func TestPrune_CoversTheTypesHeldOrThePrefix(t *testing.T) {
	for _, test := range []struct {
		name      string
		selection documents.Selection
		want      []string
	}{
		{"types the documents hold", prune(), []string{"parameters build-image removed", "parameters region removed", "parameters used kept used by workflows/build"}},
		{"prefix", documents.Selection{Prune: true, Prefix: "parameters/build-"}, []string{"parameters build-image removed"}},
		{"type no document has", documents.Selection{Prune: true, Prefix: "secrets/"}, []string{"secrets token kept used by runs/r1", "secrets unused removed"}},
		{"definitions", documents.Selection{Prune: true, Prefix: "workflows/"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newMemory()
			m.parameters = map[string]string{"build-image": "x", "region": "eu", "used": "u"}
			m.secrets = map[string]string{"token": "t", "unused": "u"}
			read, err := documents.Read(files("a.yaml", "type: parameters\nparameters: {}\n---\ntype: workflow\nid: build\n"))
			if err != nil {
				t.Fatal(err)
			}
			store := m.store()
			store.Uses = uses{parameters: map[string][]string{"used": {"workflows/build"}}, secrets: map[string][]string{"token": {"runs/r1"}}}
			plan, err := NewPlan(t.Context(), store, Request{Documents: read, Selection: test.selection})
			if err != nil {
				t.Fatal(err)
			}
			if got := changes(plan); !slices.Equal(got, test.want) {
				t.Fatalf("changes = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDelete_DeletesDeclaredEntriesAndResetsDeclaredSettings(t *testing.T) {
	m := newMemory()
	m.parameters = map[string]string{"region": "eu", "used": "u", "kept": "k"}
	m.secrets = map[string]string{"token": "t", "other": "o"}
	m.registries = map[string][2]string{"registry.example.com": {"bot", "p"}}
	m.prices["m"] = execution.ModelPrice{Model: "m", Currency: "USD"}
	m.settings.MaxConcurrentJobs, m.settings.Audit.Stdout = 9, true
	contents := files(
		"parameters.yaml", "type: parameters\nparameters: {region: eu, used: u, kept: k, absent: a}\n",
		"secrets.yaml", "type: secrets\nsecrets: [token]\n",
		"registries.yaml", "type: registries\nregistries: {registry.example.com: {username: bot}}\n",
		"prices.yaml", "type: prices\nmodels: {m: }\n",
		"execution.yaml", "type: execution\nmaxConcurrentJobs: 9\n",
	)
	read, err := documents.Read(contents)
	if err != nil {
		t.Fatal(err)
	}
	store := m.store()
	store.Uses = uses{parameters: map[string][]string{"used": {"workflows/build"}}}
	plan, err := NewPlan(t.Context(), store, Request{Documents: read, Delete: true, Selection: documents.Selection{Ignore: []string{"parameters/kept"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"parameters region removed", "parameters used kept used by workflows/build", "prices m removed", "registries registry.example.com removed", "secrets token removed", "execution maxConcurrentJobs updated 9 → 4"}; !slices.Equal(slices.Sorted(slices.Values(changes(plan))), slices.Sorted(slices.Values(want))) {
		t.Fatalf("changes = %q, want %q", changes(plan), want)
	}
	if err := plan.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(m.parameters, map[string]string{"used": "u", "kept": "k"}) || !maps.Equal(m.secrets, map[string]string{"other": "o"}) || len(m.registries) != 0 || len(m.prices) != 0 {
		t.Errorf("left parameters %v, secrets %v, registries %v, prices %v", m.parameters, m.secrets, m.registries, m.prices)
	}
	if m.settings.MaxConcurrentJobs != configuration.Defaults().MaxConcurrentJobs || !m.settings.Audit.Stdout {
		t.Errorf("settings = %+v", m.settings)
	}
}

func TestReferences(t *testing.T) {
	read, err := documents.Read(files(
		"teams/web/secrets.yaml", "type: secrets\nsecrets:\n  gitlab-token:\n  board: {env: BOARD_API_TOKEN}\n  key: {file: keys/signing.pem}\n",
		"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n  url:\n",
		"registries.yaml", "type: registries\nregistries:\n  registry.gitlab.com: {username: bot}\n",
		"build.yaml", "type: workflow\nid: build\nworkflow: {}\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	environment, paths, err := References(read, documents.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"BOARD_API_TOKEN", "GITLAB_TOKEN", "REGISTRY_GITLAB_COM_PASSWORD", "URL"}; !slices.Equal(environment, want) {
		t.Errorf("environment = %v", environment)
	}
	if !slices.Equal(paths, []string{"teams/web/keys/signing.pem"}) {
		t.Errorf("paths = %v", paths)
	}
}

func TestParseEnv(t *testing.T) {
	values, err := ParseEnv("# local values\n\nexport PLAIN = value # comment\nQUOTED=\"a \\\"b\\\"\\nc\"\nSINGLE='$not #expanded'\nPEM=\"-----BEGIN-----\nline\n-----END-----\"\nAFTER=1\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PLAIN": "value", "QUOTED": "a \"b\"\nc", "SINGLE": "$not #expanded", "PEM": "-----BEGIN-----\nline\n-----END-----", "AFTER": "1"}
	if !maps.Equal(values, want) {
		t.Fatalf("values = %q", values)
	}
	for content, problem := range map[string]string{"NAME\n": "line 1: expected NAME=value", "A=1\nB=\"open\n": "line 2: unterminated", "A=\"x\" y\n": "unexpected text"} {
		if _, err := ParseEnv(content); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%q: %v, want %q", content, err, problem)
		}
	}
}

func TestEnvironmentNames(t *testing.T) {
	for name, want := range map[string]string{"gitlab-token": "GITLAB_TOKEN", "tracker.ca": "TRACKER_CA", "Key2": "KEY2"} {
		if got := EnvironmentName(name); got != want {
			t.Errorf("EnvironmentName(%q) = %q, want %q", name, got, want)
		}
	}
	if got := RegistryEnvironmentName("registry.gitlab.com"); got != "REGISTRY_GITLAB_COM_PASSWORD" {
		t.Errorf("registry variable = %q", got)
	}
}

func TestApplyRejectsAmbiguousDocuments(t *testing.T) {
	for _, content := range []string{
		"type: parameters\nparameters: {keep: value}\nparameters: {}\n",
		"type: parameters\ntype: secrets\nsecrets: []\n",
		"type: execution\nlimits: {job: 1h, job: 2h}\n",
		"type: parameters\nparameters: &values {keep: value}\nother: *values\n",
		"type: parameters\nparameters: {true: value}\n",
		"type: secrets\nsecrets: [null]\n",
		"type: secrets\nsecrets: {key: {env: null}}\n",
	} {
		t.Run(content, func(t *testing.T) {
			m := newMemory()
			m.parameters["keep"] = "stored"
			_, err := apply(t, m, files("config.yaml", content), Request{Selection: prune()})
			if err == nil || len(m.writes) != 0 {
				t.Fatalf("ambiguous input accepted: error %v, writes %v", err, m.writes)
			}
		})
	}
}

func TestPruneNormalizesRegistryHosts(t *testing.T) {
	m := newMemory()
	m.registries["registry.example.com"] = [2]string{"bot", "old"}
	plan, err := apply(t, m,
		files("registries.yaml", "type: registries\nregistries:\n  Registry.Example.Com: {username: bot}\n"),
		Request{Selection: prune(), Values: Values{Environment: map[string]string{"REGISTRY_EXAMPLE_COM_PASSWORD": "new"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.registries) != 1 || m.registries["registry.example.com"] != [2]string{"bot", "new"} {
		t.Fatalf("registry lost while pruning: %v, changes %v", m.registries, changes(plan))
	}
}

func TestDocumentsLargeParametersRoundTrip(t *testing.T) {
	m := newMemory()
	for index := 0; index < 17; index++ {
		m.parameters[fmt.Sprintf("value-%02d", index)] = strings.Repeat("x", 64<<10)
	}
	written, err := Documents(context.Background(), m.store(), []string{ParametersKind})
	if err != nil {
		t.Fatal(err)
	}
	if len(written["parameters.yaml"]) <= 1<<20 {
		t.Fatal("fixture must exceed the old 1 MiB limit")
	}
	target := newMemory()
	if _, err := apply(t, target, written, Request{}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(m.parameters, target.parameters) {
		t.Fatal("export did not round-trip")
	}
}

func TestDocumentsRefuseExportsBeyondImportLimit(t *testing.T) {
	m := newMemory()
	for index := 0; index < MaxTotalBytes/(64<<10)+1; index++ {
		m.parameters[fmt.Sprintf("value-%03d", index)] = strings.Repeat("x", 64<<10)
	}
	if _, err := Documents(context.Background(), m.store(), []string{ParametersKind}); err == nil {
		t.Fatal("produced an export beyond the import limit")
	}
	// The revision remains readable so that an oversized configuration can be reduced.
	if _, err := Revision(context.Background(), m.store(), []string{ParametersKind}); err != nil {
		t.Fatal(err)
	}
}

func TestApplyValidatesAllCredentialsBeforeApplying(t *testing.T) {
	for _, invalid := range []string{
		"type: parameters\nparameters: {good: value, '': value}\n",
		"type: parameters\nparameters: {' spaced ': value}\n",
		"type: secrets\nsecrets: [' spaced ']\n",
		"type: registries\nregistries: {'https://registry.example.com': {username: bot}}\n",
		"type: registries\nregistries: {registry.example.com: {username: ' bot '}}\n",
	} {
		m := newMemory()
		if _, err := apply(t, m, files("invalid.yaml", invalid), Request{}); err == nil {
			t.Errorf("accepted invalid credentials: %s", invalid)
		}
		if len(m.writes) > 0 {
			t.Fatalf("wrote before validation: %v", m.writes)
		}
	}
}

func TestParseEnvPreservesLiteralBackslashes(t *testing.T) {
	values, err := ParseEnv(`TOKEN="abc\q\path"` + "\n" + `SINGLE='abc\q\path' # comment`)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TOKEN", "SINGLE"} {
		if values[name] != `abc\q\path` {
			t.Errorf("%s lost literal backslashes", name)
		}
	}
}

func TestParseEnvRejectsTrailingTextAfterSingleQuote(t *testing.T) {
	if _, err := ParseEnv("TOKEN='first' discarded"); err == nil || !strings.Contains(err.Error(), "unexpected text") {
		t.Fatalf("expected trailing-text error, got %v", err)
	}
}

func TestApplyDistinguishesUnsetFromLiteralSettingValue(t *testing.T) {
	m := newMemory()
	for _, image := range []string{"unset", ""} {
		plan, err := apply(t, m, files("execution.yaml", "type: execution\nselftestImage: "+fmt.Sprintf("%q", image)+"\n"), Request{Patch: true})
		if err != nil {
			t.Fatal(err)
		}
		if m.settings.SelftestImage != image {
			t.Fatalf("selftest image = %q, want %q", m.settings.SelftestImage, image)
		}
		if len(plan.Changes) != 1 || plan.Changes[0].Change != Updated || plan.Changes[0].Before == plan.Changes[0].After {
			t.Fatalf("expected a distinct before/after preview, got %+v", plan.Changes)
		}
	}
}

func TestParseEnvPreservesSpacesInsideMultilineValue(t *testing.T) {
	values, err := ParseEnv("  MESSAGE=\"first  \n  second\"  # comment\nNEXT=ok\n")
	if err != nil {
		t.Fatal(err)
	}
	if values["MESSAGE"] != "first  \n  second" || values["NEXT"] != "ok" {
		t.Fatalf("parsed values = %#v", values)
	}
}

func TestApply_ExecutionDocumentLeavesTheLifecycleAlone(t *testing.T) {
	m := newMemory()
	m.settings.Lifecycle.Rules = nil
	docs, err := Documents(context.Background(), m.store(), []string{ExecutionKind})
	if err != nil || strings.Contains(string(docs["execution.yaml"]), "lifecycle") {
		t.Fatalf("execution export: %s, %v", docs, err)
	}
	if _, err := apply(t, m, files("execution.yaml", "type: execution\nlifecycle: {rules: []}\n"), Request{}); err == nil {
		t.Fatal("an execution document accepted lifecycle rules")
	}
	if _, err := apply(t, m, files("execution.yaml", "type: execution\n"), Request{}); err != nil || len(m.settings.Lifecycle.Rules) != 0 {
		t.Fatalf("an execution document changed the lifecycle: %v, %v", m.settings.Lifecycle, err)
	}
}
