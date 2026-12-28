package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Page selects live records or an archive. First and Next are absolute record
// offsets, so trimming never renumbers retained records. When LogArchived is
// true, Records is empty and the archive starts at First.
type Page struct {
	Records     []protocol.Record
	LogArchived bool
	// LogRemoved means the lifecycle deleted the archive.
	LogRemoved bool
	First      int
	Next       int
	Closed     bool
}

// ReadPage reads from after, or First if older records were trimmed. The archive
// marker and live rows share a snapshot: archival cleanup cannot remove rows
// between deciding where to read and fetching the requested page.
func (l *Log) ReadPage(ctx context.Context, after, limit int) (Page, error) {
	if after < 0 {
		return Page{}, fmt.Errorf("field after: record offset must be nonnegative, got %d", after)
	}
	if limit < 1 || limit > 200 {
		return Page{}, fmt.Errorf("field limit: page size must be between 1 and 200, got %d", limit)
	}
	var page Page
	err := l.database.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT log_archived, log_removed, first_record, log_closed FROM "+l.progress+" WHERE job_run = ?", l.jobRun).Scan(&page.LogArchived, &page.LogRemoved, &page.First, &page.Closed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read attempt %s archive status: %w", l.jobRun, err)
		}
		page.Next = max(after, page.First)
		if page.LogArchived {
			return nil
		}
		page.Records, err = l.readLivePage(ctx, tx, page.Next-page.First, limit)
		page.Next += len(page.Records)
		return err
	})
	if err != nil {
		return Page{}, err
	}
	return page, nil
}

// readLivePage expands batches inside SQLite so only requested records cross
// into Go. Numeric array indexes preserve order for batches with ten or more
// records. SQLite may still scan preceding records to satisfy a large offset.
func (l *Log) readLivePage(ctx context.Context, tx *sql.Tx, after, limit int) ([]protocol.Record, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT entry.value FROM "+l.logBatches+" AS batch, json_each(batch.records) AS entry"+
			" WHERE batch.job_run = ? ORDER BY batch.number, CAST(entry.key AS INTEGER) LIMIT ? OFFSET ?",
		l.jobRun, limit, after)
	if err != nil {
		return nil, fmt.Errorf("read attempt %s log page: %w", l.jobRun, err)
	}
	defer rows.Close()
	var records []protocol.Record
	for rows.Next() {
		var encoded string
		if err := rows.Scan(&encoded); err != nil {
			return nil, fmt.Errorf("scan attempt %s log record: %w", l.jobRun, err)
		}
		record, err := readJSON[protocol.Record](encoded)
		if err != nil {
			return nil, fmt.Errorf("decode attempt %s log record: %w", l.jobRun, err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attempt %s log page: %w", l.jobRun, err)
	}
	return records, nil
}
