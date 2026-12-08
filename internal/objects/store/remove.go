package store

import (
	"context"
	"database/sql"

	"code.kilantis.com/ordos/internal/objects"
)

// RemoveNamespace removes a collection's catalog entries, including snapshots.
// It is an administrative operation, not part of the worker objects interface.
// Blob retention is independent: another collection or reader may still use them.
func (s *Store) RemoveNamespace(ctx context.Context, namespace string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error { return s.RemoveNamespaceTx(ctx, tx, namespace) })
}

func (s *Store) RemoveNamespaceTx(ctx context.Context, tx *sql.Tx, namespace string) error {
	if _, err := objects.Key(namespace); err != nil {
		return err
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_objects WHERE namespace=?", namespace); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_namespaces WHERE name=?", namespace)
	return err
}
