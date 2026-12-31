// Package outputs keeps what the jobs of a run add for the steps after them:
// named items with inline data and files.
package outputs

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/db"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "outputs", files, err
}

const (
	// MaxDataBytes bounds an item's inline data, like that of an event. Files
	// carry larger content.
	MaxDataBytes = 64 << 10
	// MaxItems bounds what one attempt adds: the inputs of a job are read whole.
	MaxItems = 100

	maxNameBytes = 200
)

var (
	ErrInvalid = errors.New("invalid output")
	ErrTaken   = errors.New("another output has this ID")
	ErrTooMany = errors.New("too many outputs")
)

// Item is one output of a job.
type Item struct {
	ID       string
	RunID    string
	JobRunID string
	Name     string
	// Data is a JSON value, or nothing.
	Data json.RawMessage
	// Outcome is Unretained when the job may not add outputs. No job reads such
	// an item.
	Outcome activity.Outcome
	// Removed says that the lifecycle dropped the data and files.
	Removed bool
	At      time.Time
}

func (i Item) check() error {
	if err := CheckID(i.ID); err != nil {
		return err
	}
	switch {
	case i.Name == "" || len(i.Name) > maxNameBytes || !utf8.ValidString(i.Name) || strings.ContainsFunc(i.Name, unicode.IsControl):
		return fmt.Errorf("name must contain 1–%d UTF-8 bytes without control characters: %w", maxNameBytes, ErrInvalid)
	case len(i.Data) > MaxDataBytes:
		return fmt.Errorf("data must contain at most %d bytes of JSON; attach a file for more: %w", MaxDataBytes, ErrInvalid)
	case len(i.Data) > 0 && (!utf8.Valid(i.Data) || !json.Valid(i.Data)):
		return fmt.Errorf("data must be UTF-8 JSON: %w", ErrInvalid)
	}
	return nil
}

var outputID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// CheckID validates the ID a job chooses for an item before sending its files.
func CheckID(id string) error {
	if !outputID.MatchString(id) {
		return fmt.Errorf("ID must be 32 lowercase hexadecimal digits: %w", ErrInvalid)
	}
	return nil
}

// Namespace holds the files of an item. An attempt cannot reach another's.
func Namespace(jobRunID, id string) string { return namespaces + jobRunID + "/" + id }

const namespaces = "output/"

type Store struct {
	db       *db.Database
	files    *objectstore.Store
	activity *activity.Store
}

func New(database *db.Database, files *objectstore.Store, calls *activity.Store) *Store {
	return &Store{db: database, files: files, activity: calls}
}

// Add records an item of the caller's attempt and closes its files. Adding the
// same item again records another call without duplicating the item.
func (s *Store) Add(ctx context.Context, caller activity.Caller, guard func(context.Context, *sql.Tx) error, item Item) (Item, error) {
	item.RunID, item.JobRunID, item.At = caller.RunID, caller.JobRunID, time.Now().UTC()
	if item.Outcome == "" {
		item.Outcome = activity.Retained
	}
	if err := item.check(); err != nil {
		return item, err
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if err := guard(ctx, tx); err != nil {
			return err
		}
		record := func() error {
			return s.activity.Record(ctx, tx, caller, activity.Call{Resource: activity.Output, Operation: activity.Write, Outcome: item.Outcome, Key: item.Name, Submitted: string(item.Data)})
		}
		existing, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM ordos_outputs WHERE id=?", item.ID))
		if err == nil {
			if existing.JobRunID != item.JobRunID || existing.Name != item.Name || !bytes.Equal(existing.Data, item.Data) {
				return ErrTaken
			}
			item = existing
			return record()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var added int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM ordos_outputs WHERE job_run=?", item.JobRunID).Scan(&added); err != nil {
			return err
		}
		if added >= MaxItems {
			return fmt.Errorf("a job adds at most %d outputs: %w", MaxItems, ErrTooMany)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_outputs(id,run,job_run,name,data,outcome,at) VALUES (?,?,?,?,?,?,?)",
			item.ID, item.RunID, item.JobRunID, item.Name, string(item.Data), item.Outcome, item.At.Format(time.RFC3339Nano)); err != nil {
			return err
		}
		namespace := Namespace(item.JobRunID, item.ID)
		if item.Outcome == activity.Unretained {
			if err := s.files.Remove(ctx, tx, namespace); err != nil {
				return err
			}
		}
		if err := s.files.Freeze(ctx, tx, namespace); err != nil {
			return err
		}
		return record()
	})
	return item, err
}

const columns = "id,run,job_run,name,data,outcome,removed,at"

func scan(row interface{ Scan(...any) error }) (Item, error) {
	var item Item
	var data, at string
	if err := row.Scan(&item.ID, &item.RunID, &item.JobRunID, &item.Name, &data, &item.Outcome, &item.Removed, &at); err != nil {
		return item, err
	}
	if data != "" {
		item.Data = json.RawMessage(data)
	}
	var err error
	item.At, err = time.Parse(time.RFC3339Nano, at)
	return item, err
}

// List returns every item a run's jobs added, oldest first.
func (s *Store) List(ctx context.Context, runID string) ([]Item, error) {
	var items []Item
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM ordos_outputs WHERE run=? ORDER BY sequence", runID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			item, err := scan(rows)
			if err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

// Finish releases incomplete uploads and discards outputs no later job may
// read. The run keeps their names and states. Only activity keeps their content.
func (s *Store) Finish(ctx context.Context, tx *sql.Tx, jobRunID string, succeeded bool) error {
	if _, err := tx.ExecContext(ctx, "UPDATE ordos_outputs SET data='' WHERE job_run=? AND (NOT ? OR outcome=?)", jobRunID, succeeded, activity.Unretained); err != nil {
		return err
	}
	return s.files.RemoveUnder(ctx, tx, namespaces+jobRunID+"/", succeeded)
}

// RemoveContentTx drops the data and files of a run's outputs, which stay in its
// list as removed.
func (s *Store) RemoveContentTx(ctx context.Context, tx *sql.Tx, runID string) error {
	if err := s.removeFiles(ctx, tx, runID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE ordos_outputs SET data='',removed=1 WHERE run=?", runID)
	return err
}

// RemoveTx deletes the outputs of a run.
func (s *Store) RemoveTx(ctx context.Context, tx *sql.Tx, runID string) error {
	if err := s.removeFiles(ctx, tx, runID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM ordos_outputs WHERE run=?", runID)
	return err
}

func (s *Store) removeFiles(ctx context.Context, tx *sql.Tx, runID string) error {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT job_run FROM ordos_outputs WHERE run=?", runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var jobs []string
	for rows.Next() {
		var job string
		if err := rows.Scan(&job); err != nil {
			return err
		}
		jobs = append(jobs, job)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.files.RemoveUnder(ctx, tx, namespaces+job+"/", false); err != nil {
			return err
		}
	}
	return nil
}
