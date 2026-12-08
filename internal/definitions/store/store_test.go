//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/hooks"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func openStore(t *testing.T, database *db.Database, prefix string) *store.Store {
	t.Helper()
	for _, schema := range []func(string) (string, fs.FS, error){workflowstore.Schema, store.Schema} {
		name, files, err := schema(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	repository, err := store.New(database, prefix, func(_ context.Context, _ *sql.Tx, snapshot store.Snapshot) error {
		definitions := make([]hooks.Endpoint, 0, len(snapshot.Endpoints))
		for _, endpoint := range snapshot.Endpoints {
			definitions = append(definitions, hooks.Endpoint{ID: endpoint.ID, Path: endpoint.Definition.Path, Proof: hooks.Proof{Type: hooks.ProofNone}, Triggers: endpoint.Definition.Triggers})
		}
		subscribers := func(endpointID, trigger string) []hooks.Subscription {
			var subscriptions []hooks.Subscription
			for id, spec := range snapshot.Workflows {
				for _, subscription := range spec.Triggers {
					if subscription.Endpoint == endpointID && subscription.Trigger == trigger {
						subscriptions = append(subscriptions, hooks.Subscription{Workflow: id, Step: subscription.Step})
					}
				}
			}
			return subscriptions
		}
		_, err := hooks.Compile(definitions, subscribers)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

// hookDefinition declares an endpoint with one always-matching named trigger
// per name in triggers. A workflow subscribes to one by declaring a Triggers
// entry naming this endpoint's ID and a trigger name.
func hookDefinition(path string, triggers ...string) definitions.EndpointDeclaration {
	definition := definitions.EndpointDeclaration{Path: path, Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: make(map[string]hooks.Trigger, len(triggers))}
	for _, name := range triggers {
		definition.Triggers[name] = hooks.Trigger{When: "true", Identifier: `'issue/1'`}
	}
	return definition
}
