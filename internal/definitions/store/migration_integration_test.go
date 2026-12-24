//go:build integration

package store_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// oldTrigger is the stored format before named triggers.
type oldTrigger struct {
	When       string `json:"when"`
	Workflow   string `json:"workflow"`
	Identifier string `json:"identifier"`
	Step       string `json:"step,omitempty"`
	Event      string `json:"event,omitempty"`
	Body       string `json:"body,omitempty"`
	DedupKey   string `json:"dedupKey,omitempty"`
}

// migrateOnly applies exactly the named schema files, with the same
// {{prefix}} substitution store.Schema uses, so a later call to the full
// current schema sees them as already applied and runs only what follows.
func migrateOnly(t *testing.T, database *db.Database, name, prefix string, files ...string) {
	t.Helper()
	mapped := fstest.MapFS{}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join("schema", file))
		if err != nil {
			t.Fatal(err)
		}
		mapped[file] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(string(data), "{{prefix}}", prefix))}
	}
	if err := database.Migrate(t.Context(), name, mapped); err != nil {
		t.Fatal(err)
	}
}

func TestHookSubscriptionMigration_MovesWorkflowAndStepOntoWorkflows(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	workflowName, workflowFiles, err := workflowstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), workflowName, workflowFiles); err != nil {
		t.Fatal(err)
	}
	// Apply only the pre-migration project schema, as an existing deployment
	// would have it before upgrading past this migration.
	migrateOnly(t, database, "definitions-store:"+prefix, prefix, "0001-definitions.sql")

	workflowIDs := []string{"triage", "build", "test", "package", "deploy", "release", "notify"}
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		for _, id := range workflowIDs {
			spec := map[string]any{"Steps": []map[string]any{{"Name": "start"}, {"Name": "finish"}}}
			data, err := json.Marshal(spec)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO "+prefix+"workflows (id, spec) VALUES (?, ?)", id, string(data)); err != nil {
				return err
			}
		}
		// 24 triggers naming 7 workflows directly, mirroring the real ordos-board
		// endpoint: several workflows receive more than one trigger, one
		// trigger carries an explicit starting step, another selects a body.
		var triggers []oldTrigger
		for i := range 24 {
			workflow := workflowIDs[i%len(workflowIDs)]
			trigger := oldTrigger{When: "true", Workflow: workflow, Identifier: "'issue/' + string(body.id)", Event: "updated"}
			if i == 3 {
				trigger.Step = "finish"
			}
			if i == 5 {
				trigger.Body = "body.payload"
			}
			if i == 7 {
				trigger.DedupKey = "headers['x-delivery']"
			}
			triggers = append(triggers, trigger)
		}
		data, err := json.Marshal(triggers)
		if err != nil {
			return err
		}
		definition := map[string]any{
			"path":     "/hooks/ordos-board",
			"proof":    map[string]any{"type": "none"},
			"triggers": json.RawMessage(data),
		}
		encoded, err := json.Marshal(definition)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO "+prefix+"hook_endpoints (id, revision, definition) VALUES (?, 1, ?)", "ordos-board", string(encoded)); err != nil {
			return err
		}
		for _, id := range workflowIDs {
			if _, err := tx.Exec("INSERT INTO "+prefix+"hook_workflows (endpoint_id, workflow_id) VALUES (?, ?)", "ordos-board", id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	name, files, err := store.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}

	type migratedSpec struct {
		Triggers []migratedSubscription
	}
	perWorkflow := make(map[string][]migratedSubscription)
	err = database.Read(t.Context(), func(tx *sql.Tx) error {
		for _, id := range workflowIDs {
			var data string
			if err := tx.QueryRow("SELECT spec FROM "+prefix+"workflows WHERE id = ?", id).Scan(&data); err != nil {
				return err
			}
			var spec migratedSpec
			if err := json.Unmarshal([]byte(data), &spec); err != nil {
				return err
			}
			perWorkflow[id] = spec.Triggers
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	total := 0
	seenNames := make(map[string]bool)
	for _, id := range workflowIDs {
		total += len(perWorkflow[id])
		for _, subscription := range perWorkflow[id] {
			if subscription.Endpoint != "ordos-board" {
				t.Fatalf("workflow %s: subscription named endpoint %q, want ordos-board", id, subscription.Endpoint)
			}
			if seenNames[id+"/"+subscription.Trigger] {
				t.Fatalf("workflow %s: duplicate subscription to trigger %s", id, subscription.Trigger)
			}
			seenNames[id+"/"+subscription.Trigger] = true
		}
	}
	if total != 24 {
		t.Fatalf("workflows collected %d subscriptions, want 24", total)
	}
	if got := perWorkflow[workflowIDs[3%len(workflowIDs)]]; !containsStep(got, "trigger-3", "finish") {
		t.Fatalf("workflow %s subscriptions = %+v, want trigger-3 starting at finish", workflowIDs[3%len(workflowIDs)], got)
	}

	var definition string
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT definition FROM "+prefix+"hook_endpoints WHERE id = ?", "ordos-board").Scan(&definition)
	}); err != nil {
		t.Fatal(err)
	}
	var migratedEndpoint struct {
		Triggers map[string]struct {
			When       string
			Identifier string
			Event      string
			Body       string
			DedupKey   string
		} `json:"triggers"`
	}
	if err := json.Unmarshal([]byte(definition), &migratedEndpoint); err != nil {
		t.Fatal(err)
	}
	if len(migratedEndpoint.Triggers) != 24 {
		t.Fatalf("endpoint kept %d named triggers, want 24", len(migratedEndpoint.Triggers))
	}
	if trigger, ok := migratedEndpoint.Triggers["trigger-5"]; !ok || trigger.Body != "body.payload" {
		t.Fatalf("trigger-5 = %+v, ok=%v, want the preserved body expression", trigger, ok)
	}
	if trigger, ok := migratedEndpoint.Triggers["trigger-7"]; !ok || trigger.DedupKey != "headers['x-delivery']" {
		t.Fatalf("trigger-7 = %+v, ok=%v, want the preserved dedupKey expression", trigger, ok)
	}
	if strings.Contains(definition, `"workflow"`) || strings.Contains(definition, `"step"`) {
		t.Fatalf("migrated definition still carries a trigger-owned workflow or step: %s", definition)
	}

	// Re-migrating an already-migrated schema is a no-op: the ledger already
	// records 0002, so a further call must not re-run it against data that
	// no longer has a "workflow" field to read.
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
}

// migratedSubscription mirrors one workflow.TriggerSubscription entry as JSON.
type migratedSubscription struct{ Endpoint, Trigger, Step string }

func containsStep(subscriptions []migratedSubscription, trigger, step string) bool {
	for _, subscription := range subscriptions {
		if subscription.Trigger == trigger {
			return subscription.Step == step
		}
	}
	return false
}

func TestHookSubscriptionMigration_PreservesDraft(t *testing.T) {
	for _, workflowID := range []string{"build", "renamed", ""} {
		t.Run("workflow="+workflowID, func(t *testing.T) {
			const prefix = "ordos_"
			database, err := db.Memory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.Close() })
			name, files, err := workflowstore.Schema(prefix)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Migrate(t.Context(), name, files); err != nil {
				t.Fatal(err)
			}
			migrateOnly(t, database, "definitions-store:"+prefix, prefix, "0001-definitions.sql")
			draft := `{"Workflows":{"build":{"Steps":[{"Name":"finish"}]}},"Endpoints":{"forge":{"path":"/hooks/unpublished","proof":{"type":"none"},"triggers":[{"when":"true","identifier":"body.id","workflow":"build","step":"finish"}]}}}`
			if workflowID == "" {
				draft = strings.Replace(draft, `"Workflows":{"build":{"Steps":[{"Name":"finish"}]}}`, `"Workflows":{}`, 1)
			} else if workflowID != "build" {
				draft = strings.Replace(draft, `"build":`, `"renamed":`, 1)
			}
			if err := database.Write(t.Context(), func(tx *sql.Tx) error {
				_, err := tx.Exec("INSERT INTO ordos_definitions_drafts(id, definitions) VALUES (?, ?)", "draft", draft)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			name, files, err = store.Schema(prefix)
			if err != nil {
				t.Fatal(err)
			}
			migrationErr := database.Migrate(t.Context(), name, files)
			if workflowID == "build" && migrationErr != nil {
				t.Fatal(migrationErr)
			}
			if workflowID != "build" && (migrationErr == nil || !strings.Contains(migrationErr.Error(), "missing workflow")) {
				t.Fatalf("migration error = %v, want missing workflow", migrationErr)
			}
			var data string
			if err := database.Read(t.Context(), func(tx *sql.Tx) error {
				return tx.QueryRow("SELECT definitions FROM ordos_definitions_drafts WHERE id='draft'").Scan(&data)
			}); err != nil {
				t.Fatal(err)
			}
			if workflowID != "build" {
				if data != draft {
					t.Fatalf("migration changed the invalid draft: %s", data)
				}
				return
			}
			var defs definitions.Definitions
			if err := json.Unmarshal([]byte(data), &defs); err != nil {
				t.Fatal(err)
			}
			subscriptions := defs.Workflows["build"].Triggers
			if len(subscriptions) != 1 || subscriptions[0].Endpoint != "forge" || subscriptions[0].Trigger != "trigger-0" || subscriptions[0].Step != "finish" {
				t.Fatalf("subscriptions = %+v", subscriptions)
			}
			endpoint := defs.Endpoints["forge"]
			if endpoint.Path != "/hooks/unpublished" || endpoint.Triggers["trigger-0"].Identifier != "body.id" {
				t.Fatalf("endpoint = %+v", endpoint)
			}
		})
	}
}

func TestTriggerRenamePreservesSubscriptions(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	workflowName, workflowFiles, err := workflowstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), workflowName, workflowFiles); err != nil {
		t.Fatal(err)
	}
	// Seed the stored shape used before the rename.
	migrateOnly(t, database, "definitions-store:"+prefix, prefix, "0001-definitions.sql", "0002-hook-subscriptions.sql", "0003-draft-hook-subscriptions.sql")

	spec := `{"Steps":[{"Name":"finish"}],"IncomingHooks":[{"Endpoint":"forge","Trigger":"trigger-0","Step":"finish"}]}`
	draft := `{"Workflows":{"build":{"Steps":[{"Name":"finish"}],"IncomingHooks":[{"Endpoint":"forge","Trigger":"trigger-0","Step":"finish"}]}},"Endpoints":{}}`
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO "+prefix+"workflows (id, spec) VALUES (?, ?)", "build", spec); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO "+prefix+"definitions_drafts(id, definitions) VALUES (?, ?)", "draft", draft)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	name, files, err := store.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}

	var migratedSpec string
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT spec FROM "+prefix+"workflows WHERE id = ?", "build").Scan(&migratedSpec)
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(migratedSpec, "IncomingHooks") {
		t.Fatalf("workflow spec still carries IncomingHooks: %s", migratedSpec)
	}
	var decodedSpec struct {
		Triggers []migratedSubscription
	}
	if err := json.Unmarshal([]byte(migratedSpec), &decodedSpec); err != nil {
		t.Fatal(err)
	}
	if len(decodedSpec.Triggers) != 1 || decodedSpec.Triggers[0].Endpoint != "forge" || decodedSpec.Triggers[0].Trigger != "trigger-0" || decodedSpec.Triggers[0].Step != "finish" {
		t.Fatalf("migrated triggers = %+v", decodedSpec.Triggers)
	}

	var migratedDraft string
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT definitions FROM " + prefix + "definitions_drafts WHERE id='draft'").Scan(&migratedDraft)
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(migratedDraft, "IncomingHooks") {
		t.Fatalf("draft still carries IncomingHooks: %s", migratedDraft)
	}
	var defs definitions.Definitions
	if err := json.Unmarshal([]byte(migratedDraft), &defs); err != nil {
		t.Fatal(err)
	}
	subscriptions := defs.Workflows["build"].Triggers
	if len(subscriptions) != 1 || subscriptions[0].Endpoint != "forge" || subscriptions[0].Trigger != "trigger-0" || subscriptions[0].Step != "finish" {
		t.Fatalf("draft subscriptions = %+v", subscriptions)
	}

	// Re-migrating an already-migrated schema is a no-op.
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
}

