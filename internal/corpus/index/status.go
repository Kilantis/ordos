package index

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
)

// State is one entry's index state in a query over entries aliased d joined
// with Join. An entry that is not active reports its own state, which matters
// more to a reader than its place in the queue.
const State = "CASE WHEN d.state<>'active' THEN d.state ELSE t.state END"

// StatusColumns select what StatusRow scans.
const StatusColumns = State + ",coalesce(t.error,''),coalesce(t.attempts,0),coalesce(t.next_attempt,0)"

// Join adds the index state t to a query over entries aliased d.
func (x *Index) Join() string { return " LEFT JOIN " + x.targets + " t ON t.entry=d.id" }

// StatusRow receives StatusColumns from a query.
type StatusRow struct {
	status corpus.IndexStatus
	next   int64
}

func (r *StatusRow) Fields() []any {
	return []any{&r.status.State, &r.status.Error, &r.status.Attempts, &r.next}
}

func (r *StatusRow) Status() corpus.IndexStatus {
	if r.next != 0 {
		at := time.UnixMilli(r.next).UTC()
		r.status.NextAttempt = &at
	}
	return r.status
}

// Status reports where one entry stands in the index.
func (x *Index) Status(ctx context.Context, tx *sql.Tx, entry string) (corpus.IndexStatus, error) {
	var row StatusRow
	err := tx.QueryRowContext(ctx, "SELECT "+StatusColumns+" FROM "+x.entries+" d"+x.Join()+" WHERE d.id=?", entry).Scan(row.Fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		return corpus.IndexStatus{}, corpus.ErrNotFound
	}
	return row.Status(), err
}

// Overview reports the whole index and one reindex request: the given one, or
// the latest request for every entry.
func (x *Index) Overview(ctx context.Context, request string) (corpus.IndexOverview, error) {
	overview := corpus.IndexOverview{Counts: []corpus.IndexCount{}}
	err := x.db.Read(ctx, func(tx *sql.Tx) error {
		var latest string
		if err := tx.QueryRowContext(ctx, "SELECT rebuilding,request FROM "+x.state).Scan(&overview.Rebuilding, &latest); err != nil {
			return err
		}
		// Every embedding has the model's dimensions, so one length stands for all.
		if err := tx.QueryRowContext(ctx, "SELECT count(*)*coalesce((SELECT length(embedding) FROM "+x.passages+" LIMIT 1),0) FROM "+x.passages).Scan(&overview.Disk.IndexBytes); err != nil {
			return err
		}
		if err := x.counts(ctx, tx, &overview); err != nil {
			return err
		}
		if request == "" {
			request = latest
		}
		if request == "" {
			return nil
		}
		status := corpus.IndexRequest{ID: request, State: "ready"}
		if request == latest {
			if overview.Rebuilding {
				status.State = "pending"
			}
		} else {
			err := tx.QueryRowContext(ctx, "SELECT d.id,"+State+" FROM "+x.targets+" t JOIN "+x.entries+" d ON d.id=t.entry WHERE t.request=?", request).Scan(&status.Entry, &status.State)
			if errors.Is(err, sql.ErrNoRows) {
				return corpus.ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		overview.Request = &status
		return nil
	})
	return overview, err
}

func (x *Index) counts(ctx context.Context, tx *sql.Tx, overview *corpus.IndexOverview) error {
	rows, err := tx.QueryContext(ctx, "SELECT "+State+",count(*),sum((SELECT count(*) FROM "+x.passages+" p WHERE p.entry=d.id))"+
		" FROM "+x.entries+" d"+x.Join()+" GROUP BY 1 ORDER BY 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var count corpus.IndexCount
		if err := rows.Scan(&count.State, &count.Entries, &count.Passages); err != nil {
			return err
		}
		overview.Counts = append(overview.Counts, count)
	}
	return rows.Err()
}
