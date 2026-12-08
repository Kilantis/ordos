// Package example demonstrates a repository with schema migrations, atomic
// writes and paginated reads. Its entries are illustrative, not application data.
//
// The repository receives an open database whose schema has already been
// migrated. Queries load bounded pages without a process-local cache. Timestamps
// use a consistent text format for round trips and chronological ordering.
package example

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

// entries is the table created by the example schema.
const entries = "entries"

//go:embed schema
var files embed.FS

// Schema returns the example's migration name and files. Keep the name and
// existing files immutable; append migrations for changes. This schema is
// separate from application schemas and should not be applied to a server.
func Schema() (string, fs.FS, error) {
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, fmt.Errorf("reading the schema of the example: %w", err)
	}
	return "example", schema, nil
}

// maxPage bounds memory use per query. Two hundred entries is this example's
// pagination policy, not a SQLite limit.
const maxPage = 200

// timeLayout uses fixed-width fractions so UTC timestamps sort chronologically.
// Omitting the fraction for whole seconds would break lexical ordering.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// A Repository keeps entries in a database.
type Repository struct {
	database *db.Database
}

// NewRepository uses a database whose example schema has already been applied.
func NewRepository(database *db.Database) *Repository {
	return &Repository{database: database}
}

// Entry is a stored example record.
type Entry struct {
	// Name identifies and orders the entry. Callers must choose increasing
	// names if pagination should reflect creation order.
	Name string
	// State allows filtering without loading entries in other states.
	State string
	// At records the state change time with nanosecond precision, returned in UTC.
	At time.Time
}

// Page specifies a state filter, exclusive cursor and size limit.
type Page struct {
	// State filters entries when nonempty.
	State string
	// After is the last name on the previous page. Only smaller names are
	// returned, so newly inserted larger names do not shift subsequent pages.
	After string
	// Limit is the maximum number of entries per page.
	Limit int
}

// Upsert atomically inserts or replaces entries by name. A failed batch rolls back all its
// writes; an empty batch opens no transaction. Write errors identify the entry.
func (r *Repository) Upsert(ctx context.Context, records ...Entry) error {
	if len(records) == 0 {
		return nil
	}
	for i, entry := range records {
		if entry.Name == "" {
			return fmt.Errorf("field entries[%d].name: entry name is required", i)
		}
	}
	return r.database.Write(ctx, func(tx *sql.Tx) error {
		for _, entry := range records {
			_, err := tx.ExecContext(ctx,
				"INSERT INTO "+entries+" (name, state, at) VALUES (?, ?, ?)"+
					" ON CONFLICT(name) DO UPDATE SET state = excluded.state, at = excluded.at",
				entry.Name, entry.State, entry.At.UTC().Format(timeLayout))
			if err != nil {
				return fmt.Errorf("upsert entry %s: %w", entry.Name, err)
			}
		}
		return nil
	})
}

// GetEntry returns the named entry and whether it exists. On a read error, the
// boolean does not establish absence; the error identifies the requested name.
func (r *Repository) GetEntry(ctx context.Context, name string) (Entry, bool, error) {
	var entry Entry
	var found bool
	err := r.database.Read(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx,
			"SELECT name, state, at FROM "+entries+" WHERE name = ?", name)
		record, err := scanEntry(row)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the entry %s: %w", name, err)
		}
		entry, found = record, true
		return nil
	})
	if err != nil {
		return Entry{}, false, err
	}
	return entry, found, nil
}

// ListEntries returns a bounded page in descending name order. Filtering and limits
// are applied in SQL, avoiding loading the full history. Invalid page limits
// return an error identifying the field to correct.
func (r *Repository) ListEntries(ctx context.Context, page Page) ([]Entry, error) {
	if err := page.check(); err != nil {
		return nil, err
	}
	var records []Entry
	err := r.database.Read(ctx, func(tx *sql.Tx) error {
		query, values := page.query()
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("reading the entries: %w", err)
		}
		defer rows.Close()

		records = nil
		for rows.Next() {
			entry, err := scanEntry(rows)
			if err != nil {
				return fmt.Errorf("reading an entry: %w", err)
			}
			records = append(records, entry)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the entries: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// check validates the page size.
func (p Page) check() error {
	if p.Limit < 1 || p.Limit > maxPage {
		return fmt.Errorf("field limit: page size must be between 1 and %d, got %d", maxPage, p.Limit)
	}
	return nil
}

// query builds a page query with caller input passed only as bound values.
func (p Page) query() (string, []any) {
	var where []string
	var values []any
	if p.State != "" {
		where = append(where, "state = ?")
		values = append(values, p.State)
	}
	if p.After != "" {
		where = append(where, "name < ?")
		values = append(values, p.After)
	}
	query := "SELECT name, state, at FROM " + entries
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	return query + " ORDER BY name DESC LIMIT ?", append(values, p.Limit)
}

// scanEntry decodes a row and its timestamp. Scan errors remain unchanged so
// callers can distinguish sql.ErrNoRows from database failures.
func scanEntry(row interface{ Scan(...any) error }) (Entry, error) {
	var entry Entry
	var at string
	if err := row.Scan(&entry.Name, &entry.State, &at); err != nil {
		return Entry{}, err
	}
	moment, err := time.Parse(timeLayout, at)
	if err != nil {
		return Entry{}, fmt.Errorf("entry %s: parsing timestamp %q: %w", entry.Name, at, err)
	}
	entry.At = moment.UTC()
	return entry, nil
}
