package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// recordVersion copies the published definitions into the next version. It runs
// in the publication transaction, after the definitions have been replaced.
func (s *Store) recordVersion(ctx context.Context, tx *sql.Tx, publication definitions.Publication, defs definitions.Definitions) (int64, error) {
	metadata := publication.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return 0, err
	}
	variables := defs.Variables
	if variables == nil {
		variables = map[string]string{}
	}
	values, err := json.Marshal(variables)
	if err != nil {
		return 0, err
	}
	prompts, err := json.Marshal(storedPrompts{Prompts: defs.Prompts, Context: defs.Context})
	if err != nil {
		return 0, err
	}
	declared := defs.Elements
	if declared == nil {
		declared = map[string]definitions.ElementDeclaration{}
	}
	elements, err := json.Marshal(declared)
	if err != nil {
		return 0, err
	}
	var number int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(number), 0) + 1 FROM "+s.prefix+"definitions_versions").Scan(&number); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"definitions_versions (number, published_at, author, name, metadata, variables, prompts, elements) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		number, publication.At.UTC().Format(time.RFC3339Nano), publication.Author, publication.Name, string(encoded), string(values), string(prompts), string(elements))
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"definitions_version_workflows (version, workflow_id, revision, spec) SELECT ?, id, revision, spec FROM "+s.prefix+"workflows WHERE reserved = 0", number)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"definitions_version_triggers (version, trigger_id, revision, definition) SELECT ?, id, revision, definition FROM "+s.prefix+"hook_endpoints", number)
	if err != nil {
		return 0, err
	}
	return number, nil
}

// CurrentVersionTx returns the number of the latest version, or zero before the
// first publication. Reading it with published definitions in one transaction
// identifies the version that contains them.
func (s *Store) CurrentVersionTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	var number int64
	err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(number), 0) FROM "+s.prefix+"definitions_versions").Scan(&number)
	return number, err
}

// CurrentVersion returns the number of the latest version, or zero before the
// first publication.
func (s *Store) CurrentVersion(ctx context.Context) (int64, error) {
	var number int64
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) { number, err = s.CurrentVersionTx(ctx, tx); return err })
	return number, err
}

// ListVersions pages versions from the most recent, without their definitions.
func (s *Store) ListVersions(ctx context.Context, query definitions.VersionQuery) (definitions.VersionPage, error) {
	page := definitions.VersionPage{Items: []definitions.Version{}}
	if query.Limit < 1 {
		return page, &definitions.Refusal{Faults: []definitions.Fault{{Field: "limit", Want: "a positive page limit", Got: fmt.Sprint(query.Limit)}}}
	}
	before := int64(math.MaxInt64)
	if query.Cursor != "" {
		var err error
		before, err = strconv.ParseInt(query.Cursor, 10, 64)
		if err != nil || before < 1 {
			return page, &definitions.Refusal{Faults: []definitions.Fault{{Field: "cursor", Want: "a version number", Got: "invalid cursor"}}}
		}
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+versionColumns+" FROM "+s.prefix+"definitions_versions WHERE number < ? ORDER BY number DESC LIMIT ?", before, query.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			version, err := scanVersion(rows)
			if err != nil {
				return err
			}
			if len(page.Items) == query.Limit {
				page.Next = strconv.FormatInt(page.Items[len(page.Items)-1].Number, 10)
				return nil
			}
			page.Items = append(page.Items, version)
		}
		return rows.Err()
	})
	if err != nil {
		return definitions.VersionPage{Items: []definitions.Version{}}, err
	}
	return page, nil
}

// GetVersion reads one version with its definitions, or returns ErrNoVersion.
func (s *Store) GetVersion(ctx context.Context, number int64) (definitions.Version, error) {
	var version definitions.Version
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		version, err = scanVersion(tx.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM "+s.prefix+"definitions_versions WHERE number = ?", number))
		if errors.Is(err, sql.ErrNoRows) {
			return definitions.ErrNoVersion
		}
		if err != nil {
			return err
		}
		version.Definitions, err = s.versionDefinitions(ctx, tx, number)
		return err
	})
	if err != nil {
		return definitions.Version{}, err
	}
	return version, nil
}

// GetVersionSummary reads one version without its definitions, or returns
// ErrNoVersion.
func (s *Store) GetVersionSummary(ctx context.Context, number int64) (definitions.Version, error) {
	var version definitions.Version
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		version, err = scanVersion(tx.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM "+s.prefix+"definitions_versions WHERE number = ?", number))
		if errors.Is(err, sql.ErrNoRows) {
			return definitions.ErrNoVersion
		}
		return err
	})
	return version, err
}