// definitionsBeforeVersions applies ordos schema that predates
// definitions versions and stores the given published workflows and triggers.
// A workflow named "selftest" is stored as the server's reserved workflow.
func definitionsBeforeVersions(t *testing.T, database *db.Database, prefix string, workflows map[string]workflow.Spec[definitions.Job], triggers map[string]definitions.EndpointDeclaration) {
	t.Helper()
	name, files, err := workflowstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	migrateOnly(t, database, "definitions-store:"+prefix, prefix, "0001-definitions.sql", "0002-hook-subscriptions.sql", "0003-draft-hook-subscriptions.sql", "0004-trigger-subscriptions-rename.sql", "0005-draft-revisions.sql")
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		for id, spec := range workflows {
			data, err := json.Marshal(spec)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO "+prefix+"workflows (id, spec, revision, reserved) VALUES (?, ?, 3, ?)", id, string(data), id == "selftest"); err != nil {
				return err
			}
		}
		for id, declaration := range triggers {
			data, err := json.Marshal(declaration)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO "+prefix+"hook_endpoints (id, revision, definition) VALUES (?, 2, ?)", id, string(data)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDefinitionsVersionsMigration_RecordsPublishedDefinitionsAsVersionOne(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	definitionsBeforeVersions(t, database, prefix,
		map[string]workflow.Spec[definitions.Job]{"build": draftWorkflow(""), "selftest": draftWorkflow("")},
		map[string]definitions.EndpointDeclaration{"hook": hookDefinition("/api/v1/hooks/build", "push")})

	// The migration records the time with millisecond precision.
	before := time.Now().Truncate(time.Millisecond)
	defs, _ := publishingStores(t, database, prefix)
	after := time.Now().Add(time.Millisecond)
	published := publishedDefinitions(t, defs)
	version, err := defs.GetVersion(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if version.Author != "migration" || version.PublishedAt.Before(before) || version.PublishedAt.After(after) || len(version.Metadata) != 0 {
		t.Fatalf("migrated version = %+v, want author migration at upgrade time", version)
	}
	if !reflect.DeepEqual(version.Definitions, published) || len(version.Definitions.Workflows) != 1 || len(version.Definitions.Endpoints) != 1 {
		t.Fatalf("migrated version holds %+v, want the published build workflow and hook trigger %+v", version.Definitions, published)
	}

	// A restart applies no migration again and records no other version.
	defs, _ = publishingStores(t, database, prefix)
	page, err := defs.ListVersions(t.Context(), definitions.VersionQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].Number != 1 {
		t.Fatalf("versions after restart = %+v, %v; want version 1 alone", page, err)
	}
	draft := editDraft(t, defs, func(d *definitions.Definitions) { d.Workflows["release"] = draftWorkflow("") })
	if number, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: time.Now()}); err != nil || number != 2 {
		t.Fatalf("first publication after upgrade = %d, %v; want version 2", number, err)
	}
}

