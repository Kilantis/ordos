// Package store persists project declarations and their workflow dependencies.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

//go:embed schema
var files embed.FS

// Schema uses the same prefix as the workflow store, whose schema must be
// applied first. Foreign keys protect workflows referenced by hook triggers.
func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, err
	}
	return "definitions-store:" + prefix, schemaFS{FS: schema, prefix: prefix}, nil
}

type schemaFS struct {
	fs.FS
	prefix string
}

func (s schemaFS) ReadFile(name string) ([]byte, error) {
	data, err := fs.ReadFile(s.FS, name)
	if err != nil {
		return nil, err
	}
	return []byte(strings.ReplaceAll(string(data), "{{prefix}}", s.prefix)), nil
}

// PreviousMigration identifies databases migrated before the explicit JSON
// casts required by SQLite 3.54. Both forms produce the same schema.
func (s schemaFS) PreviousMigration(name string) ([]byte, error) {
	switch name {
	case "0002-hook-subscriptions.sql", "0003-draft-hook-subscriptions.sql", "0004-trigger-subscriptions-rename.sql":
		return s.ReadFile("legacy/" + name)
	}
	return nil, nil
}

func checkPrefix(prefix string) error {
	for i, c := range prefix {
		if c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return errors.New("project store prefix must contain lowercase ASCII letters, underscores and non-leading digits")
	}
	return nil
}

// Snapshot reads declarations and workflow specifications from one transaction.
// It is independent of later updates and contains secret references only.
type Snapshot struct {
	Endpoints []definitions.HookEndpoint
	Workflows map[string]workflow.Spec[definitions.Job]
	// Variables are the variables of the definitions, common to their
	// workflows: those of the latest version for published definitions.
	Variables map[string]string
	// Prompts and Context are those of the project, read like Variables.
	Prompts map[string]string
	Context definitions.Prompt
	// Elements are the element declarations of the project, read like Variables.
	Elements map[string]definitions.ElementDeclaration
}

// Store validates every mutation against the complete candidate snapshot before
// commit. Validation must not open another database transaction or publish state.
type Store struct {
	database         *db.Database
	prefix           string
	validate         func(context.Context, *sql.Tx, Snapshot) error
	publishWorkflows func(context.Context, *sql.Tx, map[string]workflow.Spec[definitions.Job]) error
	assets           DraftAssets
}

func New(database *db.Database, prefix string, validate func(context.Context, *sql.Tx, Snapshot) error) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	if database == nil || validate == nil {
		return nil, errors.New("project store requires a database and declaration validation")
	}
	return &Store{database: database, prefix: prefix, validate: validate}, nil
}

func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	var snapshot Snapshot
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) { snapshot, err = s.SnapshotTx(ctx, tx); return err })
	return snapshot, err
}

// SnapshotTx reads through an existing transaction. The server uses it to
// validate hook dependencies inside a workflow definition mutation.
func (s *Store) SnapshotTx(ctx context.Context, tx *sql.Tx) (Snapshot, error) {
	snapshot := Snapshot{Workflows: make(map[string]workflow.Spec[definitions.Job])}
	rows, err := tx.QueryContext(ctx, `SELECT id, revision, definition FROM `+s.prefix+`hook_endpoints ORDER BY rowid`)
	if err != nil {
		return snapshot, err
	}
	for rows.Next() {
		endpoint, err := readEndpoint(rows)
		if err != nil {
			rows.Close()
			return snapshot, err
		}
		snapshot.Endpoints = append(snapshot.Endpoints, endpoint)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return snapshot, err
	}
	// Reserved definitions belong to the server. Excluding them keeps drafts and
	// published reads round-trippable: a candidate naming one would be refused.
	rows, err = tx.QueryContext(ctx, `SELECT id, spec FROM `+s.prefix+`workflows WHERE reserved = 0`)
	if err != nil {
		return snapshot, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return snapshot, err
		}
		var spec workflow.Spec[definitions.Job]
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return snapshot, err
		}
		snapshot.Workflows[id] = spec
	}
	if err := rows.Err(); err != nil {
		return snapshot, err
	}
	return snapshot, s.currentProjectTx(ctx, tx, &snapshot)
}

// currentProjectTx reads the variables, prompts and context of the latest
// version into snapshot, or none before the first publication.
func (s *Store) currentProjectTx(ctx context.Context, tx *sql.Tx, snapshot *Snapshot) error {
	var variables, prompts, declared string
	err := tx.QueryRowContext(ctx, "SELECT variables, prompts, elements FROM "+s.prefix+"definitions_versions ORDER BY number DESC LIMIT 1").Scan(&variables, &prompts, &declared)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if snapshot.Variables, err = decodeVariables(variables); err != nil {
		return err
	}
	stored, err := decodePrompts(prompts)
	if err != nil {
		return err
	}
	snapshot.Prompts, snapshot.Context = stored.Prompts, stored.Context
	snapshot.Elements, err = decodeElements(declared)
	return err
}

