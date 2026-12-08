package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// OpenArchive closes the log, then streams one batch at a time from a read
// snapshot. Concurrent archival attempts read the same records; new batches are refused
// even if upload fails. For bound logs, callers must wait until every producer
// in the run has stopped, so retention cannot trim the source during archival. The snapshot
// includes the archive marker: readers see either the original records or the
// completed archive, never rows emptied by concurrent archival cleanup.
// A slow upload retains this read transaction and can delay WAL reclamation.
func (l *Log) OpenArchive(ctx context.Context) (io.ReadCloser, error) {
	if err := l.Close(ctx); err != nil {
		return nil, fmt.Errorf("close attempt %s log for archival: %w", l.jobRun, err)
	}
	input, output := io.Pipe()
	done := make(chan struct{})
	stream := &archiveReader{PipeReader: input, done: done}
	stream.stop = context.AfterFunc(ctx, func() { input.CloseWithError(ctx.Err()) })
	type openResult struct {
		stream io.ReadCloser
		err    error
	}
	ready := make(chan openResult, 1)
	go func() {
		defer close(done)
		opened := false
		err := l.database.Read(ctx, func(tx *sql.Tx) error {
			var archived bool
			err := tx.QueryRowContext(ctx, "SELECT log_archived FROM "+l.progress+" WHERE job_run = ?", l.jobRun).Scan(&archived)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read attempt %s archive status: %w", l.jobRun, err)
			}
			if archived {
				return nil
			}
			rows, err := tx.QueryContext(ctx, "SELECT records FROM "+l.logBatches+" WHERE job_run = ? ORDER BY number", l.jobRun)
			if err != nil {
				return fmt.Errorf("read attempt %s log batches: %w", l.jobRun, err)
			}
			defer rows.Close()
			opened = true
			ready <- openResult{stream: stream}
			encoder := json.NewEncoder(output)
			for rows.Next() {
				var encoded string
				if err := rows.Scan(&encoded); err != nil {
					return fmt.Errorf("scan attempt %s log batch: %w", l.jobRun, err)
				}
				records, err := readJSON[[]protocol.Record](encoded)
				if err != nil {
					return fmt.Errorf("decode attempt %s log batch: %w", l.jobRun, err)
				}
				for _, record := range records {
					if err := encoder.Encode(record); err != nil {
						return fmt.Errorf("encode attempt %s log record: %w", l.jobRun, err)
					}
				}
			}
			return rows.Err()
		})
		if !opened {
			ready <- openResult{err: err}
		}
		output.CloseWithError(err)
	}()
	result := <-ready
	if result.stream == nil {
		stream.Close()
	}
	return result.stream, result.err
}

// Close interrupts an unfinished encoder and waits for its transaction to end.
type archiveReader struct {
	*io.PipeReader
	done <-chan struct{}
	stop func() bool
}

func (r *archiveReader) Close() error {
	err := r.PipeReader.Close()
	<-r.done
	r.stop()
	return err
}