func (s *Store) versionDefinitions(ctx context.Context, tx *sql.Tx, number int64) (definitions.Definitions, error) {
	defs := definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{}, Endpoints: map[string]definitions.EndpointDeclaration{}}
	var variables, prompts, declared string
	if err := tx.QueryRowContext(ctx, "SELECT variables, prompts, elements FROM "+s.prefix+"definitions_versions WHERE number = ?", number).Scan(&variables, &prompts, &declared); err != nil {
		return defs, err
	}
	var err error
	if defs.Variables, err = decodeVariables(variables); err != nil {
		return defs, fmt.Errorf("version %d: %w", number, err)
	}
	stored, err := decodePrompts(prompts)
	if err != nil {
		return defs, fmt.Errorf("version %d: %w", number, err)
	}
	defs.Prompts, defs.Context = stored.Prompts, stored.Context
	if defs.Elements, err = decodeElements(declared); err != nil {
		return defs, fmt.Errorf("version %d: %w", number, err)
	}
	rows, err := tx.QueryContext(ctx, "SELECT workflow_id, spec FROM "+s.prefix+"definitions_version_workflows WHERE version = ?", number)
	if err != nil {
		return defs, err
	}
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			rows.Close()
			return defs, err
		}
		var spec workflow.Spec[definitions.Job]
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			rows.Close()
			return defs, fmt.Errorf("version %d workflow %s: %w", number, id, err)
		}
		defs.Workflows[id] = spec
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return defs, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT trigger_id, definition FROM "+s.prefix+"definitions_version_triggers WHERE version = ?", number)
	if err != nil {
		return defs, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return defs, err
		}
		var declaration definitions.EndpointDeclaration
		if err := json.Unmarshal([]byte(data), &declaration); err != nil {
			return defs, fmt.Errorf("version %d trigger %s: %w", number, id, err)
		}
		defs.Endpoints[id] = declaration
	}
	return defs, rows.Err()
}

// versionColumns are the columns scanVersion reads, in its order.
const versionColumns = "number, published_at, author, name, metadata"

func scanVersion(row interface{ Scan(...any) error }) (definitions.Version, error) {
	var version definitions.Version
	var at, metadata string
	if err := row.Scan(&version.Number, &at, &version.Author, &version.Name, &metadata); err != nil {
		return version, err
	}
	var err error
	version.PublishedAt, err = time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return version, fmt.Errorf("version %d: %w", version.Number, err)
	}
	if err := json.Unmarshal([]byte(metadata), &version.Metadata); err != nil {
		return version, fmt.Errorf("version %d metadata: %w", version.Number, err)
	}
	return version, nil
}

// WorkflowChanges returns, for each workflow revision in revisions, the
// version that last created or changed that workflow: the latest version
// recording that revision where the previous version did not. Revisions no
// version records, such as those of the server's reserved workflows, are absent.
func (s *Store) WorkflowChanges(ctx context.Context, revisions map[string]int64) (map[string]definitions.Version, error) {
	return s.changes(ctx, "definitions_version_workflows", "workflow_id", revisions)
}

// TriggerChanges is WorkflowChanges for trigger definitions.
func (s *Store) TriggerChanges(ctx context.Context, revisions map[string]int64) (map[string]definitions.Version, error) {
	return s.changes(ctx, "definitions_version_triggers", "trigger_id", revisions)
}

// changes relies on revisions changing whenever a definition changes, and on
// consecutive version numbers: a definition deleted then recreated is absent
// from at least one version in between, even if its revision restarts.
func (s *Store) changes(ctx context.Context, table, column string, revisions map[string]int64) (map[string]definitions.Version, error) {
	changes := make(map[string]definitions.Version, len(revisions))
	if len(revisions) == 0 {
		return changes, nil
	}
	recorded := s.prefix + table
	query := "SELECT " + versionColumns + " FROM " + s.prefix + "definitions_versions WHERE number = (" +
		"SELECT MAX(r.version) FROM " + recorded + " r WHERE r." + column + " = ? AND r.revision = ? AND NOT EXISTS (" +
		"SELECT 1 FROM " + recorded + " p WHERE p." + column + " = r." + column + " AND p.revision = r.revision AND p.version = r.version - 1))"
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		statement, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return err
		}
		defer statement.Close()
		for _, id := range slices.Sorted(maps.Keys(revisions)) {
			version, err := scanVersion(statement.QueryRowContext(ctx, id, revisions[id]))
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			changes[id] = version
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}
