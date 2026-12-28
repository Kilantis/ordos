// Package sqlite configures SQLite pools and records applied migrations. It
// contains SQLite-specific SQL rather than a shared database abstraction; an
// Engine is another implementation of the same dialect.
//
// File databases use one durable writer, a read-only pool, WAL for concurrent
// reads and writes, and a configurable timeout for lock contention. In-memory
// databases use the same pool separation without WAL or durability; a retained
// connection keeps their data alive until explicitly closed.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"     // registers the Go SQLite driver as "sqlite"
	_ "modernc.org/sqlite/vec" // adds sqlite-vec's functions to its connections
)

// Engine names a database/sql driver that speaks SQLite's dialect, with
// sqlite-vec's functions, and takes this package's data source names.
type Engine struct {
	Driver string
	// Options are added to the data source name of every connection.
	Options map[string]string
}

// SQLite is the engine built into ordos.
var SQLite = Engine{Driver: "sqlite"}

func (e Engine) open(path string, settings []string) (*sql.DB, error) {
	if !slices.Contains(sql.Drivers(), e.Driver) {
		return nil, fmt.Errorf("this build does not include the database engine %s", e.Driver)
	}
	for _, name := range slices.Sorted(maps.Keys(e.Options)) {
		// Driver options must not override durability, locking or read-only access.
		switch name {
		case "_pragma", "_txlock", "_query_only", "_busy_timeout", "_timeout", "_journal_mode", "_journal",
			"_foreign_keys", "_fk", "_synchronous", "_sync", "mode", "immutable", "nolock":
			return nil, fmt.Errorf("database option %q is reserved for SQLite connections", name)
		}
		settings = append(settings, url.QueryEscape(name)+"="+url.QueryEscape(e.Options[name]))
	}
	return sql.Open(e.Driver, dataSource(path, settings...))
}

// migrationsTable records applied files by schema name and filename.
const migrationsTable = "migrations"

// timeLayout gives migration timestamps a consistent text format for inspection.
// Application code does not read this column.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// Open opens a writer pool and a reader pool with the given lock timeout. It
// creates a missing file but requires its parent directory to exist, helping
// catch mistaken paths. The writer is initialized first to enable WAL before
// readers connect. On failure, all opened pools are closed.
func (e Engine) Open(ctx context.Context, path string, readers int, wait time.Duration) (writing, reading *sql.DB, err error) {
	writing, err = e.open(path, writerSettings(wait))
	if err != nil {
		return nil, nil, err
	}
	// SQLite serializes writes, so extra writer connections would only contend.
	writing.SetMaxOpenConns(1)
	if err := writing.PingContext(ctx); err != nil {
		return nil, nil, errors.Join(err, writing.Close())
	}

	reading, err = e.open(path, readerSettings(wait))
	if err != nil {
		return nil, nil, errors.Join(err, writing.Close())
	}
	// Retain idle readers to avoid reconnecting and reapplying settings.
	reading.SetMaxOpenConns(readers)
	reading.SetMaxIdleConns(readers)
	if err := reading.PingContext(ctx); err != nil {
		return nil, nil, errors.Join(err, reading.Close(), writing.Close())
	}
	return writing, reading, nil
}

// Memory opens a named database shared by both pools. The returned keeper must
// remain open until both pools close: SQLite deletes the database when its last
// connection closes. Callers must use unique names for independent databases.
//
// Memory databases have no WAL or durability. Shared-cache table locks can
// block reads behind writes; wait covers file locks, not these table locks.
// Callers must bound operations with their contexts.
func Memory(ctx context.Context, name string, readers int, wait time.Duration) (writing, reading *sql.DB, keeper io.Closer, err error) {
	memorySettings := []string{"mode=memory", "cache=shared"}

	pool, err := sql.Open("sqlite", dataSource(name, append(memorySettings, readerSettings(wait)...)...))
	if err != nil {
		return nil, nil, nil, err
	}
	pool.SetMaxOpenConns(1)
	connection, err := pool.Conn(ctx)
	if err != nil {
		return nil, nil, nil, errors.Join(err, pool.Close())
	}
	keeper = memoryKeeper{connection: connection, pool: pool}

	writing, err = sql.Open("sqlite", dataSource(name, append(memorySettings, writerSettings(wait)...)...))
	if err != nil {
		return nil, nil, nil, errors.Join(err, keeper.Close())
	}
	writing.SetMaxOpenConns(1)
	if err := writing.PingContext(ctx); err != nil {
		return nil, nil, nil, errors.Join(err, writing.Close(), keeper.Close())
	}

	reading, err = sql.Open("sqlite", dataSource(name, append(memorySettings, readerSettings(wait)...)...))
	if err != nil {
		return nil, nil, nil, errors.Join(err, writing.Close(), keeper.Close())
	}
	reading.SetMaxOpenConns(readers)
	reading.SetMaxIdleConns(readers)
	if err := reading.PingContext(ctx); err != nil {
		return nil, nil, nil, errors.Join(err, reading.Close(), writing.Close(), keeper.Close())
	}
	return writing, reading, keeper, nil
}

