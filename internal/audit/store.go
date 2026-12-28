package audit

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "audit", files, err
}

// LinePrefix starts the lines that carry a record on the standard output.
const LinePrefix = "ORDOS-AUDIT "

// Settings choose what is recorded.
type Settings struct {
	Classes []Class `json:"classes" enum:"reads,writes,refusals" doc:"The requests recorded: those that read, those that change something and those refused."`
	Stdout  bool    `json:"stdout" doc:"Also write each record to the server's standard output, as one line of JSON after ORDOS-AUDIT."`
}

// Store keeps the records of the classes the project chose.
type Store struct {
	db       *db.Database
	settings func() Settings
	output   io.Writer
}

// New returns a store that reads its settings at the start of each request and
// writes the lines of records to output, which must accept concurrent writes.
func New(database *db.Database, settings func() Settings, output io.Writer) *Store {
	return &Store{db: database, settings: settings, output: output}
}

// timeFormat keeps the order of times when their texts are compared.
const timeFormat = "2006-01-02T15:04:05.000000000Z"

// Recorder saves a request after its handler has finished.
type Recorder func(context.Context, Record) error

// Recorder captures the settings before the handler can change them. A
// request disabling the audit must still be recorded under the old settings.
func (s *Store) Recorder() Recorder {
	settings := s.settings()
	return func(ctx context.Context, record Record) error {
		return s.add(ctx, record, settings)
	}
}

func (s *Store) add(ctx context.Context, record Record, settings Settings) error {
	if !slices.Contains(settings.Classes, record.Class) {
		return nil
	}
	record.At = record.At.UTC()
	objects := "[]"
	if len(record.Objects) > 0 {
		encoded, err := json.Marshal(record.Objects)
		if err != nil {
			return err
		}
		objects = string(encoded)
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT INTO ordos_audit (at,class,principal,proof,operation,method,path,status,run_id,job_run_id,objects) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
			record.At.Format(timeFormat), record.Class, record.Principal, record.Proof, record.Operation, record.Method, record.Path, record.Status, record.RunID, record.JobRunID, objects)
		if err != nil {
			return err
		}
		record.ID, err = result.LastInsertId()
		return err
	}); err != nil {
		return fmt.Errorf("keeping an audit record: %w", err)
	}
	if !settings.Stdout {
		return nil
	}
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if _, err := s.output.Write(slices.Concat([]byte(LinePrefix), line, []byte("\n"))); err != nil {
		return fmt.Errorf("writing an audit record: %w", err)
	}
	return nil
}

// Filter selects records, newest first. Zero values select everything.
type Filter struct {
	Class     Class
	Principal string
	Operation string
	RunID     string
	JobRunID  string
	// Text matches part of the path or of an object's path.
	Text string
	// From is inclusive and To exclusive.
	From, To time.Time
	// Before selects the records older than this ID.
	Before int64
	Limit  int
}

// Page holds records and the Before of the next page, zero on the last one.
type Page struct {
	Records []Record
	Next    int64
}

func (s *Store) List(ctx context.Context, filter Filter) (Page, error) {
	page := Page{Records: []Record{}}
	if filter.Limit < 1 || filter.Limit > 1000 || filter.Before < 0 || filter.Class != "" && !filter.Class.Valid() {
		return page, ErrInvalid
	}
	where, args := []string{"1"}, []any{}
	for _, field := range []struct{ column, value string }{
		{"class", string(filter.Class)}, {"principal", filter.Principal}, {"operation", filter.Operation}, {"run_id", filter.RunID}, {"job_run_id", filter.JobRunID},
	} {
		if field.value != "" {
			where, args = append(where, field.column+"=?"), append(args, field.value)
		}
	}
	if filter.Text != "" {
		where = append(where, "(instr(lower(path),lower(?))>0 OR EXISTS(SELECT 1 FROM json_each(objects) WHERE instr(lower(value),lower(?))>0))")
		args = append(args, filter.Text, filter.Text)
	}
	if !filter.From.IsZero() {
		where, args = append(where, "at>=?"), append(args, filter.From.UTC().Format(timeFormat))
	}
	if !filter.To.IsZero() {
		where, args = append(where, "at<?"), append(args, filter.To.UTC().Format(timeFormat))
	}
	if filter.Before > 0 {
		where, args = append(where, "id<?"), append(args, filter.Before)
	}
	args = append(args, filter.Limit+1)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,at,class,principal,proof,operation,method,path,status,run_id,job_run_id,objects FROM ordos_audit WHERE "+
			strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Records) == filter.Limit {
				page.Next = page.Records[len(page.Records)-1].ID
				break
			}
			var record Record
			var at, objects string
			if err := rows.Scan(&record.ID, &at, &record.Class, &record.Principal, &record.Proof, &record.Operation, &record.Method, &record.Path, &record.Status,
				&record.RunID, &record.JobRunID, &objects); err != nil {
				return err
			}
			if record.At, err = time.Parse(timeFormat, at); err != nil {
				return err
			}
			if objects != "[]" {
				if err := json.Unmarshal([]byte(objects), &record.Objects); err != nil {
					return err
				}
			}
			page.Records = append(page.Records, record)
		}
		return rows.Err()
	})
	return page, err
}
