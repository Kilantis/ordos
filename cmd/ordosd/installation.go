package main

import (
	"context"

	"code.kilantis.com/ordos/internal/db"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
)

// migrateInstallation applies every schema's migrations.
func migrateInstallation(ctx context.Context, database *db.Database) error {
	for _, folder := range []schema{workflowSchema, elementsSchema, executionSchema, repositoryhooks.Schema, definitionsSchema, authenticationSchema, configurationSchema, selftestSchema, knowledgeSchema, memoriesSchema, objectsSchema} {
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
