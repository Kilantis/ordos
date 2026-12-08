package hooks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/hooks"
)

// GetReceived loads the original payload and retained headers for one hook call.
func (s *Store) GetReceived(ctx context.Context, id string) (hooks.Received, error) {
	var received hooks.Received
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, "SELECT rowid, id, endpoint, path, at, headers, body, fault, triggered FROM "+receivedHooks+" WHERE id = ?", id)
		_, value, err := scanReceived(row)
		if errors.Is(err, sql.ErrNoRows) {
			return hooks.ErrNotFound
		}
		received = value
		return err
	})
	return received, err
}

// Store persists received hooks for an ordos project.
type Store struct {
	database *db.Database
}

// NewStore uses a database whose hook schema has already been applied.
func NewStore(database *db.Database) *Store {
	return &Store{database: database}
}

// KeepReceived preserves a received hook, including malformed bodies, as raw
// bytes so troubleshooting shows exactly what the sender provided.
func (s *Store) KeepReceived(ctx context.Context, received hooks.Received) error {
	headers, err := writeJSON(received.Headers)
	if err != nil {
		return fmt.Errorf("encode hook %s headers: %w", received.ID, err)
	}
	triggered, err := writeJSON(received.Triggered)
	if err != nil {
		return fmt.Errorf("encode hook %s trigger results: %w", received.ID, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+receivedHooks+" (id, endpoint, path, at, headers, body, fault, triggered)"+
				" VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			received.ID, received.Endpoint, received.Path, formatTime(received.At),
			headers, received.Body, received.Fault, triggered)
		if err != nil {
			return fmt.Errorf("store hook %s received on %s: %w", received.ID, received.Path, err)
		}
		return nil
	})
}

// ListReceived returns hooks in reverse write order. Row cursors prevent new
// inserts from shifting pages or repeating rows. Fetch one extra row to distinguish
// a full final page from a page with more results, without decoding that extra row.
func (s *Store) ListReceived(ctx context.Context, q hooks.ReceivedQuery) (hooks.Page[hooks.Received], error) {
	if err := checkLimit(q.Limit); err != nil {
		return hooks.Page[hooks.Received]{}, err
	}
	from, err := readCursor(q.Cursor)
	if err != nil {
		return hooks.Page[hooks.Received]{}, err
	}
	var where []string
	var values []any
	if q.Endpoint != "" {
		where = append(where, "endpoint = ?")
		values = append(values, q.Endpoint)
	}

	if q.Search != "" {
		where = append(where,
			"(instr(lower(endpoint || ' ' || path || ' ' || fault), lower(?)) > 0 OR EXISTS ("+
				"SELECT 1 FROM json_each(triggered) WHERE instr(lower("+
				"coalesce(json_extract(value, '$.Trigger'), '') || ' ' || "+
				"coalesce(json_extract(value, '$.Workflow'), '') || ' ' || "+
				"coalesce(json_extract(value, '$.Element.Type'), '') || '/' || "+
				"coalesce(json_extract(value, '$.Element.ID'), '') || ' ' || "+
				"coalesce(json_extract(value, '$.Run'), '') || ' ' || "+
				"coalesce(json_extract(value, '$.Fault'), '')), lower(?)) > 0))")
		values = append(values, q.Search, q.Search)
	}
	// Filter stored trigger results before LIMIT so matches beyond the first
	// unfiltered page remain reachable. JSON fields follow hooks.Triggered.
	const hasRun = "EXISTS (SELECT 1 FROM json_each(triggered) WHERE coalesce(json_extract(value, '$.Run'), '') != '')"
	switch q.Result {
	case "":
	case "started":
		where = append(where, hasRun)
	case "none":
		where = append(where, "NOT "+hasRun)
	case "fault":
		where = append(where, "(fault != '' OR EXISTS (SELECT 1 FROM json_each(triggered) WHERE coalesce(json_extract(value, '$.Fault'), '') != ''))")
	default:
		return hooks.Page[hooks.Received]{}, fmt.Errorf("unknown hook result filter %q", q.Result)
	}
	if from > 0 {
		where = append(where, "rowid < ?")
		values = append(values, from)
	}
	// Large request data belongs to GetReceived, not a page of summaries.
	query := "SELECT rowid, id, endpoint, path, at, 'null', NULL, fault, triggered FROM " + receivedHooks
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY rowid DESC LIMIT ?"
	values = append(values, q.Limit+1)

	var page hooks.Page[hooks.Received]
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("list received hooks: %w", err)
		}
		defer rows.Close()

		page.Items = nil
		page.Next = ""
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				page.Next = writeCursor(last)
				return nil
			}
			row, received, err := scanReceived(rows)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, received)
			last = row
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate received hooks: %w", err)
		}
		return nil
	})
	if err != nil {
		return hooks.Page[hooks.Received]{}, err
	}
	return page, nil
}

// scanReceived decodes a hook and returns its pagination row ID.
func scanReceived(rows interface{ Scan(...any) error }) (int64, hooks.Received, error) {
	var row int64
	var received hooks.Received
	var timestamp, headers, triggered string
	if err := rows.Scan(&row, &received.ID, &received.Endpoint, &received.Path, &timestamp,
		&headers, &received.Body, &received.Fault, &triggered); err != nil {
		return 0, hooks.Received{}, fmt.Errorf("scan received hook: %w", err)
	}
	arrival, err := parseTime(timestamp)
	if err != nil {
		return 0, hooks.Received{}, fmt.Errorf("decode hook %s arrival time: %w", received.ID, err)
	}
	received.At = arrival
	if received.Headers, err = readJSON[map[string]string](headers); err != nil {
		return 0, hooks.Received{}, fmt.Errorf("decode hook %s headers: %w", received.ID, err)
	}
	if received.Triggered, err = readJSON[[]hooks.Triggered](triggered); err != nil {
		return 0, hooks.Received{}, fmt.Errorf("decode hook %s trigger results: %w", received.ID, err)
	}
	return row, received, nil
}

// Check the received-hook store contract at compile time.
var _ hooks.Store = (*Store)(nil)
