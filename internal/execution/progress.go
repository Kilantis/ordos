package execution

import (
	"context"
	"fmt"
	"io"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Progress records attempt state that cannot be derived from log records.
// Container status belongs to the runner and timeouts to the application.
// Command progress remains in the log to avoid maintaining duplicate state.
type Progress struct {
	// FirstContactAt is the first worker contact, or zero if none has arrived. It
	// distinguishes startup from execution even when the first command is silent.
	FirstContactAt time.Time
	// Outcome is the worker's reported outcome, or nil until one arrives.
	Outcome *protocol.Outcome
	// Action is the job's step output, or nil until one is submitted.
	Action *protocol.Action
	// ArtifactError is the latest artifact storage error, or empty if none occurred.
	// It is for operators only: storage diagnostics may expose credentials.
	ArtifactError string
	// LogArchived means the log was stored successfully. Row deletion can still
	// need a retry. Readers must use this flag, not job completion, to choose
	// between the archive and live rows: a failed upload leaves only the rows.
	LogArchived bool
}

// ArchiveLog provides the records and state needed to archive one attempt's log.
type ArchiveLog interface {
	// OpenArchive closes the log to new batches, then streams ordered records as
	// newline-delimited JSON from a consistent snapshot. A failed upload leaves
	// the records frozen for retry. It returns nil if archival is already recorded.
	// The archive marker and records must share that snapshot, so concurrent
	// cleanup cannot turn a completed log into an empty replacement.
	// The caller must close the stream, including after an upload failure.
	OpenArchive(ctx context.Context) (io.ReadCloser, error)

	// MarkArchived records that the archive was stored successfully.
	MarkArchived(ctx context.Context) error
	// DeleteRecords removes live log rows without clearing progress. It must
	// succeed if the rows were already deleted, so cleanup can be retried.
	DeleteRecords(ctx context.Context) error
}

// LogArchive stores the completed attempt's log.
type LogArchive interface {
	// Size -1 means unknown length. A read error must prevent publication.
	Archive(ctx context.Context, content io.Reader, size int64) error
}

// Archive uploads a completed attempt's log, marks it archived, then deletes
// the live rows. This order keeps the log readable if uploading or cleanup fails.
// It applies to all completed attempts, including those whose runner was lost.
// Retries skip uploading an existing archive so empty rows cannot overwrite it.
// Callers must wait for the worker to stop producing records before archiving.
func Archive(ctx context.Context, log ArchiveLog, store LogArchive) error {
	archive, err := log.OpenArchive(ctx)
	if err != nil {
		return fmt.Errorf("opening attempt log archive: %w", err)
	}
	if archive == nil {
		// A previous upload may have succeeded while row deletion failed.
		return log.DeleteRecords(ctx)
	}
	defer archive.Close()
	if err := store.Archive(ctx, archive, -1); err != nil {
		return fmt.Errorf("uploading attempt log archive: %w", err)
	}
	if err := log.MarkArchived(ctx); err != nil {
		return fmt.Errorf("recording successful log archival: %w", err)
	}
	if err := log.DeleteRecords(ctx); err != nil {
		return fmt.Errorf("deleting archived log records: %w", err)
	}
	return nil
}