// ElementsTx reads the element declarations of the latest version, or none
// before the first publication.
func (s *Store) ElementsTx(ctx context.Context, tx *sql.Tx) (map[string]definitions.ElementDeclaration, error) {
	var declared string
	err := tx.QueryRowContext(ctx, "SELECT elements FROM "+s.prefix+"definitions_versions ORDER BY number DESC LIMIT 1").Scan(&declared)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeElements(declared)
}

// Elements reads the element declarations of the latest version.
func (s *Store) Elements(ctx context.Context) (map[string]definitions.ElementDeclaration, error) {
	var declared map[string]definitions.ElementDeclaration
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		declared, err = s.ElementsTx(ctx, tx)
		return err
	})
	return declared, err
}

// decodeElements reads stored element declarations; an empty object reads as none.
func decodeElements(data string) (map[string]definitions.ElementDeclaration, error) {
	var declared map[string]definitions.ElementDeclaration
	if err := json.Unmarshal([]byte(data), &declared); err != nil {
		return nil, fmt.Errorf("stored element declarations: %w", err)
	}
	if len(declared) == 0 {
		return nil, nil
	}
	return declared, nil
}

// storedPrompts is how a version records the prompts of its project.
type storedPrompts struct {
	Prompts map[string]string  `json:"prompts,omitempty"`
	Context definitions.Prompt `json:"context,omitempty"`
}

// decodePrompts reads stored project prompts; an empty object reads as none.
func decodePrompts(data string) (storedPrompts, error) {
	var stored storedPrompts
	if err := json.Unmarshal([]byte(data), &stored); err != nil {
		return storedPrompts{}, fmt.Errorf("stored project prompts: %w", err)
	}
	if len(stored.Prompts) == 0 {
		stored.Prompts = nil
	}
	return stored, nil
}

// decodeVariables reads stored variables; an empty object reads as none.
func decodeVariables(data string) (map[string]string, error) {
	var variables map[string]string
	if err := json.Unmarshal([]byte(data), &variables); err != nil {
		return nil, fmt.Errorf("stored definitions variables: %w", err)
	}
	if len(variables) == 0 {
		return nil, nil
	}
	return variables, nil
}

func readEndpoint(row interface{ Scan(...any) error }) (definitions.HookEndpoint, error) {
	var endpoint definitions.HookEndpoint
	var data string
	if err := row.Scan(&endpoint.ID, &endpoint.Revision, &data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return endpoint, definitions.ErrNoHookEndpoint
		}
		return endpoint, err
	}
	err := json.Unmarshal([]byte(data), &endpoint.Definition)
	return endpoint, err
}

// GetTrigger reads one published trigger's definition.
func (s *Store) GetTrigger(ctx context.Context, id string) (definitions.HookEndpoint, error) {
	var endpoint definitions.HookEndpoint
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		endpoint, err = readEndpoint(tx.QueryRowContext(ctx, `SELECT id, revision, definition FROM `+s.prefix+`hook_endpoints WHERE id = ?`, id))
		return err
	})
	return endpoint, err
}

// ListTriggers pages published trigger definitions.
func (s *Store) ListTriggers(ctx context.Context, query definitions.HookEndpointQuery) (definitions.HookEndpointPage, error) {
	page := definitions.HookEndpointPage{Items: []definitions.HookEndpoint{}}
	if query.Limit < 1 {
		return page, &definitions.Refusal{Faults: []definitions.Fault{{Field: "limit", Want: "a positive page limit", Got: fmt.Sprint(query.Limit)}}}
	}
	var cursor int64
	if query.Cursor != "" {
		var err error
		cursor, err = strconv.ParseInt(query.Cursor, 10, 64)
		if err != nil || cursor < 0 {
			return page, &definitions.Refusal{Faults: []definitions.Fault{{Field: "cursor", Want: "a nonnegative integer position", Got: "invalid cursor"}}}
		}
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT rowid, id, revision, definition FROM `+s.prefix+`hook_endpoints WHERE rowid > ? ORDER BY rowid LIMIT ?`, cursor, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var endpoint definitions.HookEndpoint
			var data string
			if err := rows.Scan(&cursor, &endpoint.ID, &endpoint.Revision, &data); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(data), &endpoint.Definition); err != nil {
				return err
			}
			page.Items = append(page.Items, endpoint)
		}
		return rows.Err()
	})
	if len(page.Items) == query.Limit {
		page.Next = strconv.FormatInt(cursor, 10)
	}
	return page, err
}
