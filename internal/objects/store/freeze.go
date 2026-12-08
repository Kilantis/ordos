package store

import (
	"context"
	"database/sql"

	"code.kilantis.com/ordos/internal/objects"
)

// Freeze closes a collection to further writes, including uploads already in
// flight. Repeated calls succeed so settlement can retry after a failed snapshot.
func (s *Store) Freeze(ctx context.Context, namespace string) error {
	if _, err := objects.Key(namespace); err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_namespaces(name,immutable) VALUES (?,1) ON CONFLICT(name) DO UPDATE SET immutable=1", namespace)
		return err
	})
}
