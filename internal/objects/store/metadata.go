package store

import (
	"context"
	"database/sql"
	"maps"

	"code.kilantis.com/ordos/internal/objects"
)

// Labels belong to catalogue keys and are queried in SQL.

// readMetadata returns the labels catalogued for one address, nil when it has
// none. The caller has already established that the object exists.
func readMetadata(ctx context.Context, tx *sql.Tx, address objects.Address) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name, value FROM ordos_resource_object_metadata WHERE namespace = ? AND key = ? ORDER BY name", address.Namespace, address.Key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var metadata map[string]string
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		if metadata == nil {
			metadata = map[string]string{}
		}
		metadata[name] = value
	}
	return metadata, rows.Err()
}

// writeMetadata replaces an address's labels with exactly the set given.
func writeMetadata(ctx context.Context, tx *sql.Tx, address objects.Address, metadata map[string]string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_object_metadata WHERE namespace = ? AND key = ?", address.Namespace, address.Key); err != nil {
		return err
	}
	for name, value := range metadata {
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_object_metadata(namespace, key, name, value) VALUES (?, ?, ?, ?)", address.Namespace, address.Key, name, value); err != nil {
			return err
		}
	}
	return nil
}

// Metadata reads one object's labels. The returned Object is the catalogue row
// with its Metadata filled, so a caller reads the version it labelled in the same
// answer.
func (s *Store) Metadata(ctx context.Context, address objects.Address) (objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	var entry record
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if entry, err = lookup(ctx, tx, address); err != nil {
			return err
		}
		if entry.Metadata, err = readMetadata(ctx, tx, address); err != nil {
			return err
		}
		return s.audit(ctx, tx, journal{operation: "head", address: address, entry: &entry})
	})
	return entry.Object, err
}

// SetMetadata replaces labels; PatchMetadata merges values and removes nil entries.
// Both validate the resulting set inside the transaction and preserve the content ETag.
func (s *Store) SetMetadata(ctx context.Context, address objects.Address, metadata map[string]string, limits objects.MetadataLimits, condition objects.Condition) (objects.Object, error) {
	return s.changeMetadata(ctx, address, limits, condition, func(map[string]string) map[string]string {
		return maps.Clone(metadata)
	})
}

func (s *Store) PatchMetadata(ctx context.Context, address objects.Address, changes map[string]*string, limits objects.MetadataLimits, condition objects.Condition) (objects.Object, error) {
	return s.changeMetadata(ctx, address, limits, condition, func(current map[string]string) map[string]string {
		next := maps.Clone(current)
		if next == nil {
			next = map[string]string{}
		}
		for name, value := range changes {
			if value == nil {
				delete(next, name)
				continue
			}
			next[name] = *value
		}
		return next
	})
}

// changeMetadata updates labels only in a writable namespace.
func (s *Store) changeMetadata(ctx context.Context, address objects.Address, limits objects.MetadataLimits, condition objects.Condition, change func(map[string]string) map[string]string) (objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	if err := condition.Validate(); err != nil {
		return objects.Object{}, err
	}
	var entry record
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, address.Namespace); err != nil {
			return err
		}
		var err error
		if entry, err = lookup(ctx, tx, address); err != nil {
			return err
		}
		if !condition.Force && condition.ETag != "" && condition.ETag != entry.ETag {
			return objects.ErrConflict
		}
		current, err := readMetadata(ctx, tx, address)
		if err != nil {
			return err
		}
		previous := entry
		previous.Metadata = current
		entry.Metadata = change(current)
		if len(entry.Metadata) == 0 {
			entry.Metadata = nil
		}
		if err := objects.ValidateMetadata(entry.Metadata, limits); err != nil {
			return err
		}
		if maps.Equal(current, entry.Metadata) {
			return nil
		}
		entry.Revision++
		if _, err := tx.ExecContext(ctx, "UPDATE ordos_resource_objects SET revision=? WHERE namespace=? AND key=?", entry.Revision, address.Namespace, address.Key); err != nil {
			return err
		}
		if err := writeMetadata(ctx, tx, address, entry.Metadata); err != nil {
			return err
		}
		return s.audit(ctx, tx, journal{operation: "metadata", address: address, entry: &entry, previous: &previous})
	})
	if err != nil {
		return objects.Object{}, err
	}
	return entry.Object, nil
}
