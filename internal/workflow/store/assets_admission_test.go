//go:build integration

package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"io/fs"
	"testing"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// A run reads the assets it was admitted with. Admission snapshots the asset
// collection, so a later deletion leaves the run's copy intact, and replaying
// the same admission neither refreshes nor fails on that snapshot.
func TestStore_AdmissionCapturesAssetsWithoutRefreshingOnReplay(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func(string) (string, fs.FS, error){workflowstore.Schema, definitionsstore.Schema} {
		name, files, err := schema("ordos_")
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, objectstore.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	blobs, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })
	catalog := objectstore.New(database, blobs.Files(), activity.New(database))
	repository, err := workflowstore.New[definitions.Job](database, "ordos_", workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	repository.SetRunInitializer(func(ctx context.Context, tx *sql.Tx, runID string) error {
		return catalog.Snapshot(ctx, tx, "assets", "run/"+runID+"/assets")
	})
	address := objects.Address{Namespace: "assets", Key: "tools/compile"}
	if _, err := catalog.Put(t.Context(), address, objects.Object{Mode: 0o755}, bytes.NewReader([]byte("old")), 3, objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	spec := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "build", Jobs: []workflow.Job[definitions.Job]{{Name: "compile", Spec: definitions.Job{}}}}}}
	if err := repository.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	captured, err := repository.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	request := workflow.RunAdmission[definitions.Job]{
		Run:        workflow.Run{ID: "pending", Spec: workflow.RunSpec{WorkflowID: "build", WorkflowRevision: captured.Revision}, Status: workflow.RunStatus{State: workflow.RunQueued}},
		Definition: captured.Spec, Identity: &workflow.Admission{Key: "delivery", Fingerprint: "request"},
	}
	if _, err := repository.AdmitRun(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Delete(t.Context(), address, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.AdmitRun(t.Context(), request); err != nil {
		t.Fatalf("admission replay tried to recapture deleted asset: %v", err)
	}
	reader, _, err := catalog.Open(t.Context(), objects.Address{Namespace: "run/pending/assets", Key: "tools/compile"}, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || string(content) != "old" {
		t.Fatalf("captured content: %q %v", content, err)
	}
}
