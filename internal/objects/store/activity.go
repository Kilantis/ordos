package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/objects"
)

// WithActor attributes operations to a server-resolved worker attempt.
func (s *Store) WithActor(runID, jobRunID string) *Store {
	copy := *s
	copy.runID, copy.jobRunID = runID, jobRunID
	return &copy
}

func (s *Store) WithGroup(group objects.TransferGroup) *Store {
	copy := *s
	copy.group = group
	return &copy
}

// journal describes one operation for a run's object journal: what happened,
// at which address, the state the operation produced, the state it replaced,
// and, for a rename, the key the object arrived from.
type journal struct {
	operation string
	address   objects.Address
	entry     *record
	previous  *record
	from      string
}

func (s *Store) audit(ctx context.Context, tx *sql.Tx, item journal) error {
	// Content operations preserve labels; capture them in the same transaction.
	// Metadata writes supply their distinct before and after sets themselves.
	if item.operation != "metadata" && (item.entry != nil || item.previous != nil) {
		metadata, err := readMetadata(ctx, tx, item.address)
		if err != nil {
			return err
		}
		if item.entry != nil {
			item.entry.Metadata = metadata
		}
		if item.previous != nil {
			item.previous.Metadata = metadata
		}
	}
	for _, entry := range []*record{item.previous, item.entry} {
		if err := retainRevision(ctx, tx, entry); err != nil {
			return err
		}
	}
	if s.runID == "" || s.jobRunID == "" {
		return nil
	}
	var id string
	var revision, beforeRevision int64
	if item.previous != nil {
		id, beforeRevision = item.previous.ID, item.previous.Revision
	}
	if item.entry != nil {
		id, revision = item.entry.ID, item.entry.Revision
		if item.operation == "rename" {
			beforeRevision = revision - 1
		}
	}
	etag, before, blob, beforeBlob, snapshot, beforeSnapshot := "", "", "", "", "", ""
	if item.entry != nil {
		etag = item.entry.ETag
	}
	if item.previous != nil {
		before, beforeBlob = item.previous.ETag, item.previous.blob
		encoded, err := json.Marshal(item.previous.Object)
		if err != nil {
			return err
		}
		beforeSnapshot = string(encoded)
	}
	observed := item.entry
	if item.operation == "delete" {
		observed = item.previous
	}
	if observed != nil {
		encoded, err := json.Marshal(observed.Object)
		if err != nil {
			return err
		}
		snapshot, blob = string(encoded), observed.blob
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ordos_resource_operations(run_id,job_run_id,operation,namespace,key,before_key,etag,before_etag,at,object,blob,before_blob,before_object,group_id,group_operation,group_root,object_id,revision,before_revision) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.runID, s.jobRunID, item.operation, item.address.Namespace, item.address.Key, item.from, etag, before,
		time.Now().UTC().Format(time.RFC3339Nano), snapshot, blob, beforeBlob, beforeSnapshot, s.group.ID, s.group.Operation, s.group.Root, id, revision, beforeRevision)
	return err
}

func (s *Store) Activity(ctx context.Context, filter objects.ActivityFilter) (objects.ActivityPage, error) {
	page := objects.ActivityPage{Items: []objects.Operation{}}
	if filter.RunID == "" || filter.Limit < 1 || filter.Limit > 1000 || filter.Before < 0 {
		return page, fmt.Errorf("run and limit 1–1000 required: %w", objects.ErrInvalid)
	}
	query := `SELECT id,run_id,job_run_id,operation,namespace,key,before_key,etag,before_etag,at,group_id,group_operation,group_root,object_id,revision,before_revision FROM ordos_resource_operations WHERE run_id=?`
	args := []any{filter.RunID}
	for _, field := range []struct{ name, value string }{{"object_id", filter.ObjectID}, {"job_run_id", filter.JobRunID}, {"group_id", filter.GroupID}, {"operation", filter.Operation}, {"namespace", filter.Namespace}, {"key", filter.Key}} {
		if field.value != "" {
			query += " AND " + field.name + "=?"
			args = append(args, field.value)
		}
	}
	if filter.JobRunIDs != nil {
		if len(filter.JobRunIDs) == 0 {
			return page, nil
		}
		query += " AND job_run_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(filter.JobRunIDs)), ",") + ")"
		for _, id := range filter.JobRunIDs {
			args = append(args, id)
		}
	}
	switch filter.Scope {
	case "":
	case objects.Project:
		query += " AND namespace='project'"
	case objects.Element:
		query += " AND namespace GLOB 'element/*'"
	case objects.Run:
		query += " AND namespace GLOB 'run/*/storage'"
	case objects.Input:
		query += " AND (namespace GLOB 'input/*' OR namespace GLOB 'run/*/input' OR namespace GLOB 'run/*/input/*')"
	case objects.Output:
		query += " AND namespace GLOB 'output/*'"
	case objects.Assets:
		query += " AND (namespace='assets' OR namespace GLOB 'run/*/assets')"
	case objects.Workflow:
		query += " AND (namespace GLOB 'workflow/*/storage' OR namespace GLOB 'version/*/assets')"
	default:
		return page, objects.ErrInvalid
	}
	if filter.Direction != "" && filter.Direction != "read" && filter.Direction != "write" {
		return page, objects.ErrInvalid
	}
	if filter.Direction == "read" {
		query += " AND operation IN ('read','head','list')"
	}
	if filter.Direction == "write" {
		query += " AND operation IN ('write','delete','rename','metadata')"
	}
	if filter.Text != "" {
		query += " AND instr(lower(key),lower(?))>0"
		args = append(args, filter.Text)
	}
	if filter.Prefix != "" {
		query += " AND key>=? AND key<?"
		args = append(args, filter.Prefix, prefixEnd(filter.Prefix))
	}
	if filter.Grouped && filter.GroupID == "" {
		query = "WITH filtered AS (" + query + `),
            grouped AS (
                SELECT MAX(id) AS id, COUNT(*) AS operation_count FROM filtered
                GROUP BY group_id, CASE WHEN group_id='' THEN id ELSE 0 END
            )
            SELECT filtered.*, grouped.operation_count FROM grouped
            JOIN filtered USING (id) WHERE 1=1`
	} else {
		query = "SELECT activity.*, 1 FROM (" + query + ") activity WHERE 1=1"
	}
	if filter.Before > 0 {
		query += " AND id<?"
		args = append(args, filter.Before)
	}
	args = append(args, filter.Limit+1)
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query+" ORDER BY id DESC LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item objects.Operation
			var at string
			if err := rows.Scan(&item.ID, &item.RunID, &item.JobRunID, &item.Operation, &item.Namespace, &item.Key, &item.BeforeKey, &item.ETag, &item.BeforeETag, &at, &item.GroupID, &item.GroupOperation, &item.GroupRoot, &item.ObjectID, &item.Revision, &item.BeforeRevision, &item.GroupCount); err != nil {
				return err
			}
			if len(page.Items) == filter.Limit {
				page.Next = page.Items[len(page.Items)-1].ID
				break
			}
			item.At, err = time.Parse(time.RFC3339Nano, at)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, item)
		}
		return rows.Err()
	})
	return page, err
}

// ForgetActivity removes a run’s object journal. Unreferenced blobs become
// eligible for cleanup; current objects and the run itself remain unchanged.
func (s *Store) ForgetActivity(ctx context.Context, runID string) error {
	if runID == "" {
		return fmt.Errorf("run ID is required: %w", objects.ErrInvalid)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_operations WHERE run_id=?", runID)
		return err
	})
}
