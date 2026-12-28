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
	"code.kilantis.com/ordos/internal/corpus/index"
	"code.kilantis.com/ordos/internal/memories"
)

func (s *Store) Get(ctx context.Context, id string) (memories.Memory, error) {
	if err := checkID(id); err != nil {
		return memories.Memory{}, err
	}
	var d memories.Memory
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = s.get(ctx, tx, id)
		return err
	})
	return d, err
}

func (s *Store) Lookup(ctx context.Context, id memories.Identity) (memories.Memory, error) {
	if err := id.Validate(); err != nil {
		return memories.Memory{}, err
	}
	var d memories.Memory
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+s.table+" WHERE scope=? AND key=?", id.Scope.String(), id.Key))
		return err
	})
	return d, err
}

func (s *Store) Content(ctx context.Context, id string) (memories.Content, error) {
	if err := checkID(id); err != nil {
		return memories.Content{}, err
	}
	var content memories.Content
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		content.Memory, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+",text FROM "+s.table+" WHERE id=?", id), &content.Text)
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

type memoryListCursor struct{ Sort, Order, Value, ID string }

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

func (s *Store) List(ctx context.Context, q memories.ListQuery) (corpus.Page[memories.ListItem], error) {
	var page corpus.Page[memories.ListItem]
	if _, err := pageParams(q.Limit, s.limits.Load().PageItems, ""); err != nil {
		return page, err
	}
	column, direction, comparison, err := listOrder(q.Sort, q.Order)
	if err != nil {
		return page, err
	}
	var cursor memoryListCursor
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
	where, args, err := index.Selection(q.Filter)
	if err != nil {
		return page, err
	}
	where, args, err = narrow(where, args, q.Languages)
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
		where += " AND " + index.State + "=?"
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
		rows, err := tx.QueryContext(ctx, "SELECT d."+strings.ReplaceAll(columns, ",", ",d.")+",d.seq,"+index.StatusColumns+" FROM "+s.table+" d"+s.index.Join()+" WHERE "+where+" ORDER BY "+order+" LIMIT ?", args...)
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
					encoded, err := json.Marshal(memoryListCursor{Sort: q.Sort, Order: q.Order, Value: value, ID: previous.ID})
					if err != nil {
						return err
					}
					page.Next = string(encoded)
				}
				break
			}
			var status index.StatusRow
			d, err := scan(rows, append([]any{&last}, status.Fields()...)...)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, memories.ListItem{Memory: d, Index: status.Status()})
		}
		return rows.Err()
	})
	if err != nil {
		return corpus.Page[memories.ListItem]{}, err
	}
	return page, nil
}

func (s *Store) Journal(ctx context.Context, q memories.JournalQuery) (corpus.Page[memories.Mutation], error) {
	var page corpus.Page[memories.Mutation]
	before, err := pageParams(q.Limit, s.limits.Load().PageItems, q.Cursor)
	if err != nil {
		return page, err
	}
	where := "1"
	var args []any
	if q.Memory != "" {
		if err := checkID(q.Memory); err != nil {
			// An unknown memory filter selects nothing, like any other collection filter.
			return page, nil
		}
		where += " AND memory=?"
		args = append(args, q.Memory)
	}
	if before > 0 {
		where += " AND seq<?"
		args = append(args, before)
	}
	args = append(args, q.Limit+1)
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT seq,memory,scope,key,revision,action,actor,at FROM "+s.journal+" WHERE "+where+" ORDER BY seq DESC LIMIT ?", args...)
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
			var m memories.Mutation
			var scope, at string
			if err := rows.Scan(&last, &m.Memory, &scope, &m.Identity.Key, &m.Revision, &m.Action, &m.Actor, &at); err != nil {
				return err
			}
			if m.Identity.Scope, err = corpus.ParseScope(scope); err != nil {
				return fmt.Errorf("decode stored memory scope: %v", err)
			}
			if m.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
				return err
			}
			page.Items = append(page.Items, m)
		}
		return rows.Err()
	})
	if err != nil {
		return corpus.Page[memories.Mutation]{}, err
	}
	return page, nil
}

func narrow(where string, args []any, languages []string) (string, []any, error) {
	languages, err := corpus.NormalizeLanguageFilters(languages)
	if err != nil {
		return "", nil, err
	}
	if len(languages) == 0 {
		return where, args, nil
	}
	where += " AND d.language IN (" + strings.TrimSuffix(strings.Repeat("?,", len(languages)), ",") + ")"
	for _, language := range languages {
		args = append(args, language)
	}
	return where, args, nil
}
