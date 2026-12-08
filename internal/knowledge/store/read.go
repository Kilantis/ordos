package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func (s *Store) Get(ctx context.Context, id string) (knowledge.Entry, error) {
	if err := checkID(id); err != nil {
		return knowledge.Entry{}, err
	}
	var d knowledge.Entry
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = s.get(ctx, tx, id)
		return err
	})
	return d, err
}

func (s *Store) Lookup(ctx context.Context, id knowledge.Identity) (knowledge.Entry, error) {
	if err := id.Validate(); err != nil {
		return knowledge.Entry{}, err
	}
	var d knowledge.Entry
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+s.table+" WHERE scope=? AND key=?", id.Scope.String(), id.Key))
		return err
	})
	return d, err
}

func (s *Store) Content(ctx context.Context, id string) (knowledge.Content, error) {
	if err := checkID(id); err != nil {
		return knowledge.Content{}, err
	}
	var content knowledge.Content
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		content.Entry, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+",text FROM "+s.table+" WHERE id=?", id), &content.Text)
		return err
	})
	return content, err
}

func pageParams(limit, max int, cursor string) (int64, error) {
	if limit < 1 || limit > max {
		return 0, fmt.Errorf("limit must be 1 to %d: %w", max, corpus.ErrInvalid)
	}
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("cursor: %w", corpus.ErrInvalid)
	}
	return n, nil
}

// selected is used in WHERE, before ranking or pagination.
func selected(filter corpus.Filter) (string, []any, error) {
	// Stay below SQLite's expression-depth and bound-parameter limits.
	const maxSelectors, maxKeys = 256, 8192
	if len(filter) > maxSelectors {
		return "", nil, fmt.Errorf("filter exceeds %d selectors: %w", maxSelectors, corpus.ErrInvalid)
	}
	keys := 0
	for _, selector := range filter {
		if len(selector.Keys) > maxKeys-keys {
			return "", nil, fmt.Errorf("filter exceeds %d keys: %w", maxKeys, corpus.ErrInvalid)
		}
		keys += len(selector.Keys)
	}
	if err := filter.Validate(); err != nil {
		return "", nil, err
	}
	var clauses []string
	var args []any
	for _, f := range filter {
		if f.Keys != nil && len(f.Keys) == 0 {
			continue
		}
		clause := "(1"
		if !f.AllScopes {
			clause += " AND d.scope=?"
			args = append(args, f.Scope.String())
		}
		if f.Keys != nil {
			clause += " AND d.key IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.Keys)), ",") + ")"
			for _, key := range f.Keys {
				args = append(args, key)
			}
		}
		clauses = append(clauses, clause+")")
	}
	if len(clauses) == 0 {
		return "0", nil, nil
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args, nil
}

type knowledgeListCursor struct{ Sort, Order, Value, ID string }

func listOrder(sort, order string) (column, direction, comparison string, err error) {
	direction, comparison = "ASC", ">"
	if order == "desc" {
		direction, comparison = "DESC", "<"
	} else if order != "" && order != "asc" {
		return "", "", "", fmt.Errorf("order: %w", corpus.ErrInvalid)
	}
	switch sort {
	case "":
		if order != "" {
			return "", "", "", fmt.Errorf("order requires sort: %w", corpus.ErrInvalid)
		}
		column = "d.seq"
	case "title":
		column = "d.title COLLATE NOCASE"
	case "updated":
		column = "d.updated_at"
	default:
		return "", "", "", fmt.Errorf("sort: %w", corpus.ErrInvalid)
	}
	return
}

