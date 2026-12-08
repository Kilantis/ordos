package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

const leaseLifetime = 5 * time.Minute

var errLeaseExpired = errors.New("resource transfer protection expired")

type transfer struct {
	store   *Store
	id, pin string
	expires time.Time
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
}

func (s *Store) reserve(ctx context.Context, tx *sql.Tx, pin string) (*transfer, error) {
	t := &transfer{store: s, id: token(), pin: pin, expires: time.Now().Add(leaseLifetime)}
	if deleting, err := t.deleting(ctx, tx); err != nil {
		return nil, err
	} else if deleting {
		return nil, errLeaseExpired
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_leases(id,expires) VALUES (?,?)", t.id, t.expires.UnixNano()); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_pins(lease_id,key) VALUES (?,?)", t.id, pin); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) protect(ctx context.Context, pin string) (*transfer, error) {
	var t *transfer
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		t, err = s.reserve(ctx, tx, pin)
		return err
	})
	if err != nil {
		return nil, err
	}
	t.start(ctx)
	return t, nil
}

func (t *transfer) deleting(ctx context.Context, tx *sql.Tx) (bool, error) {
	query := "SELECT EXISTS(SELECT 1 FROM ordos_resource_deletions WHERE blob=?)"
	args := []any{t.pin}
	if strings.HasSuffix(t.pin, "/") {
		query = "SELECT EXISTS(SELECT 1 FROM ordos_resource_deletions WHERE blob>=? AND blob<?)"
		args = append(args, prefixEnd(t.pin))
	}
	var deleting bool
	err := tx.QueryRowContext(ctx, query, args...).Scan(&deleting)
	return deleting, err
}

func (t *transfer) check(ctx context.Context, tx *sql.Tx) error {
	var active bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ordos_resource_leases WHERE id=? AND expires>?)", t.id, time.Now().UnixNano()).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errLeaseExpired
	}
	if deleting, err := t.deleting(ctx, tx); err != nil {
		return err
	} else if deleting {
		return errLeaseExpired
	}
	return nil
}

func (t *transfer) start(parent context.Context) {
	t.ctx, t.cancel = context.WithCancel(parent)
	t.done = make(chan struct{})
	// The deadline cancels I/O even if a renewal is waiting for the SQL writer.
	expiry := time.AfterFunc(time.Until(t.expires), t.cancel)
	go func() {
		defer close(t.done)
		defer expiry.Stop()
		ticker := time.NewTicker(leaseLifetime / 3)
		defer ticker.Stop()
		for {
			select {
			case <-t.ctx.Done():
				return
			case <-ticker.C:
				deadline := time.Now().Add(leaseLifetime)
				err := t.store.database.Write(t.ctx, func(tx *sql.Tx) error {
					if err := t.check(t.ctx, tx); err != nil {
						return err
					}
					_, err := tx.ExecContext(t.ctx, "UPDATE ordos_resource_leases SET expires=? WHERE id=?", deadline.UnixNano(), t.id)
					return err
				})
				if err != nil {
					t.cancel()
					return
				}
				expiry.Reset(time.Until(deadline))
			}
		}
	}()
}

func (t *transfer) close() {
	t.once.Do(func() {
		t.cancel()
		<-t.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = t.store.database.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_leases WHERE id=?", t.id)
			return err
		})
	})
}

type pinnedReader struct {
	io.ReadCloser
	transfer *transfer
}

func (r *pinnedReader) Read(data []byte) (int, error) {
	if err := r.transfer.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.ReadCloser.Read(data)
	if canceled := r.transfer.ctx.Err(); canceled != nil {
		return 0, canceled
	}
	return n, err
}

func (r *pinnedReader) Close() error {
	err := r.ReadCloser.Close()
	r.transfer.close()
	return err
}
