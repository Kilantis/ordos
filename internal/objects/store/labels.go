package store

import (
	"context"
	"database/sql"
	"maps"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/objects"
)

// readLabels returns the labels of a stored object, nil when it has none.
func readLabels(ctx context.Context, tx *sql.Tx, entry objects.Object) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name, value FROM ordos_resource_labels WHERE namespace = ? AND key = ?", entry.Namespace, entry.Key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var labels map[string]string
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		if labels == nil {
			labels = map[string]string{}
		}
		labels[name] = value
	}
	return labels, rows.Err()
}

func writeLabels(ctx context.Context, tx *sql.Tx, entry objects.Object, labels map[string]string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_labels WHERE namespace = ? AND key = ?", entry.Namespace, entry.Key); err != nil {
		return err
	}
	for name, value := range labels {
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_labels(namespace, key, name, value) VALUES (?, ?, ?, ?)", entry.Namespace, entry.Key, name, value); err != nil {
			return err
		}
	}
	return nil
}

// cite fills an entry's labels, which its recorded revision includes.
func cite(ctx context.Context, tx *sql.Tx, entry *record) (err error) {
	if entry != nil {
		entry.Labels, err = readLabels(ctx, tx, entry.Object)
	}
	return err
}

// LabelChange computes an object's labels from its current ones.
type LabelChange func(current map[string]string) map[string]string

// ReplaceLabels sets the complete set of labels.
func ReplaceLabels(labels map[string]string) LabelChange {
	return func(map[string]string) map[string]string { return maps.Clone(labels) }
}

// MergeLabels sets the named labels and drops those whose value is nil.
func MergeLabels(changes map[string]*string) LabelChange {
	return func(current map[string]string) map[string]string {
		next := map[string]string{}
		maps.Copy(next, current)
		for name, value := range changes {
			if value == nil {
				delete(next, name)
				continue
			}
			next[name] = *value
		}
		return next
	}
}

// SetLabels changes an object's labels, whose names and values may take up to
// maxBytes. Its content and its ETag stay. An element's job labels its own
// version of a global file.
func (s *Store) SetLabels(ctx context.Context, address objects.Address, change LabelChange, maxBytes int, condition objects.Condition) (objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	var labelled objects.Object
	err := s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.changeable(ctx, tx, address, condition)
		if err != nil {
			return err
		}
		current := found.visible()
		if current == nil || current.Kind == objects.Hidden {
			return objects.ErrNotFound
		}
		if err := cite(ctx, tx, current); err != nil {
			return err
		}
		next := *current
		next.Labels = change(current.Labels)
		if len(next.Labels) == 0 {
			next.Labels = nil
		}
		if err := objects.CheckLabels(next.Labels, maxBytes); err != nil {
			return err
		}
		if maps.Equal(current.Labels, next.Labels) {
			labelled = current.Object
			return s.record(ctx, tx, activity.Label, address, current, current)
		}
		if found.own == nil {
			next.Namespace, next.Element, next.Base = address.Namespace, objects.LayerElement(address.Namespace), found.globalETag()
		}
		if next, err = save(ctx, tx, found.own, next); err != nil {
			return err
		}
		if err := writeLabels(ctx, tx, next.Object, next.Labels); err != nil {
			return err
		}
		labelled = next.Object
		return s.record(ctx, tx, activity.Label, address, &next, current)
	})
	return labelled, err
}