func TestDefinitionsVersionsMigration_WithoutPublishedDefinitionsRecordsNone(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	// The server's reserved workflow alone is not a published definition.
	definitionsBeforeVersions(t, database, prefix, map[string]workflow.Spec[definitions.Job]{"selftest": draftWorkflow("")}, nil)

	defs, _ := publishingStores(t, database, prefix)
	page, err := defs.ListVersions(t.Context(), definitions.VersionQuery{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("versions = %+v, %v; want none", page, err)
	}
	draft := editDraft(t, defs, func(d *definitions.Definitions) { d.Workflows["build"] = draftWorkflow("") })
	if number, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: time.Now()}); err != nil || number != 1 {
		t.Fatalf("first publication = %d, %v; want version 1", number, err)
	}
}

func TestDraftAuthorsMigration_EarlierRevisionsHaveNoAuthor(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, files, err := workflowstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	migrateOnly(t, database, "definitions-store:"+prefix, prefix, "0001-definitions.sql", "0002-hook-subscriptions.sql", "0003-draft-hook-subscriptions.sql", "0004-trigger-subscriptions-rename.sql", "0005-draft-revisions.sql", "0006-definitions-versions.sql")
	// A draft saved twice by the previous server, without authors.
	earlier, err := json.Marshal(definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{}, Endpoints: map[string]definitions.EndpointDeclaration{}})
	if err != nil {
		t.Fatal(err)
	}
	later, err := json.Marshal(definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{"build": draftWorkflow("")}, Endpoints: map[string]definitions.EndpointDeclaration{}})
	if err != nil {
		t.Fatal(err)
	}
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO "+prefix+"definitions_drafts (id, definitions, revision) VALUES ('draft', ?, 2)", string(later)); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO "+prefix+"definitions_draft_revisions (draft_id, revision, definitions) VALUES ('draft', 1, ?), ('draft', 2, ?)", string(earlier), string(later))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	defs, _ := publishingStores(t, database, prefix)
	current, err := defs.GetDraft(t.Context(), "draft")
	if err != nil || current.Revision != 2 || current.Author != "" || !current.SavedAt.IsZero() || len(current.Definitions.Workflows) != 1 {
		t.Fatalf("current draft = %+v, %v; want revision 2 without author or time", current, err)
	}
	first, err := defs.GetDraftRevision(t.Context(), "draft", 1)
	if err != nil || first.Author != "" || !first.SavedAt.IsZero() || len(first.Definitions.Workflows) != 0 {
		t.Fatalf("revision 1 = %+v, %v; want its definitions without author or time", first, err)
	}
	var changed *definitions.DraftChangedError
	if _, err := defs.SaveDraft(t.Context(), "draft", first.Definitions, 1, definitions.DraftEdit{Author: "alice", At: time.Now()}); !errors.As(err, &changed) || *changed != (definitions.DraftChangedError{Revision: 2}) {
		t.Fatalf("stale save = %v, want revision 2 without author or time", err)
	}
	at := time.Date(2026, 10, 14, 9, 30, 0, 0, time.UTC)
	if _, err := defs.SaveDraft(t.Context(), "draft", current.Definitions, 2, definitions.DraftEdit{Author: "alice", At: at}); err != nil {
		t.Fatal(err)
	}
	if third, err := defs.GetDraftRevision(t.Context(), "draft", 3); err != nil || third.Author != "alice" || !third.SavedAt.Equal(at) {
		t.Fatalf("revision 3 = %+v, %v; want alice's save", third, err)
	}
	if second, err := defs.GetDraftRevision(t.Context(), "draft", 2); err != nil || second.Author != "" || !second.SavedAt.IsZero() {
		t.Fatalf("revision 2 after a save = %+v, %v", second, err)
	}
}

