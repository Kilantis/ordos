package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/objects"
)

// Rename atomically moves a key within its namespace, refusing an occupied target.
// Existing readers, snapshots and recorded operations retain their content.
// The ID and content ETag stay stable; the new revision records the new key.
func (s *Store) Rename(ctx context.Context, source, destination objects.Address, expectedETag string) (objects.Object, error) {
	if err := validateAddress(source); err != nil {
		return objects.Object{}, err
	}
	if err := validateAddress(destination); err != nil {
		return objects.Object{}, err
	}
	if source.Namespace != destination.Namespace {
		return objects.Object{}, fmt.Errorf("a rename stays within one namespace: %w", objects.ErrInvalid)
	}
	var entry record
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if entry, err = lookup(ctx, tx, source); err != nil {
			return err
		}
		if expectedETag != "" && expectedETag != entry.ETag {
			return objects.ErrConflict
		}
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, source.Namespace); err != nil {
			return err
		}
		if source.Key == destination.Key {
			return nil
		}
		if _, err := lookup(ctx, tx, destination); err == nil {
			return fmt.Errorf("the destination key is in use: %w", objects.ErrConflict)
		} else if !errors.Is(err, objects.ErrNotFound) {
			return err
		}
		if entry.Metadata, err = readMetadata(ctx, tx, source); err != nil {
			return err
		}
		if err := retainRevision(ctx, tx, &entry); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ordos_resource_objects SET key = ?, revision=revision+1 WHERE namespace = ? AND key = ?", destination.Key, source.Namespace, source.Key); err != nil {
			return err
		}
		entry.Key = destination.Key
		entry.Revision++
		return s.audit(ctx, tx, journal{operation: "rename", address: destination, entry: &entry, from: source.Key})
	})
	if err != nil {
		return objects.Object{}, err
	}
	return entry.Object, nil
}
