// Package store persists element records, their status history, entries and
// entry history in SQLite, with the entry changes entries trigger definitions
// must receive.
package store

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/elements"
)

//go:embed schema
var files embed.FS

// Schema uses the same prefix as the workflow store, whose schema must be
// applied first: its first migration gives existing elements a record.
func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, fmt.Errorf("reading the schema of the element store: %w", err)
	}
	return "elements-store:" + prefix, schemaFS{FS: schema, prefix: prefix}, nil
}

// Store persists element records and entries.
type Store struct {
	database *db.Database
	tables   tables
	// triggers reads the published entries triggers of an element type
	// through the transaction that changes its entries.
	triggers func(context.Context, *sql.Tx, string) ([]elements.Trigger, error)
	// declared reads the entries each element of a type receives, through
	// the transaction that creates a run.
	declared func(context.Context, *sql.Tx, string) ([]DeclaredEntry, error)
}

type tables struct {
	elements, statuses, entries, changes, calls, arms string
}

// New uses a database migrated with Schema(prefix).
func New(database *db.Database, prefix string) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store{database: database, tables: tables{
		elements: prefix + "elements", statuses: prefix + "element_statuses",
		entries: prefix + "element_entries", changes: prefix + "element_entry_changes",
		calls: prefix + "element_trigger_calls", arms: prefix + "element_arms",
	}}, nil
}

// StatusCondition is the SQL condition that the element an expression names, as
// type/id, has the status bound to it. An element without a record is open.
func (s *Store) StatusCondition(element string) string {
	return "coalesce((SELECT status FROM " + s.tables.elements + " WHERE type=substr(" + element + ",1,instr(" + element + ",'/')-1)" +
		" AND id=substr(" + element + ",instr(" + element + ",'/')+1)),'open')=?"
}

// SetTriggers supplies the entries triggers each entry change evaluates.
// Configure it before serving requests; it reads through the transaction of
// the change, which records the calls their definitions receive.
func (s *Store) SetTriggers(read func(ctx context.Context, tx *sql.Tx, elementType string) ([]elements.Trigger, error)) {
	s.triggers = read
}

// SetDeclaredEntries supplies the entries each element of a type receives at
// a run. Configure it before serving requests.
func (s *Store) SetDeclaredEntries(read func(ctx context.Context, tx *sql.Tx, elementType string) ([]DeclaredEntry, error)) {
	s.declared = read
}

// RunStart describes a run just created for an element.
type RunStart struct {
	Type, ID      string
	Run, Workflow string
	At            time.Time
	// Reopens is false when the run's workflow declares reopens: false.
	Reopens bool
	// Declared replaces the entries declared for elements of the type.
	Declared []DeclaredEntry
}

// OpenForRunTx creates the record of a run's element, open, or reopens a
// closed element unless the run's workflow declares otherwise, then gives it
// the declared entries it never had. It runs in the transaction that creates
// the run.
func (s *Store) OpenForRunTx(ctx context.Context, tx *sql.Tx, start RunStart) error {
	if err := s.openRecordTx(ctx, tx, start); err != nil {
		return err
	}
	declared := start.Declared
	if declared == nil && s.declared != nil {
		var err error
		if declared, err = s.declared(ctx, tx, start.Type); err != nil {
			return err
		}
	}
	return s.receiveDeclaredTx(ctx, tx, start, declared)
}

// CloseTx closes an element that is open.
func (s *Store) CloseTx(ctx context.Context, tx *sql.Tx, typ, id string, author elements.Author, at time.Time) error {
	current, err := s.get(ctx, tx, typ, id)
	if err != nil || current.Status == elements.Closed {
		return err
	}
	_, err = s.setStatusTx(ctx, tx, typ, id, elements.Closed, author, "", at)
	return err
}

// RemoveTx deletes an element with its entries and their history. Its runs must
// be gone.
func (s *Store) RemoveTx(ctx context.Context, tx *sql.Tx, typ, id string) error {
	t := s.tables
	for _, statement := range []string{
		"DELETE FROM " + t.calls + " WHERE type=? AND element_id=?",
		"DELETE FROM " + t.changes + " WHERE type=? AND id=?",
		"DELETE FROM " + t.entries + " WHERE type=? AND id=?",
		"DELETE FROM " + t.statuses + " WHERE type=? AND id=?",
		"DELETE FROM " + t.arms + " WHERE type=? AND id=?",
		"DELETE FROM " + t.elements + " WHERE type=? AND id=?",
	} {
		if _, err := tx.ExecContext(ctx, statement, typ, id); err != nil {
			return fmt.Errorf("deleting element %s/%s: %w", typ, id, err)
		}
	}
	return nil
}

