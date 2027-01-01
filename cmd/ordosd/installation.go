package main

import (
	"context"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/audit"
	conversationstore "code.kilantis.com/ordos/internal/conversations/store"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/outputs"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
)

// migrateInstallation applies every schema's migrations.
func migrateInstallation(ctx context.Context, database *db.Database) error {
	for _, folder := range []schema{workflowSchema, elementsSchema, executionSchema, repositoryhooks.Schema, definitionsSchema, authenticationSchema, configurationSchema, selftestSchema, activity.Schema, audit.Schema, corpusstore.Schema, objectsSchema, outputs.Schema, conversationstore.Schema} {
		name, files, err := folder()
		if err != nil {
			return err
		}
		if err := database.Migrate(ctx, name, files); err != nil {
			return err
		}
	}
	return nil
}