func (s *Store) List(ctx context.Context, q knowledge.ListQuery) (corpus.Page[knowledge.ListItem], error) {
	var page corpus.Page[knowledge.ListItem]
	if _, err := pageParams(q.Limit, s.limits.Load().PageItems, ""); err != nil {
		return page, err
	}
	column, direction, comparison, err := listOrder(q.Sort, q.Order)
	if err != nil {
		return page, err
	}
	var cursor knowledgeListCursor
	var after int64
	if q.Sort == "" {
		after, err = pageParams(q.Limit, s.limits.Load().PageItems, q.Cursor)
	} else if q.Cursor != "" {
		err = json.Unmarshal([]byte(q.Cursor), &cursor)
		if err != nil || cursor.Sort != q.Sort || cursor.Order != q.Order || checkID(cursor.ID) != nil {
			return page, fmt.Errorf("cursor: %w", corpus.ErrInvalid)
		}
	}
	if err != nil {
		return page, err
	}
	states := q.States
	if len(states) == 0 {
		states = []corpus.State{corpus.Active}
	}
	where, args, err := selected(q.Filter)
	if err != nil {
		return page, err
	}
	where, args, err = narrow(where, args, q.Sources, q.Languages, *s.limits.Load())
	if err != nil {
		return page, err
	}
	unique := make([]corpus.State, 0, 3)
	for _, state := range states {
		if state != corpus.Active && state != corpus.Excluded && state != corpus.Deleted {
			return page, fmt.Errorf("state: %w", corpus.ErrInvalid)
		}
		if !slices.Contains(unique, state) {
			unique = append(unique, state)
			args = append(args, state)
		}
	}
	states = unique
	where += " AND d.state IN (" + strings.TrimSuffix(strings.Repeat("?,", len(states)), ",") + ")"
	if q.IndexState != "" {
		if !slices.Contains([]string{"pending", "ready", "failed", "excluded", "deleted"}, q.IndexState) {
			return page, fmt.Errorf("indexState: %w", corpus.ErrInvalid)
		}
		where += " AND CASE WHEN d.state<>'active' THEN d.state ELSE t.state END=?"
		args = append(args, q.IndexState)
	}
	if q.Sort == "" {
		where += " AND d.seq>?"
		args = append(args, after)
	} else if cursor.ID != "" {
		where += " AND (" + column + comparison + "? OR (" + column + "=? AND d.id" + comparison + "?))"
		args = append(args, cursor.Value, cursor.Value, cursor.ID)
	}
	args = append(args, q.Limit+1)
	order := column + " " + direction
	if q.Sort != "" {
		order += ", d.id " + direction
	}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT d."+strings.ReplaceAll(columns, ",", ",d.")+",d.seq,CASE WHEN d.state<>'active' THEN d.state ELSE t.state END,t.indexed_revision,t.error,t.attempts,t.next_attempt FROM "+s.table+" d JOIN "+s.targets+" t ON t.entry=d.id WHERE "+where+" ORDER BY "+order+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				if q.Sort == "" {
					page.Next = strconv.FormatInt(last, 10)
				} else {
					previous := page.Items[len(page.Items)-1]
					value := previous.Title
					if q.Sort == "updated" {
						value = previous.UpdatedAt.UTC().Format(timestampFormat)
					}
					encoded, err := json.Marshal(knowledgeListCursor{Sort: q.Sort, Order: q.Order, Value: value, ID: previous.ID})
					if err != nil {
						return err
					}
					page.Next = string(encoded)
				}
				break
			}
			var index corpus.IndexStatus
			var next int64
			d, err := scan(rows, &last, &index.State, &index.IndexedRevision, &index.Error, &index.Attempts, &next)
			if err != nil {
				return err
			}
			if next != 0 {
				at := time.UnixMilli(next).UTC()
				index.NextAttempt = &at
			}
			page.Items = append(page.Items, knowledge.ListItem{Entry: d, Index: index})
		}
		return rows.Err()
	})
	if err != nil {
		return corpus.Page[knowledge.ListItem]{}, err
	}
	return page, nil
}

func (s *Store) Journal(ctx context.Context, q knowledge.JournalQuery) (corpus.Page[knowledge.Mutation], error) {
	var page corpus.Page[knowledge.Mutation]
	before, err := pageParams(q.Limit, s.limits.Load().PageItems, q.Cursor)
	if err != nil {
		return page, err
	}
	where := "1"
	var args []any
	if q.Entry != "" {
		if err := checkID(q.Entry); err != nil {
			// An unknown knowledge entry filter selects nothing, like any other collection filter.
			return page, nil
		}
		where += " AND entry=?"
		args = append(args, q.Entry)
	}
	if before > 0 {
		where += " AND seq<?"
		args = append(args, before)
	}
	args = append(args, q.Limit+1)
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT seq,entry,scope,key,revision,action,actor,at FROM "+s.journal+" WHERE "+where+" ORDER BY seq DESC LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				page.Next = strconv.FormatInt(last, 10)
				break
			}
			var m knowledge.Mutation
			var scope, at string
			if err := rows.Scan(&last, &m.Entry, &scope, &m.Identity.Key, &m.Revision, &m.Action, &m.Actor, &at); err != nil {
				return err
			}
			if m.Identity.Scope, err = corpus.ParseScope(scope); err != nil {
				return fmt.Errorf("decode stored knowledge entry scope: %v", err)
			}
			if m.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
				return err
			}
			page.Items = append(page.Items, m)
		}
		return rows.Err()
	})
	if err != nil {
		return corpus.Page[knowledge.Mutation]{}, err
	}
	return page, nil
}

func narrow(where string, args []any, sources, languages []string, limits corpus.Limits) (string, []any, error) {
	var err error
	languages, err = corpus.NormalizeLanguageFilters(languages)
	if err != nil {
		return "", nil, err
	}
	for _, field := range []struct {
		name, column string
		values       []string
		max          int
	}{{"sources", "source_name", sources, limits.SourceNameChars}, {"languages", "language", languages, 64}} {
		if len(field.values) > 256 {
			return "", nil, &corpus.ValidationError{Field: field.name, Problem: "must contain at most 256 values"}
		}
		if len(field.values) == 0 {
			continue
		}
		where += " AND d." + field.column + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(field.values)), ",") + ")"
		for _, value := range field.values {
			if err := corpus.TextLimit(field.name, value, field.max); err != nil {
				return "", nil, err
			}
			if value == "" {
				return "", nil, &corpus.ValidationError{Field: field.name, Problem: "must not contain empty values"}
			}
			args = append(args, value)
		}
	}
	return where, args, nil
}
