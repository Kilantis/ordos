//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// publishedDefinitions reads the published definitions in the shape of a version.
func publishedDefinitions(t *testing.T, defs *store.Store) definitions.Definitions {
	t.Helper()
	snapshot, err := defs.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	published := definitions.Definitions{Workflows: snapshot.Workflows, Endpoints: map[string]definitions.EndpointDeclaration{}}
	for _, endpoint := range snapshot.Endpoints {
		published.Endpoints[endpoint.ID] = endpoint.Definition
	}
	return published
}

// editDraft creates a draft, applies change and saves it.
func editDraft(t *testing.T, defs *store.Store, change func(*definitions.Definitions)) definitions.Draft {
	t.Helper()
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	change(&draft.Definitions)
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func currentVersion(t *testing.T, database *db.Database, defs *store.Store) int64 {
	t.Helper()
	var number int64
	err := database.Read(t.Context(), func(tx *sql.Tx) (err error) {
		number, err = defs.CurrentVersionTx(t.Context(), tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return number
}

func TestVersions_EachPublicationRecordsThePublishedDefinitions(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	if err := workflows.PutReservedWorkflow(t.Context(), "selftest", draftWorkflow("")); err != nil {
		t.Fatal(err)
	}
	if got := currentVersion(t, database, defs); got != 0 {
		t.Fatalf("version before any publication = %d, want 0", got)
	}

	firstAt := time.Date(2026, 10, 14, 9, 30, 0, 123456789, time.FixedZone("Paris", 2*60*60))
	draft := editDraft(t, defs, func(d *definitions.Definitions) {
		d.Workflows["build"] = draftWorkflow("")
		d.Endpoints["hook"] = hookDefinition("/api/v1/hooks/build", "push")
	})
	number, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", Name: "Premier jet", Metadata: map[string]string{"ticket": "FAC-12"}, At: firstAt})
	if err != nil || number != 1 {
		t.Fatalf("first publication = %d, %v; want version 1", number, err)
	}
	first := publishedDefinitions(t, defs)

	draft = editDraft(t, defs, func(d *definitions.Definitions) {
		changed := draftWorkflow("")
		changed.Priority = 3
		d.Workflows["build"] = changed
		d.Workflows["release"] = draftWorkflow("")
		delete(d.Endpoints, "hook")
	})
	number, err = defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "bob", At: firstAt.Add(time.Hour)})
	if err != nil || number != 2 {
		t.Fatalf("second publication = %d, %v; want version 2", number, err)
	}
	second := publishedDefinitions(t, defs)

	version, err := defs.GetVersion(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if version.Number != 1 || version.Author != "alice" || version.Name != "Premier jet" || !version.PublishedAt.Equal(firstAt) || !reflect.DeepEqual(version.Metadata, map[string]string{"ticket": "FAC-12"}) {
		t.Fatalf("version 1 record = %+v", version)
	}
	if !reflect.DeepEqual(version.Definitions, first) {
		t.Fatalf("version 1 definitions = %+v, want those published by the first publication %+v", version.Definitions, first)
	}
	if _, found := version.Definitions.Workflows["selftest"]; found {
		t.Fatal("a version contains the server's reserved workflow")
	}
	version, err = defs.GetVersion(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if version.Author != "bob" || version.Name != "" || len(version.Metadata) != 0 || !reflect.DeepEqual(version.Definitions, second) {
		t.Fatalf("version 2 = %+v, want bob's publication of %+v", version, second)
	}
	if _, err := defs.GetVersion(t.Context(), 3); !errors.Is(err, definitions.ErrNoVersion) {
		t.Fatalf("missing version: %v", err)
	}

	page, err := defs.ListVersions(t.Context(), definitions.VersionQuery{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Number != 2 || page.Next == "" {
		t.Fatalf("first page = %+v, %v; want version 2 and a continuation", page, err)
	}
	if page.Items[0].Definitions.Workflows != nil {
		t.Fatal("a listing carries definitions")
	}
	page, err = defs.ListVersions(t.Context(), definitions.VersionQuery{Limit: 1, Cursor: page.Next})
	if err != nil || len(page.Items) != 1 || page.Items[0].Number != 1 || page.Items[0].Author != "alice" || page.Items[0].Name != "Premier jet" || page.Next != "" {
		t.Fatalf("last page = %+v, %v; want version 1 alone", page, err)
	}

	build, err := workflows.GetWorkflow(t.Context(), "build")
	if err != nil || build.DefinitionsVersion != 2 {
		t.Fatalf("published workflow read = %+v, %v; want definitions version 2", build, err)
	}
	reserved, err := workflows.GetWorkflow(t.Context(), "selftest")
	if err != nil || reserved.DefinitionsVersion != 0 {
		t.Fatalf("reserved workflow read = %+v, %v; want no definitions version", reserved, err)
	}
}

func TestVersions_FailedPublicationsRecordNone(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, _ := draftStores(t, database)
	draft := editDraft(t, defs, func(d *definitions.Definitions) { d.Workflows["build"] = draftWorkflow("") })
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: time.Now()}); err != nil {
		t.Fatal(err)
	}

	draft = editDraft(t, defs, func(d *definitions.Definitions) { d.Workflows["release"] = draftWorkflow("") })
	var refusal *definitions.Refusal
	invalid := definitions.Publication{Author: "alice", Metadata: map[string]string{"Ticket": "FAC-12"}, At: time.Now()}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, invalid); !errors.As(err, &refusal) {
		t.Fatalf("invalid metadata: %v", err)
	}
	if _, err := defs.GetDraft(t.Context(), draft.ID); err != nil {
		t.Fatalf("a refused publication consumed the draft: %v", err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision-1, definitions.Publication{At: time.Now()}); !errors.Is(err, definitions.ErrDraftChanged) {
		t.Fatalf("stale publication: %v", err)
	}
	if err := defs.CheckDraft(t.Context(), draft.ID, definitions.PublicationChecks{}); err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Workflows["release"] = draftWorkflow("missing")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	var invalidDefinitions *workflow.Refusal
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{At: time.Now()}); !errors.As(err, &invalidDefinitions) {
		t.Fatalf("invalid definitions: %v", err)
	}
	if got := currentVersion(t, database, defs); got != 1 {
		t.Fatalf("version after refused publications = %d, want 1", got)
	}

	draft.Definitions.Workflows["release"] = draftWorkflow("")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	if number, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{At: time.Now()}); err != nil || number != 2 {
		t.Fatalf("publication after refusals = %d, %v; want version 2", number, err)
	}
}

func TestVersions_LastChangeOfEachDefinition(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	if err := workflows.PutReservedWorkflow(t.Context(), "selftest", draftWorkflow("")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)
	publish := func(author string, change func(*definitions.Definitions)) {
		t.Helper()
		draft := editDraft(t, defs, change)
		if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: author, At: at}); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Hour)
	}
	changed := draftWorkflow("")
	changed.Priority = 2
	publish("alice", func(d *definitions.Definitions) {
		for _, id := range []string{"steady", "edited", "recreated"} {
			d.Workflows[id] = draftWorkflow("")
		}
		d.Endpoints["steady"] = hookDefinition("/api/v1/hooks/steady", "push")
		d.Endpoints["edited"] = hookDefinition("/api/v1/hooks/edited", "push")
	})
	publish("bob", func(d *definitions.Definitions) {
		d.Workflows["edited"] = changed
		delete(d.Workflows, "recreated")
		d.Endpoints["edited"] = hookDefinition("/api/v1/hooks/edited", "push", "merge")
	})
	// The recreated workflow starts again at revision 1, the revision version 1 recorded.
	publish("carol", func(d *definitions.Definitions) { d.Workflows["recreated"] = draftWorkflow("") })
	publish("dave", func(d *definitions.Definitions) { d.Workflows["added"] = draftWorkflow("") })

	revisions := map[string]int64{"unknown": 1}
	for _, id := range []string{"steady", "edited", "recreated", "added", "selftest"} {
		published, err := workflows.GetWorkflow(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		revisions[id] = published.Revision
	}
	if revisions["recreated"] != 1 {
		t.Fatalf("recreated workflow revision = %d, want 1", revisions["recreated"])
	}
	got, err := defs.WorkflowChanges(t.Context(), revisions)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"steady": "1 alice", "edited": "2 bob", "recreated": "3 carol", "added": "4 dave"}
	if shown := showChanges(got); !reflect.DeepEqual(shown, want) {
		t.Fatalf("workflow changes = %v, want %v without the reserved workflow or an unrecorded revision", shown, want)
	}
	if !got["edited"].PublishedAt.Equal(time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("edited workflow changed at %v, want the time of version 2", got["edited"].PublishedAt)
	}

	triggers := map[string]int64{}
	for _, id := range []string{"steady", "edited"} {
		published, err := defs.GetTrigger(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		triggers[id] = published.Revision
	}
	got, err = defs.TriggerChanges(t.Context(), triggers)
	if err != nil {
		t.Fatal(err)
	}
	if shown, want := showChanges(got), map[string]string{"steady": "1 alice", "edited": "2 bob"}; !reflect.DeepEqual(shown, want) {
		t.Fatalf("trigger changes = %v, want %v", shown, want)
	}
}

// showChanges summarizes each definition's last change as "version author".
func showChanges(changes map[string]definitions.Version) map[string]string {
	shown := make(map[string]string, len(changes))
	for id, version := range changes {
		shown[id] = fmt.Sprintf("%d %s", version.Number, version.Author)
	}
	return shown
}
