package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"time"

	"code.kilantis.com/ordos/internal/db/internal/sqlite"
)

// schemaSuffix distinguishes migrations from other files in a schema directory.
const schemaSuffix = ".sql"

// Migrate applies pending SQL files in filename order and records their hashes
// under name. Schema names have independent migration sequences and must remain
// stable: renaming a schema would make its applied files appear unapplied.
//
// All pending files and their records share one transaction. A failure rolls
// back the batch, including files with multiple statements. Migration SQL must
// not manage transactions itself. An embedded COMMIT ends this transaction;
// subsequent statements may persist even though Migrate eventually returns an
// error. This function does not parse SQL to reject transaction statements.
//
// Previously applied files must retain their names, positions and exact bytes,
// including comments. Add changes as later migrations. Extra records from a
// newer server are tolerated to support rolling upgrades; migrations must
// therefore remain compatible with older servers that are still running.
// An empty schema opens no transaction and writes nothing.
func (d *Database) Migrate(ctx context.Context, name string, schema fs.FS) error {
	if name == "" {
		return fmt.Errorf("field name: schema name is required")
	}
	migrations, err := readMigrations(schema)
	if err != nil {
		return err
	}
	if len(migrations) == 0 {
		return nil
	}
	at := time.Now()
	return d.Write(ctx, func(tx *sql.Tx) error {
		if err := sqlite.Prepare(ctx, tx); err != nil {
			return fmt.Errorf("migrating the database %s: %w", d.path, err)
		}
		recorded, err := sqlite.Recorded(ctx, tx, name)
		if err != nil {
			return fmt.Errorf("migrating the database %s: %w", d.path, err)
		}
		pendingMigrations, err := pending(name, migrations, recorded)
		if err != nil {
			return fmt.Errorf("migrating the database %s: %w", d.path, err)
		}
		for _, migration := range pendingMigrations {
			if _, err := tx.ExecContext(ctx, string(migration.statements)); err != nil {
				return fmt.Errorf("applying the migration %s to the database %s: %w", migration.name, d.path, err)
			}
			if err := sqlite.Write(ctx, tx, name, sqlite.Record{Name: migration.name, Digest: digest(migration)}, at); err != nil {
				return fmt.Errorf("migrating the database %s: %w", d.path, err)
			}
		}
		return nil
	})
}

// A schema can supply an exact earlier release for ledger verification only.
// Historical SQL is never executed or written to the ledger.
type migrationHistory interface {
	PreviousMigration(name string) ([]byte, error)
}

// migration contains a schema filename and its SQL bytes.
type migration struct {
	name           string
	statements     []byte
	previousDigest string
}

// readMigrations reads top-level SQL files in filename order. It ignores
// subdirectories and returns nil for a directory with no migrations.
func readMigrations(schema fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(schema, ".")
	if err != nil {
		return nil, fmt.Errorf("reading the schema: %w", err)
	}
	var migrations []migration
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != schemaSuffix {
			continue
		}
		statements, err := fs.ReadFile(schema, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("reading the migration %s: %w", entry.Name(), err)
		}
		m := migration{name: entry.Name(), statements: statements}
		if history, ok := schema.(migrationHistory); ok {
			previous, err := history.PreviousMigration(m.name)
			if err != nil {
				return nil, fmt.Errorf("reading previous migration %s: %w", m.name, err)
			}
			if previous != nil {
				m.previousDigest = digest(migration{statements: previous})
			}
		}
		migrations = append(migrations, m)
	}
	return migrations, nil
}

// pending validates the applied prefix and returns the remaining migrations.
// Position matters: inserting a file before an applied migration would run it
// against the wrong schema. Records belong to this schema only; extra records
// beyond its current files are tolerated for rolling upgrades.
func pending(name string, schema []migration, recorded []sqlite.Record) ([]migration, error) {
	if len(recorded) >= len(schema) {
		recorded = recorded[:len(schema)]
	}
	for i, record := range recorded {
		migration := schema[i]
		if migration.name != record.Name {
			return nil, fmt.Errorf("migration %d of schema %s: database recorded %s, got %s",
				i+1, name, record.Name, migration.name)
		}
		if digest(migration) != record.Digest && (migration.previousDigest == "" || migration.previousDigest != record.Digest) {
			return nil, fmt.Errorf("migration %s of schema %s has changed since it was applied; restore its original contents and add a new migration",
				record.Name, name)
		}
	}
	return schema[len(recorded):], nil
}

// digest detects changes to any migration bytes, including whitespace/comments.
func digest(migration migration) string {
	sum := sha256.Sum256(migration.statements)
	return hex.EncodeToString(sum[:])
}
