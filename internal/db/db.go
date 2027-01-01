// Package db provides repository transactions and SQL migrations. Each repository
// supplies a directory of migrations, applied once in filename order. The only
// table owned by this package records applied migrations.
//
// File databases use a single durable writer and a separate read-only pool.
// WAL allows reads and writes to proceed concurrently. Repositories are
// responsible for pagination and for bounding the data they load into memory.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"code.kilantis.com/ordos/internal/db/internal/sqlite"
)

// Settings describes the `database` section of the configuration.
type Settings struct {
	// Engine is the database/sql driver to open Path with, SQLite when empty.
	// Any other one must speak SQLite's dialect and be linked into the build.
	Engine string `yaml:"-"`
	// Options are engine settings SQLite does not have.
	Options map[string]string `yaml:"options,omitempty"`
	// Path is absolute or relative to the server's working directory.
	// The file is created if missing; its parent directory must exist.
	Path string `yaml:"path"`
	// Readers limits concurrent read connections. Zero defaults to the CPU
	// count, with a minimum of two. SQLite executes queries in this process,
	// so CPU count provides a starting point for read concurrency.
	Readers int `yaml:"readers,omitempty"`
	// Wait is SQLite's lock timeout, such as "5s" or "1m"; it defaults to five
	// seconds. Waiting tolerates brief contention while bounding delays from
	// long transactions. "0s" fails immediately on contention. Nonzero values
	// must fit SQLite's millisecond range to avoid silently disabling the wait.
	Wait string `yaml:"wait,omitempty"`
}

// defaultWait tolerates brief lock contention without waiting indefinitely.
const defaultWait = 5 * time.Second

// longestSQLiteWait fits SQLite's signed 32-bit millisecond parser. Larger
// values would be parsed as zero and disable the timeout.
const longestSQLiteWait = time.Duration(math.MaxInt32) * time.Millisecond

// defaults allows at least two readers so one query does not monopolize the
// read pool on a single-core machine.
func defaults(cores int) (readers int, wait time.Duration) {
	return max(cores, 2), defaultWait
}

// poolSettings validates settings and fills defaults using the CPU count.
// Validation errors identify the field to correct.
func (s Settings) poolSettings(cores int) (readers int, wait time.Duration, err error) {
	readers, wait = defaults(cores)
	if s.Readers < 0 {
		return 0, 0, fmt.Errorf("field readers: connection limit must be nonnegative, got %d", s.Readers)
	}
	if s.Readers > 0 {
		readers = s.Readers
	}
	if s.Wait == "" {
		return readers, wait, nil
	}
	wait, err = time.ParseDuration(s.Wait)
	if err != nil {
		// Report the configuration field rather than the parser's bare input.
		return 0, 0, fmt.Errorf("field wait: want a duration such as 5s or 1m, got %q", s.Wait)
	}
	if wait < 0 {
		return 0, 0, fmt.Errorf("field wait: lock timeout must be nonnegative, got %s", s.Wait)
	}
	// Reject values that truncate or overflow to SQLite's zero-wait setting.
	if wait > 0 && wait < time.Millisecond {
		return 0, 0, fmt.Errorf("field wait: lock timeout must be 0s or at least 1ms, got %s", s.Wait)
	}
	if wait > longestSQLiteWait {
		return 0, 0, fmt.Errorf("field wait: lock timeout exceeds SQLite's maximum of %s, got %s", longestSQLiteWait, s.Wait)
	}
	return readers, wait, nil
}

// A Database is one database open for reading and writing. Its methods are safe
// for concurrent use, and a caller must close it.
type Database struct {
	path    string
	writing *sql.DB
	reading *sql.DB
	// memoryKeeper retains an in-memory database when pooled connections close.
	// It is nil for file databases.
	memoryKeeper io.Closer
}

// Open opens a file database for reads and writes. Repositories create tables
// with Migrate. File errors include the path and return no database.
func Open(ctx context.Context, settings Settings) (*Database, error) {
	if settings.Path == "" {
		return nil, errors.New("field path: database file path is required")
	}
	// Bare :memory: creates an isolated database per connection, so readers
	// would not see the writer's tables. Memory uses a shared named database.
	if settings.Path == inMemory {
		return nil, fmt.Errorf("field path: %s creates a separate database per connection; use a file path for persistence or Memory for a shared in-memory database", inMemory)
	}
	readers, wait, err := settings.poolSettings(runtime.NumCPU())
	if err != nil {
		return nil, err
	}
	engine := sqlite.SQLite
	if settings.Engine != "" {
		engine = sqlite.Engine{Driver: settings.Engine, Options: settings.Options}
	}
	writing, reading, err := engine.Open(ctx, settings.Path, readers, wait)
	if err != nil {
		return nil, fmt.Errorf("opening the database %s: %w", settings.Path, err)
	}
	return &Database{path: settings.Path, writing: writing, reading: reading}, nil
}