func (s *Store) openRecordTx(ctx context.Context, tx *sql.Tx, start RunStart) error {
	author := elements.RunAuthor(start.Run, start.Workflow, "")
	encoded, err := json.Marshal(author)
	if err != nil {
		return err
	}
	at := formatTime(start.At)
	created, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO "+s.tables.elements+
		" (type, id, status, status_changed_at, status_author, created_at) VALUES (?, ?, 'open', ?, ?, ?)",
		start.Type, start.ID, at, string(encoded), at)
	if err != nil {
		return fmt.Errorf("creating the record of element %s/%s: %w", start.Type, start.ID, err)
	}
	if inserted, err := created.RowsAffected(); err != nil {
		return err
	} else if inserted == 0 {
		if !start.Reopens {
			return nil
		}
		reopened, err := tx.ExecContext(ctx, "UPDATE "+s.tables.elements+
			" SET status = 'open', status_changed_at = ?, status_author = ?, status_note = '' WHERE type = ? AND id = ? AND status = 'closed'",
			at, string(encoded), start.Type, start.ID)
		if err != nil {
			return fmt.Errorf("reopening element %s/%s: %w", start.Type, start.ID, err)
		}
		if changed, err := reopened.RowsAffected(); err != nil || changed == 0 {
			return err
		}
	}
	return s.recordStatus(ctx, tx, start.Type, start.ID, at, elements.Open, string(encoded), "")
}

func (s *Store) recordStatus(ctx context.Context, tx *sql.Tx, typ, id, at string, status elements.Status, author, note string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO "+s.tables.statuses+" (type, id, at, status, author, note) VALUES (?, ?, ?, ?, ?, ?)",
		typ, id, at, string(status), author, note)
	if err != nil {
		return fmt.Errorf("recording the status of element %s/%s: %w", typ, id, err)
	}
	return nil
}

// Get reads an element's record.
func (s *Store) Get(ctx context.Context, typ, id string) (elements.Record, error) {
	var record elements.Record
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		record, err = s.get(ctx, tx, typ, id)
		return err
	})
	return record, err
}

func (s *Store) get(ctx context.Context, tx *sql.Tx, typ, id string) (elements.Record, error) {
	record := elements.Record{Type: typ, ID: id}
	var status, changed, author, created string
	err := tx.QueryRowContext(ctx, "SELECT title, link, status, status_changed_at, status_author, status_note, created_at FROM "+s.tables.elements+" WHERE type = ? AND id = ?", typ, id).
		Scan(&record.Title, &record.Link, &status, &changed, &author, &record.StatusNote, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return record, elements.ErrNotFound
	}
	if err != nil {
		return record, fmt.Errorf("reading element %s/%s: %w", typ, id, err)
	}
	record.Status = elements.Status(status)
	if record.StatusChangedAt, err = parseTime(changed); err != nil {
		return record, err
	}
	if record.CreatedAt, err = parseTime(created); err != nil {
		return record, err
	}
	if err := json.Unmarshal([]byte(author), &record.StatusBy); err != nil {
		return record, err
	}
	record.Arms, err = s.ArmsTx(ctx, tx, typ, id)
	return record, err
}

// SetStatus opens or closes an element. Setting its current status changes
// nothing and records no change, so a repeated request is harmless.
func (s *Store) SetStatus(ctx context.Context, typ, id string, status elements.Status, author elements.Author, note string, at time.Time) (elements.Record, error) {
	if err := elements.CheckNote("note", note); err != nil {
		return elements.Record{}, err
	}
	var record elements.Record
	err := s.database.Write(ctx, func(tx *sql.Tx) (err error) {
		if record, err = s.get(ctx, tx, typ, id); err != nil || record.Status == status {
			return err
		}
		record, err = s.setStatusTx(ctx, tx, typ, id, status, author, note, at)
		return err
	})
	return record, err
}

