package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
)

// Layer sums up what one element's layer holds.
type Layer struct {
	// Element is the element, as type/id.
	Element string
	// Memories counts the element's own entries, Hidden the global entries it
	// no longer sees, and Stale those whose global entry has changed since.
	Memories  int64
	Hidden    int64
	Stale     int64
	UpdatedAt time.Time
}

type LayerQuery struct {
	ElementType   string
	ElementState  string
	UpdatedAfter  time.Time
	UpdatedBefore time.Time
	Order         Order
	Limit         int
	Cursor        string
}

// Layers lists the elements that have a layer.
func (s *Store) Layers(ctx context.Context, query LayerQuery) (corpus.Page[Layer], error) {
	page := corpus.Page[Layer]{Items: []Layer{}}
	if query.Limit < 1 {
		return page, &corpus.ValidationError{Field: "pageSize", Problem: "must be positive"}
	}
	where, err := s.viewed(View{Collection: corpus.Memory, Layers: true, ElementType: query.ElementType, ElementState: query.ElementState})
	if err != nil {
		return page, err
	}
	where.add("d.state<>'deleted'")
	having := condition{}
	if !query.UpdatedAfter.IsZero() {
		having.add("updated>?", timestamp(query.UpdatedAfter))
	}
	if !query.UpdatedBefore.IsZero() {
		having.add("updated<?", timestamp(query.UpdatedBefore))
	}
	order := "element"
	if query.Order == ByUpdated {
		order = "updated DESC,element DESC"
	}
	if query.Cursor != "" {
		var after position
		if err := json.Unmarshal([]byte(query.Cursor), &after); err != nil {
			return page, &corpus.ValidationError{Field: "pageToken", Problem: "is not a page of this list"}
		}
		if query.Order == ByUpdated {
			having.add("(updated,element)<(?,?)", after.Value, after.ID)
		} else {
			having.add("element>?", after.ID)
		}
	}
	having.add("1")
	args := append(append(where.args, having.args...), query.Limit+1)
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT d.element AS element,sum(d.state<>'hidden'),sum(d.state='hidden'),sum("+stale+"),max(d.updated_at) AS updated"+
			" FROM "+table+" d WHERE "+where.sql()+" GROUP BY 1 HAVING "+having.sql()+" ORDER BY "+order+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Items) == query.Limit {
				last := page.Items[query.Limit-1]
				encoded, err := json.Marshal(position{Value: timestamp(last.UpdatedAt), ID: last.Element})
				if err != nil {
					return err
				}
				page.Next = string(encoded)
				break
			}
			var layer Layer
			var updated string
			if err := rows.Scan(&layer.Element, &layer.Memories, &layer.Hidden, &layer.Stale, &updated); err != nil {
				return err
			}
			if layer.UpdatedAt, err = parseTime(updated); err != nil {
				return err
			}
			page.Items = append(page.Items, layer)
		}
		return rows.Err()
	})
	return page, err
}
