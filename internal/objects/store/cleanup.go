package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/objects"
)

// CollectUnused visits bounded pages of blobs, incomplete uploads and previous
// deletion claims. Upload/read leases and catalog references prevent deletion.
func (s *Store) CollectUnused(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("cleanup limit must be 1–1000: %w", objects.ErrInvalid)
	}
	if _, err := s.CollectUnusedRevisions(ctx, limit); err != nil {
		return 0, err
	}
	var source int
	var after string
	if err := s.database.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT source,after_key FROM ordos_resource_cleanup WHERE id=1").Scan(&source, &after)
	}); err != nil {
		return 0, err
	}
	removed, examined := 0, 0
	var failures []error
	for pages := 0; pages < 3 && examined < limit; pages++ {
		var keys []string
		var next string
		var err error
		switch source {
		case 0:
			keys, next, err = s.files.ListPage(ctx, "resources/blob", after, limit-examined)
		case 1:
			keys, next, err = s.files.IncompleteUploadsPage(ctx, "resources/blob", after, limit-examined)
		case 2:
			err = s.database.Read(ctx, func(tx *sql.Tx) error {
				rows, err := tx.QueryContext(ctx, "SELECT blob FROM ordos_resource_deletions WHERE blob>? ORDER BY blob LIMIT ?", after, limit-examined)
				if err != nil {
					return err
				}
				defer rows.Close()
				for rows.Next() {
					var key string
					if err := rows.Scan(&key); err != nil {
						return err
					}
					keys = append(keys, key)
				}
				return rows.Err()
			})
			if len(keys) == limit-examined {
				next = keys[len(keys)-1]
			}
		}
		if err != nil {
			return removed, err
		}
		for _, blob := range keys {
			examined++
			claimed := false
			err := s.database.Write(ctx, func(tx *sql.Tx) error {
				var protected bool
				parent := blob[:strings.LastIndexByte(blob, '/')+1]
				now := time.Now().UnixNano()
				// Catalog entries, leases and recorded blob references protect blobs.
				// Chunks inherit protection from their manifests.
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ordos_resource_objects WHERE blob=?)
OR EXISTS(SELECT 1 FROM ordos_resource_pins p JOIN ordos_resource_leases l ON l.id=p.lease_id WHERE p.key IN (?,?) AND l.expires>?)
OR EXISTS(SELECT 1 FROM ordos_resource_object_revisions WHERE blob=?)
OR EXISTS(SELECT 1 FROM ordos_resource_operations WHERE blob=? OR before_blob=?)
OR EXISTS(SELECT 1 FROM ordos_resource_chunks c WHERE c.chunk=? AND (
    EXISTS(SELECT 1 FROM ordos_resource_objects WHERE blob=c.manifest)
    OR EXISTS(SELECT 1 FROM ordos_resource_object_revisions WHERE blob=c.manifest)
    OR EXISTS(SELECT 1 FROM ordos_resource_pins p JOIN ordos_resource_leases l ON l.id=p.lease_id WHERE p.key IN (c.manifest,?) AND l.expires>?)
    OR EXISTS(SELECT 1 FROM ordos_resource_operations WHERE blob=c.manifest OR before_blob=c.manifest)
))`,
					blob, blob, parent, now, blob, blob, blob, blob, blobPrefix, now).Scan(&protected); err != nil {
					return err
				}
				if protected {
					return nil
				}
				_, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_deletions(blob) VALUES (?) ON CONFLICT DO NOTHING", blob)
				claimed = err == nil
				return err
			})
			if err != nil {
				return removed, err
			}
			if !claimed {
				continue
			}
			if err := s.files.RemoveIncompleteUploads(ctx, blob); err != nil {
				failures = append(failures, err)
				continue
			}
			if err := s.files.Delete(ctx, blob); err != nil {
				failures = append(failures, err)
				continue
			}
			if err := s.database.Write(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_chunks WHERE manifest=?", blob); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_deletions WHERE blob=?", blob)
				return err
			}); err != nil {
				return removed, err
			}
			removed++
		}
		after = next
		if next == "" {
			source = (source + 1) % 3
		}
		if err := s.database.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "UPDATE ordos_resource_cleanup SET source=?,after_key=? WHERE id=1", source, after)
			return err
		}); err != nil {
			return removed, err
		}
		if next != "" {
			break
		}
	}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_leases WHERE id IN (SELECT id FROM ordos_resource_leases WHERE expires<=? ORDER BY expires LIMIT ?)", time.Now().UnixNano(), limit)
		return err
	})
	return removed, errors.Join(append(failures, err)...)
}
