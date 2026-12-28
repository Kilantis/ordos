// Package store persists workflow definitions, runs and attempts in SQLite.
// Transactions and unique indexes arbitrate concurrent scheduling. Callers
// supply a database migrated with Schema using the same prefix as New.
package store

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

type tableNames struct {
	workflows, runs, jobRuns, runHistory, engineState, admissions, runTiming string
	runtimeConfig                                                            string
}

//go:embed schema
var files embed.FS

// Schema returns SQL with prefixed table/index names and an independent migration
// namespace. Use the same prefix with New; preserve it and applied file contents.
func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, fmt.Errorf("reading the schema of the workflow store: %w", err)
	}
	return "workflow-store:" + prefix, schemaFS{FS: schema, prefix: prefix}, nil
}

// Store persists an ordos project's workflow definitions and execution state.
type Store[J any] struct {
	database            *db.Database
	tables              tableNames
	policy              workflow.QueuePolicy
	validateDefinitions func(context.Context, *sql.Tx) error
	finalizeJob         func(context.Context, *sql.Tx, string, workflow.JobRunState) error
	finalizeRun         func(context.Context, *sql.Tx, string) error
	captureRun          func(context.Context, *sql.Tx, *workflow.Run, workflow.Spec[J]) (workflow.Spec[J], error)
	initializeRun       func(context.Context, *sql.Tx, string) error
	definitionsVersion  func(context.Context, *sql.Tx) (int64, error)
}

// SetDefinitionsValidator installs an optional check of the assembled definitions.
// Configure it before serving requests. It runs after definition changes and run
// creation, inside their transaction; an error rolls the write back.
func (s *Store[J]) SetDefinitionsValidator(validate func(context.Context, *sql.Tx) error) {
	s.validateDefinitions = validate
}

// SetRunCapture supplies the definition a new run keeps, from the one it is
// created with. Configure it before serving requests. It runs before the run is
// written, inside its admission transaction, and may complete the run.
func (s *Store[J]) SetRunCapture(capture func(context.Context, *sql.Tx, *workflow.Run, workflow.Spec[J]) (workflow.Spec[J], error)) {
	s.captureRun = capture
}

// SetRunInitializer captures external inputs inside the run's admission transaction.
// Configure it before serving requests. An error rolls back the new run.
func (s *Store[J]) SetRunInitializer(initialize func(context.Context, *sql.Tx, string) error) {
	s.initializeRun = initialize
}

// SetJobFinalizer settles an attempt's outputs in its final state transition.
func (s *Store[J]) SetJobFinalizer(finalize func(context.Context, *sql.Tx, string, workflow.JobRunState) error) {
	s.finalizeJob = finalize
}

// SetRunFinalizer releases run-scoped state in the transaction that ends a run.
func (s *Store[J]) SetRunFinalizer(finalize func(context.Context, *sql.Tx, string) error) {
	s.finalizeRun = finalize
}

// SetDefinitionsVersionReader supplies the published definitions version that
// GetWorkflow reports for operator workflows. Configure it before serving
// requests; it reads through the transaction that reads the workflow.
func (s *Store[J]) SetDefinitionsVersionReader(read func(context.Context, *sql.Tx) (int64, error)) {
	s.definitionsVersion = read
}

func (s *Store[J]) checkDefinitions(ctx context.Context, tx *sql.Tx) error {
	if s.validateDefinitions == nil {
		return nil
	}
	return s.validateDefinitions(ctx, tx)
}

// New uses a database migrated with Schema(prefix). Prefixes isolate tables,
// indexes and migration histories; changing one selects a different store.
func New[J any](database *db.Database, prefix string, policy workflow.QueuePolicy) (*Store[J], error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store[J]{database: database, policy: policy, tables: tableNames{
		workflows: prefix + "workflows", runs: prefix + "workflow_runs", jobRuns: prefix + "job_runs",
		runHistory: prefix + "run_history", engineState: prefix + "engine_state",
		admissions: prefix + "run_admissions", runTiming: prefix + "run_timing",
		runtimeConfig: prefix + "execution_config",
	}}, nil
}

// Empty selects unprefixed names. Lowercase identifiers avoid case-insensitive
// SQLite name collisions between prefixes with distinct migration namespaces.
func checkPrefix(prefix string) error {
	for i, c := range prefix {
		if c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return fmt.Errorf("workflow store prefix must contain lowercase ASCII letters, underscores and non-leading digits")
	}
	return nil
}

// schemaFS renders only the explicit prefix marker in embedded SQL files.
// It preserves ordinary directory operations for migration discovery.
type schemaFS struct {
	fs.FS
	prefix string
}

func (s schemaFS) Open(name string) (fs.File, error) {
	file, err := s.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.IsDir() {
		return file, nil
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	rendered := []byte(strings.ReplaceAll(string(content), "{{prefix}}", s.prefix))
	return &schemaFile{Reader: bytes.NewReader(rendered), info: schemaInfo{FileInfo: info, size: int64(len(rendered))}}, nil
}

type schemaFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f *schemaFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *schemaFile) Close() error               { return nil }

type schemaInfo struct {
	fs.FileInfo
	size int64
}

func (i schemaInfo) Size() int64 { return i.size }

// timeLayout preserves chronological text ordering with fixed-width fractions.
// Values are written in UTC; trimming fractional zeros would break ordering.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatTime formats the canonical UTC storage timestamp.
func formatTime(at time.Time) string { return at.UTC().Format(timeLayout) }

// parseTime parses a stored timestamp and normalizes it to UTC.
func parseTime(text string) (time.Time, error) {
	at, err := time.Parse(timeLayout, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("parsing timestamp %q: %w", text, err)
	}
	return at.UTC(), nil
}

// nullableTime maps an unset timestamp to SQL NULL.
func nullableTime(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return formatTime(at)
}

// parseNullableTime maps SQL NULL to a zero timestamp.
func parseNullableTime(text sql.NullString) (time.Time, error) {
	if !text.Valid {
		return time.Time{}, nil
	}
	return parseTime(text.String)
}

// writeJSON encodes a value for a text column.
func writeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("writing %T: %w", value, err)
	}
	return string(encoded), nil
}

// readJSON decodes a JSON text column.
func readJSON[T any](text string) (T, error) {
	var value T
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return value, fmt.Errorf("decoding stored %T: %w", value, err)
	}
	return value, nil
}

// checkLimit requires an explicit positive page size. The engine applies its
// public maximum separately; this repository rejects unbounded zero limits.
func checkLimit(limit int) error {
	if limit < 1 {
		return fmt.Errorf("field limit: want a page size of at least 1, got %d", limit)
	}
	return nil
}

// after parses an ascending row cursor. Empty starts before the first row.
func after(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	rowID, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("field cursor: want an integer row cursor, got %q", cursor)
	}
	return rowID, nil
}

// placeholders builds a parameter list. Caller-supplied values remain bound
// parameters and never become SQL text.
func placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", count), ", ")
}

// prefix qualifies columns with a table alias to disambiguate joins.
func prefix(columns, name string) string {
	qualified := strings.Split(columns, ", ")
	for index, column := range qualified {
		qualified[index] = name + "." + column
	}
	return strings.Join(qualified, ", ")
}

// states converts string-valued states to SQL parameters.
func states[S ~string](states []S) []any {
	values := make([]any, 0, len(states))
	for _, state := range states {
		values = append(values, string(state))
	}
	return values
}

// holdingSlot must match the states covered by the slot-uniqueness index.
var holdingSlot = []workflow.JobRunState{workflow.JobRunCreating, workflow.JobRunStarting, workflow.JobRunRunning, workflow.JobRunInterrupting}