// memoryKeeper retains a connection and its pool. Both must close because
// returning the connection alone would leave it idle in the pool.
type memoryKeeper struct {
	connection *sql.Conn
	pool       *sql.DB
}

// Close releases the retained connection and its pool.
func (k memoryKeeper) Close() error {
	return errors.Join(k.connection.Close(), k.pool.Close())
}

// Prepare creates migration tracking inside the migration transaction, so a
// failed initial migration also rolls back this table.
func Prepare(ctx context.Context, tx *sql.Tx) error {
	statement := "CREATE TABLE IF NOT EXISTS " + migrationsTable + " (" +
		"schema TEXT NOT NULL, name TEXT NOT NULL, digest TEXT NOT NULL, at TEXT NOT NULL, " +
		"PRIMARY KEY (schema, name))"
	if _, err := tx.ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("preparing the record of applied migrations: %w", err)
	}
	return nil
}

// Record identifies an applied migration and detects later changes to its bytes.
type Record struct {
	// Name is the name of the file the migration was read from.
	Name string
	// Digest is the SHA-256 hash of the applied migration's exact bytes.
	Digest string
}

// Recorded returns a schema's migrations in insertion order, using rowid rather
// than a separate sequence column. Each schema has an independent sequence.
func Recorded(ctx context.Context, tx *sql.Tx, schema string) ([]Record, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT name, digest FROM "+migrationsTable+" WHERE schema = ? ORDER BY rowid", schema)
	if err != nil {
		return nil, fmt.Errorf("reading migration records: %w", err)
	}
	defer rows.Close()

	var records []Record
	for rows.Next() {
		var record Record
		if err := rows.Scan(&record.Name, &record.Digest); err != nil {
			return nil, fmt.Errorf("reading migration records: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading migration records: %w", err)
	}
	return records, nil
}

// Write records a migration and its application time. The key rejects duplicate
// filenames within one schema while allowing the same filename in other schemas.
func Write(ctx context.Context, tx *sql.Tx, schema string, record Record, at time.Time) error {
	_, err := tx.ExecContext(ctx,
		"INSERT INTO "+migrationsTable+" (schema, name, digest, at) VALUES (?, ?, ?, ?)",
		schema, record.Name, record.Digest, at.UTC().Format(timeLayout))
	if err != nil {
		return fmt.Errorf("recording the migration %s of the schema %s: %w", record.Name, schema, err)
	}
	return nil
}

// writerSettings enables durable file commits (WAL with synchronous=FULL) and
// foreign-key enforcement. Immediate transactions acquire the write lock before
// reading, allowing the busy timeout to handle contention instead of failing
// later when a read transaction tries to upgrade its lock.
func writerSettings(wait time.Duration) []string {
	return []string{
		"_pragma=busy_timeout(" + millisecondsOf(wait) + ")",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(FULL)",
		"_pragma=foreign_keys(ON)",
		"_txlock=immediate",
	}
}

// readerSettings rejects writes at the connection before they contend for file
// locks. WAL is a file setting already established by the writer.
func readerSettings(wait time.Duration) []string {
	return []string{
		"_pragma=busy_timeout(" + millisecondsOf(wait) + ")",
		"_pragma=query_only(true)",
	}
}

// dataSource encodes path as a URI so punctuation cannot inject settings. For
// example, an unescaped "ordos.db?_pragma=synchronous(OFF)" would disable durability.
// Absolute paths use an empty authority so leading double slashes cannot name
// a host.
func dataSource(path string, settings ...string) string {
	prefix := "file:"
	if strings.HasPrefix(path, "/") {
		prefix = "file://"
	}
	return prefix + escapePath(path) + "?" + strings.Join(settings, "&")
}

// escapePath escapes URI delimiters: percent for escapes, question mark for
// query settings and hash for fragments. Other bytes remain unchanged.
func escapePath(path string) string {
	var escaped strings.Builder
	for i := range len(path) {
		switch char := path[i]; char {
		case '%', '?', '#':
			fmt.Fprintf(&escaped, "%%%02X", char)
		default:
			escaped.WriteByte(char)
		}
	}
	return escaped.String()
}

// millisecondsOf formats a duration for SQLite's busy_timeout pragma.
func millisecondsOf(duration time.Duration) string {
	return strconv.FormatInt(duration.Milliseconds(), 10)
}
