// Package layers lists the elements that changed memory or files for
// themselves.
package layers

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// Layer sums up what one element's layer holds.
type Layer struct {
	// Element is the element, as type/id.
	Element string
	// Memories and Files count what the element created or changed, Hidden the
	// global entries and files it no longer sees, and Stale those whose global
	// version has changed since.
	Memories  int64
	Files     int64
	Hidden    int64
	Stale     int64
	UpdatedAt time.Time
}

type Query struct {
	// Prefix sums up only the memories and files whose key starts with it.
	Prefix string
	// ElementType keeps the elements of one type. Empty keeps every type but
	// the one of trials.
	ElementType   string
	ElementState  string
	UpdatedAfter  time.Time
	UpdatedBefore time.Time
	Order         corpusstore.Order
	Limit         int
	Cursor        string
}

type Store struct {
	db *db.Database
	// elementState is the SQL condition that an element's status is the bound
	// value, for an element column expression.
	elementState func(element string) string
}

func New(database *db.Database, elementState func(element string) string) *Store {
	return &Store{db: database, elementState: elementState}
}

// position is where a page ended.
type position struct {
	Updated string `json:"u"`
	Element string `json:"e"`
}

const timestampFormat = "2006-01-02T15:04:05.000000000Z"

func (s *Store) List(ctx context.Context, query Query) (corpus.Page[Layer], error) {
	page := corpus.Page[Layer]{Items: []Layer{}}
	if query.Limit < 1 {
		return page, &corpus.ValidationError{Field: "pageSize", Problem: "must be positive"}
	}
	where, having := []string{"1"}, []string{"1"}
	var args []any
	if query.ElementType == "" {
		where = append(where, "element NOT GLOB '"+workflow.TrialElementType+"/*'")
	} else {
		if err := corpus.CheckElement(query.ElementType + "/x"); err != nil {
			return page, err
		}
		// '0' follows '/', which ends the type.
		where, args = append(where, "element>=? AND element<?"), append(args, query.ElementType+"/", query.ElementType+"0")
	}
	if query.Prefix != "" {
		where, args = append(where, "substr(key,1,length(?))=?"), append(args, query.Prefix, query.Prefix)
	}
	if query.ElementState != "" {
		where, args = append(where, s.elementState("layer.element")), append(args, query.ElementState)
	}
	if !query.UpdatedAfter.IsZero() {
		having, args = append(having, "updated>?"), append(args, query.UpdatedAfter.UTC().Format(timestampFormat))
	}
	if !query.UpdatedBefore.IsZero() {
		having, args = append(having, "updated<?"), append(args, query.UpdatedBefore.UTC().Format(timestampFormat))
	}
	order := "element"
	if query.Order == corpusstore.ByUpdated {
		order = "updated DESC,element DESC"
	}
	if query.Cursor != "" {
		var after position
		if err := json.Unmarshal([]byte(query.Cursor), &after); err != nil {
			return page, &corpus.ValidationError{Field: "pageToken", Problem: "is not a page of this list"}
		}
		if query.Order == corpusstore.ByUpdated {
			having, args = append(having, "(updated,element)<(?,?)"), append(args, after.Updated, after.Element)
		} else {
			having, args = append(having, "element>?"), append(args, after.Element)
		}
	}
	args = append(args, query.Limit+1)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT element,sum(memories),sum(files),sum(hidden),sum(stale),max(updated_at) AS updated FROM ("+
			corpusstore.LayerRows+" UNION ALL "+objectstore.LayerRows+") AS layer WHERE "+strings.Join(where, " AND ")+
			" GROUP BY element HAVING "+strings.Join(having, " AND ")+" ORDER BY "+order+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var last position
		for rows.Next() {
			if len(page.Items) == query.Limit {
				next, err := json.Marshal(last)
				page.Next = string(next)
				return err
			}
			var layer Layer
			if err := rows.Scan(&layer.Element, &layer.Memories, &layer.Files, &layer.Hidden, &layer.Stale, &last.Updated); err != nil {
				return err
			}
			last.Element = layer.Element
			if layer.UpdatedAt, err = time.Parse(time.RFC3339Nano, last.Updated); err != nil {
				return err
			}
			page.Items = append(page.Items, layer)
		}
		return rows.Err()
	})
	return page, err
}
