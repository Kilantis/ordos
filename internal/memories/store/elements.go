package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/memories"
)

type elementsCursor struct {
	UpdatedAt string `json:"updatedAt"`
	Scope     string `json:"scope"`
}

// Elements lists the elements of one type holding active memories, ordered by
// the time their latest memory changed, then by scope. Element scopes are
// stored as element/TYPE/ID; a type holds only lowercase letters, digits and
// hyphens, so the scopes of one type lie between "element/TYPE/" and
// "element/TYPE0", the character after "/", which keeps the scope index usable.
func (s *Store) Elements(ctx context.Context, q memories.ElementsQuery) (corpus.Page[memories.ElementActivity], error) {
	var page corpus.Page[memories.ElementActivity]
	if !corpus.ValidElementType(q.Type) {
		return page, fmt.Errorf("type: %w", corpus.ErrInvalid)
	}
	if _, err := pageParams(q.Limit, s.limits.Load().PageItems, ""); err != nil {
		return page, err
	}
	prefix := "element/" + q.Type + "/"
	args := []any{prefix, "element/" + q.Type + "0"}
	having := ""
	if !q.UpdatedAfter.IsZero() {
		having = " HAVING max(updated_at)>?"
		args = append(args, q.UpdatedAfter.UTC().Format(timestampFormat))
	}
	if q.Cursor != "" {
		var cursor elementsCursor
		if err := json.Unmarshal([]byte(q.Cursor), &cursor); err != nil || cursor.Scope == "" {
			return page, fmt.Errorf("cursor: %w", corpus.ErrInvalid)
		}
		if _, err := time.Parse(timestampFormat, cursor.UpdatedAt); err != nil {
			return page, fmt.Errorf("cursor: %w", corpus.ErrInvalid)
		}
		if having == "" {
			having = " HAVING 1"
		}
		having += " AND (max(updated_at)>? OR (max(updated_at)=? AND scope>?))"
		args = append(args, cursor.UpdatedAt, cursor.UpdatedAt, cursor.Scope)
	}
	args = append(args, q.Limit+1)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT scope,count(*),max(updated_at) FROM "+s.table+
			" WHERE state='active' AND scope>=? AND scope<? GROUP BY scope"+having+
			" ORDER BY max(updated_at),scope LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Items) == q.Limit {
				last := page.Items[len(page.Items)-1]
				encoded, err := json.Marshal(elementsCursor{UpdatedAt: last.UpdatedAt.UTC().Format(timestampFormat), Scope: last.Scope.String()})
				if err != nil {
					return err
				}
				page.Next = string(encoded)
				break
			}
			var scope, updated string
			var item memories.ElementActivity
			if err := rows.Scan(&scope, &item.Memories, &updated); err != nil {
				return err
			}
			if item.Scope, err = corpus.ParseScope(scope); err != nil {
				return fmt.Errorf("stored scope %q: %w", scope, err)
			}
			if item.UpdatedAt, err = time.Parse(timestampFormat, updated); err != nil {
				return fmt.Errorf("stored update time of %q: %w", scope, err)
			}
			page.Items = append(page.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return corpus.Page[memories.ElementActivity]{}, err
	}
	return page, nil
}
