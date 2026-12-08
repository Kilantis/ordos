// Package hooks persists webhook calls using a migrated database.
// Hook calls are paged in reverse write order, which can differ from arrival order
// because persistence follows trigger evaluation. Records do not expire automatically.
package hooks

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strconv"
	"time"
)

// Table names defined by the schema.
const (
	receivedHooks = "received_hooks"
)

//go:embed schema
var files embed.FS

// Schema returns the stable migration namespace and embedded SQL files.
// Preserve the namespace and applied files; add new files for schema changes.
func Schema() (string, fs.FS, error) {
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, fmt.Errorf("read hook schema: %w", err)
	}
	return "hooks", schema, nil
}

// timeLayout uses fixed-width fractions so UTC timestamps sort chronologically
// as text; trimming fractional zeros would break that ordering.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatTime uses the canonical UTC storage format.
func formatTime(at time.Time) string { return at.UTC().Format(timeLayout) }

// parseTime parses a stored timestamp and normalizes it to UTC.
func parseTime(text string) (time.Time, error) {
	at, err := time.Parse(timeLayout, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", text, err)
	}
	return at.UTC(), nil
}

// writeJSON encodes a value for a text column.
func writeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %T as JSON: %w", value, err)
	}
	return string(encoded), nil
}

// readJSON decodes a JSON text column.
func readJSON[T any](text string) (T, error) {
	var value T
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return value, fmt.Errorf("decode %T from JSON %q: %w", value, text, err)
	}
	return value, nil
}

// maxPage mirrors the hooks API's 200-item policy. Enforce it here too so direct
// repository callers cannot load unbounded history, including request bodies.
const maxPage = 200

// checkLimit requires an explicit bounded page size; zero is not unlimited.
func checkLimit(limit int) error {
	if limit < 1 || limit > maxPage {
		return fmt.Errorf("field limit: want a page size from 1 to %d, got %d", maxPage, limit)
	}
	return nil
}

// readCursor parses the last row of the preceding page. Empty starts at the
// newest row. Reject malformed cursors instead of silently restarting pagination,
// which could trap a caller in a loop over the newest page.
func readCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	rowID, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil || rowID < 1 {
		return 0, fmt.Errorf("field cursor: want a positive row ID, got %q", cursor)
	}
	return rowID, nil
}

// writeCursor encodes the last row returned by a page.
func writeCursor(row int64) string {
	return strconv.FormatInt(row, 10)
}