func (s *Store) setStatusTx(ctx context.Context, tx *sql.Tx, typ, id string, status elements.Status, author elements.Author, note string, at time.Time) (elements.Record, error) {
	encoded, err := json.Marshal(author)
	if err != nil {
		return elements.Record{}, err
	}
	when := formatTime(at)
	if _, err := tx.ExecContext(ctx, "UPDATE "+s.tables.elements+" SET status = ?, status_changed_at = ?, status_author = ?, status_note = ? WHERE type = ? AND id = ?",
		string(status), when, string(encoded), note, typ, id); err != nil {
		return elements.Record{}, fmt.Errorf("changing the status of element %s/%s: %w", typ, id, err)
	}
	if err := s.recordStatus(ctx, tx, typ, id, when, status, string(encoded), note); err != nil {
		return elements.Record{}, err
	}
	return s.get(ctx, tx, typ, id)
}

// Describe sets an element's title, its link, or both; nil leaves a field
// as it is and empty clears it.
func (s *Store) Describe(ctx context.Context, typ, id string, title, link *string) (elements.Record, error) {
	if title != nil {
		if err := elements.CheckTitle("title", *title); err != nil {
			return elements.Record{}, err
		}
	}
	if link != nil {
		if err := elements.CheckLink("link", *link); err != nil {
			return elements.Record{}, err
		}
	}
	var record elements.Record
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.get(ctx, tx, typ, id)
		if err != nil {
			return err
		}
		if title != nil {
			current.Title = *title
		}
		if link != nil {
			current.Link = *link
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.tables.elements+" SET title = ?, link = ? WHERE type = ? AND id = ?",
			current.Title, current.Link, typ, id); err != nil {
			return fmt.Errorf("describing element %s/%s: %w", typ, id, err)
		}
		record = current
		return nil
	})
	return record, err
}

// ArmsTx returns the arm of each experiment the element drew.
func (s *Store) ArmsTx(ctx context.Context, tx *sql.Tx, typ, id string) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT experiment, arm FROM "+s.tables.arms+" WHERE type = ? AND id = ?", typ, id)
	if err != nil {
		return nil, fmt.Errorf("reading the arms of element %s/%s: %w", typ, id, err)
	}
	defer rows.Close()
	arms := make(map[string]string)
	for rows.Next() {
		var experiment, arm string
		if err := rows.Scan(&experiment, &arm); err != nil {
			return nil, err
		}
		arms[experiment] = arm
	}
	return arms, rows.Err()
}

// KeepArmsTx records the arms the element drew, replacing those of the same
// experiments.
func (s *Store) KeepArmsTx(ctx context.Context, tx *sql.Tx, typ, id string, arms map[string]string) error {
	for experiment, arm := range arms {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.tables.arms+" (type, id, experiment, arm) VALUES (?, ?, ?, ?)"+
			" ON CONFLICT (type, id, experiment) DO UPDATE SET arm = excluded.arm WHERE arm <> excluded.arm",
			typ, id, experiment, arm); err != nil {
			return fmt.Errorf("recording an arm of element %s/%s: %w", typ, id, err)
		}
	}
	return nil
}

// Statuses returns an element's status changes, newest first.
func (s *Store) Statuses(ctx context.Context, typ, id string) ([]elements.StatusChange, error) {
	changes := []elements.StatusChange{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		if _, err := s.get(ctx, tx, typ, id); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT at, status, author, note FROM "+s.tables.statuses+" WHERE type = ? AND id = ? ORDER BY rowid DESC", typ, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var change elements.StatusChange
			var at, status, author string
			if err := rows.Scan(&at, &status, &author, &change.Note); err != nil {
				return err
			}
			change.Status = elements.Status(status)
			if change.At, err = parseTime(at); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(author), &change.Author); err != nil {
				return err
			}
			changes = append(changes, change)
		}
		return rows.Err()
	})
	return changes, err
}

func checkPrefix(prefix string) error {
	for i, c := range prefix {
		if c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return fmt.Errorf("element store prefix must contain lowercase ASCII letters, underscores and non-leading digits")
	}
	return nil
}

// timeLayout matches the workflow store: fixed width in UTC, so text order is
// time order.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

func formatTime(at time.Time) string { return at.UTC().Format(timeLayout) }

func parseTime(text string) (time.Time, error) {
	at, err := time.Parse(timeLayout, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("reading a stored time: %w", err)
	}
	return at, nil
}

// schemaFS renders the prefix marker in embedded SQL files.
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