// inMemory creates a private database per SQLite connection.
const inMemory = ":memory:"

// memoryDatabases supplies unique names so independent Memory calls cannot
// share data accidentally.
var memoryDatabases atomic.Int64

// Memory opens an independent, non-durable database for use without a configured
// server database. The caller must close it. It uses separate writer and
// read-only pools like Open, but has no WAL: reads and writes can block each
// other. Servers should use a file database for persistence.
func Memory(ctx context.Context) (*Database, error) {
	path := fmt.Sprintf("ordos-in-memory-%d", memoryDatabases.Add(1))
	readers, wait := defaults(runtime.NumCPU())
	writing, reading, keeper, err := sqlite.Memory(ctx, path, readers, wait)
	if err != nil {
		return nil, fmt.Errorf("opening the database %s: %w", path, err)
	}
	return &Database{path: path, writing: writing, reading: reading, memoryKeeper: keeper}, nil
}

// Write runs do in a transaction and commits on success. Successful file
// commits are durable before return, allowing callers to acknowledge persisted
// work. Memory databases provide no durability.
//
// Callback errors, panics and commit failures trigger rollback. Callback errors
// are returned unchanged unless rollback also fails, in which case both errors
// are joined. Concurrent writes share one connection; ctx bounds the wait.
func (d *Database) Write(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := d.writing.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("writing to the database %s: %w", d.path, err)
	}
	defer rollback(tx)

	if err := do(tx); err != nil {
		// Preserve the callback's error identity unless rollback also fails.
		if rollbackErr := rollbackAndCheck(tx); rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(fmt.Errorf("writing to the database %s: %w", d.path, err), rollbackAndCheck(tx))
	}
	return nil
}

// Read runs do in a read-only transaction with a consistent snapshot, so a page
// and its count can describe the same data despite concurrent writes. Attempts
// to write fail at the connection. Callback errors are returned unchanged.
// File databases use WAL so readers and writers can proceed concurrently;
// Memory databases do not provide that concurrency guarantee.
func (d *Database) Read(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := d.reading.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("reading the database %s: %w", d.path, err)
	}
	defer rollback(tx)

	if err := do(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("reading the database %s: %w", d.path, err)
	}
	return nil
}

// Conflict classifies a constraint failure by the extended result code every
// SQLite engine reports, without naming the driver's error type.
type Conflict int

const (
	NoConflict Conflict = iota
	UniqueConflict
	ForeignKeyConflict
)

// SQLite's extended result codes, https://sqlite.org/rescode.html.
const (
	constraintForeignKey = 787
	constraintPrimaryKey = 1555
	constraintTrigger    = 1811
	constraintUnique     = 2067
)

// ConflictOf reports which constraint err violates.
func ConflictOf(err error) Conflict {
	var failure interface {
		error
		Code() int
	}
	if !errors.As(err, &failure) {
		return NoConflict
	}
	switch failure.Code() {
	case constraintUnique, constraintPrimaryKey:
		return UniqueConflict
	case constraintForeignKey:
		return ForeignKeyConflict
	case constraintTrigger:
		// SQLite reports ON DELETE RESTRICT through its internal trigger.
		if strings.Contains(failure.Error(), "FOREIGN KEY constraint failed") {
			return ForeignKeyConflict
		}
	}
	return NoConflict
}

// CheckHealth pings both pools. It checks connection availability, not whether
// the path still exists: an open handle can survive unlinking the file.
// A busy writer can delay the check; ctx bounds that wait.
func (d *Database) CheckHealth(ctx context.Context) error {
	if err := d.reading.PingContext(ctx); err != nil {
		return fmt.Errorf("the database %s: %w", d.path, err)
	}
	if err := d.writing.PingContext(ctx); err != nil {
		return fmt.Errorf("the database %s: %w", d.path, err)
	}
	return nil
}

// Close closes both pools and releases an in-memory database. Successful file
// commits remain durable even if the caller never reaches Close.
func (d *Database) Close() error {
	closeErrors := []error{d.reading.Close(), d.writing.Close()}
	if d.memoryKeeper != nil {
		closeErrors = append(closeErrors, d.memoryKeeper.Close())
	}
	if err := errors.Join(closeErrors...); err != nil {
		return fmt.Errorf("closing the database %s: %w", d.path, err)
	}
	return nil
}

// rollback releases an unfinished transaction, including during panic unwinding.
func rollback(tx *sql.Tx) {
	_ = tx.Rollback()
}

// rollbackAndCheck rolls back and reports failures other than an already
// completed transaction.
func rollbackAndCheck(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("rolling back transaction: %w", err)
	}
	return nil
}