func TestDefinitionsVersionsMigration_UnchangedDefinitionsKeepVersionOne(t *testing.T) {
	const prefix = "ordos_"
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	definitionsBeforeVersions(t, database, prefix,
		map[string]workflow.Spec[definitions.Job]{"build": draftWorkflow(""), "selftest": draftWorkflow("")},
		map[string]definitions.EndpointDeclaration{"hook": hookDefinition("/api/v1/hooks/build", "push")})
	defs, workflows := publishingStores(t, database, prefix)
	draft := editDraft(t, defs, func(d *definitions.Definitions) { d.Workflows["release"] = draftWorkflow("") })
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: time.Now()}); err != nil {
		t.Fatal(err)
	}

	revisions := map[string]int64{}
	for _, id := range []string{"build", "release"} {
		published, err := workflows.GetWorkflow(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		revisions[id] = published.Revision
	}
	changes, err := defs.WorkflowChanges(t.Context(), revisions)
	if err != nil {
		t.Fatal(err)
	}
	if shown, want := showChanges(changes), map[string]string{"build": "1 migration", "release": "2 alice"}; !reflect.DeepEqual(shown, want) {
		t.Fatalf("workflow changes = %v, want %v", shown, want)
	}
	hook, err := defs.GetTrigger(t.Context(), "hook")
	if err != nil {
		t.Fatal(err)
	}
	changes, err = defs.TriggerChanges(t.Context(), map[string]int64{"hook": hook.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if shown, want := showChanges(changes), map[string]string{"hook": "1 migration"}; !reflect.DeepEqual(shown, want) {
		t.Fatalf("trigger changes = %v, want %v", shown, want)
	}
}

func TestHookMigrationHistoricalDigests(t *testing.T) {
	ctx := t.Context()
	database, err := db.Memory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func(string) (string, fs.FS, error){workflowstore.Schema, store.Schema} {
		name, files, err := schema("ordos_")
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(ctx, name, files); err != nil {
			t.Fatal(err)
		}
	}
	name, files, err := store.Schema("ordos_")
	if err != nil {
		t.Fatal(err)
	}
	// Digests from the original release, after prefix substitution.
	legacy := map[string]string{
		"0002-hook-subscriptions.sql":           "9a1212a59e4e4d1bb73ad301d0a2d4f24da84c0a29f584a51aa8056bbe7e1c70",
		"0003-draft-hook-subscriptions.sql":     "5519975a68703ac0ae3dd0d54aae932bfc7d9cad099432aca35b614f5eda3f24",
		"0004-trigger-subscriptions-rename.sql": "8a3ad546a0ffe488ebcb4157c8942880d777addad8d9ba747bbe25f80e2cf706",
	}
	setDigests := func() {
		t.Helper()
		if err := database.Write(ctx, func(tx *sql.Tx) error {
			for file, hash := range legacy {
				if _, err := tx.Exec("UPDATE migrations SET digest=? WHERE schema=? AND name=?", hash, name, file); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	setDigests()
	if err := database.Migrate(ctx, name, files); err != nil {
		t.Fatal(err)
	}
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		for file, want := range legacy {
			var got string
			if err := tx.QueryRow("SELECT digest FROM migrations WHERE schema=? AND name=?", name, file).Scan(&got); err != nil {
				return err
			}
			if got != want {
				t.Errorf("%s digest changed to %s", file, got)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	legacy["0002-hook-subscriptions.sql"] = legacy["0003-draft-hook-subscriptions.sql"]
	setDigests()
	if err := database.Migrate(ctx, name, files); err == nil || !strings.Contains(err.Error(), "has changed since it was applied") {
		t.Fatalf("unexpected migration result: %v", err)
	}
}
