package store

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/objects"
)

// Snapshot copies a namespace to a new one that nobody can change. The bytes
// are shared, never copied.
func (s *Store) Snapshot(ctx context.Context, tx *sql.Tx, source, destination string) error {
	if err := s.checkCopy(ctx, tx, source, destination); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_namespaces(name, immutable) VALUES (?, 1) ON CONFLICT DO NOTHING", destination)
	if err != nil {
		return err
	}
	created, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if created != 1 {
		return fmt.Errorf("snapshot destination already exists: %w", objects.ErrConflict)
	}
	return copyRows(ctx, tx, source, destination, "")
}

// Freeze closes a namespace to further writes, including uploads in flight. It
// succeeds on a namespace already closed.
func (s *Store) Freeze(ctx context.Context, tx *sql.Tx, namespace string) error {
	if _, err := objects.Key(namespace); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_namespaces(name,immutable) VALUES (?,1) ON CONFLICT(name) DO UPDATE SET immutable=1", namespace)
	return err
}

// Replace makes the mutable destination a copy of the source, which may be
// absent: an absent source leaves it empty.
func (s *Store) Replace(ctx context.Context, tx *sql.Tx, source, destination string) error {
	if err := s.checkCopy(ctx, tx, source, destination); err != nil {
		return err
	}
	if err := mutable(ctx, tx, destination); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE namespace=?", destination); err != nil {
		return err
	}
	return copyRows(ctx, tx, source, destination, "")
}

// Remove drops a namespace with its objects, closed or not. The bytes stay as
// long as another namespace, a reader or a recorded call uses them.
func (s *Store) Remove(ctx context.Context, tx *sql.Tx, namespace string) error {
	if _, err := objects.Key(namespace); err != nil {
		return err
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_namespaces WHERE name=?", namespace)
	return err
}

// Take names a destination key TakeKeys makes equal to the source's. Expect and
// Mode identify the destination file; an empty Expect means absent.
type Take struct {
	Key, Expect string
	Mode        uint32
}

// TakeKeys gives each listed key of the mutable destination what the source
// holds under it, labels included, or removes it where the source has nothing.
// A destination that is not the expected version is refused with ErrConflict,
// leaving the transaction to the caller.
func (s *Store) TakeKeys(ctx context.Context, tx *sql.Tx, source, destination string, takes []Take) error {
	if err := s.checkCopy(ctx, tx, source, destination); err != nil {
		return err
	}
	if err := mutable(ctx, tx, destination); err != nil {
		return err
	}
	for _, take := range takes {
		address := objects.Address{Namespace: destination, Key: take.Key}
		if err := validateAddress(address); err != nil {
			return err
		}
		current, err := lookup(ctx, tx, address)
		if err != nil {
			return err
		}
		if current == nil && take.Expect != "" || current != nil && (current.ETag != take.Expect || current.Mode != take.Mode) {
			return fmt.Errorf("%s changed meanwhile: %w", take.Key, objects.ErrConflict)
		}
		if err := remove(ctx, tx, address); err != nil {
			return err
		}
		if err := copyRows(ctx, tx, source, destination, take.Key); err != nil {
			return err
		}
	}
	return nil
}

// States lists the objects of a namespace by key, each with a state that changes
// with its content, kind or mode.
func (s *Store) States(ctx context.Context, tx *sql.Tx, namespace string) (map[string]objects.FileState, error) {
	rows, err := tx.QueryContext(ctx, "SELECT key, kind, mode, etag FROM "+table+" WHERE namespace = ?", namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[string]objects.FileState)
	for rows.Next() {
		var key string
		var state objects.FileState
		if err := rows.Scan(&key, &state.Kind, &state.Mode, &state.ETag); err != nil {
			return nil, err
		}
		states[key] = state
	}
	return states, rows.Err()
}

func (s *Store) checkCopy(ctx context.Context, tx *sql.Tx, source, destination string) error {
	for _, namespace := range []string{source, destination} {
		if _, err := objects.Key(namespace); err != nil {
			return err
		}
	}
	if source == destination {
		return fmt.Errorf("the destination must differ from the source: %w", objects.ErrInvalid)
	}
	return s.check(ctx, tx)
}

// copyRows catalogs the source's objects, or the one at a key, under the
// destination with their labels.
func copyRows(ctx context.Context, tx *sql.Tx, source, destination, key string) error {
	for _, statement := range []string{
		"INSERT INTO " + table + " (namespace,key,id,revision,etag,kind,size,mode,target,blob,base,updated_at)" +
			" SELECT ?1,key,lower(hex(randomblob(16))),1,etag,kind,size,mode,target,blob,base,updated_at FROM " + table + " WHERE namespace=?2 AND (?3='' OR key=?3)",
		"INSERT INTO ordos_resource_labels (namespace,key,name,value) SELECT ?1,key,name,value FROM ordos_resource_labels WHERE namespace=?2 AND (?3='' OR key=?3)",
	} {
		if _, err := tx.ExecContext(ctx, statement, destination, source, key); err != nil {
			return err
		}
	}
	return nil
}

// RemoveUnder releases the matching namespaces in one transaction. When
// keepCompleted is set, only completed outputs with files stay.
func (s *Store) RemoveUnder(ctx context.Context, tx *sql.Tx, prefix string, keepCompleted bool) error {
	if _, err := objects.Key(prefix); err != nil {
		return err
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	where := "name>=? AND name<?"
	if keepCompleted {
		where += " AND (immutable=0 OR NOT EXISTS(SELECT 1 FROM " + table + " WHERE namespace=ordos_resource_namespaces.name))"
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_namespaces WHERE "+where, prefix, prefixEnd(prefix))
	return err
}
