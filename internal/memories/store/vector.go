package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/memories"
)

func (s *Store) HasVectors(ctx context.Context, q memories.SearchQuery) (bool, error) {
	where, args, err := selected(q.Filter)
	if err != nil {
		return false, err
	}
	where, args, err = narrow(where, args, q.Languages)
	if err != nil {
		return false, err
	}
	var exists bool
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.points+" p JOIN "+s.table+" d ON d.id=p.memory WHERE d.state='active' AND d.input_hash=p.input_hash AND "+where+")", args...).Scan(&exists)
	})
	return exists, err
}

func (s *Store) Materialize(ctx context.Context, q memories.SearchQuery, hits []corpus.Hit) ([]memories.Match, bool, error) {
	if len(hits) == 0 {
		return []memories.Match{}, false, nil
	}
	if len(hits) > 4096 {
		return nil, false, corpus.ErrInvalid
	}
	where, args, err := selected(q.Filter)
	if err != nil {
		return nil, false, err
	}
	where, args, err = narrow(where, args, q.Languages)
	if err != nil {
		return nil, false, err
	}
	args = append([]any{s.limits.Load().SnippetBytes}, args...)
	scores := make(map[uint64]float32, len(hits))
	for _, hit := range hits {
		args = append(args, hit.ID)
		scores[hit.ID] = hit.Score
	}
	query := "SELECT d.id,d.revision,d.scope,d.key,d.title,p.id,p.start,p.section," +
		"substr(CAST(d.text AS BLOB),p.start+1,min(p.end-p.start,?)) FROM " + s.points + " p JOIN " + s.table + " d ON d.id=p.memory" +
		" WHERE d.state='active' AND p.input_hash=d.input_hash AND " + where + " AND p.id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(hits)), ",") + ")"
	byPoint := make(map[uint64]memories.Match, len(hits))
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m memories.Match
			var id uint64
			var scope string
			var excerpt corpus.Excerpt
			if err := rows.Scan(&m.ID, &m.Revision, &scope, &m.Key, &m.Title, &id, &excerpt.Start, &excerpt.Section, &excerpt.Text); err != nil {
				return err
			}
			m.Scope, err = corpus.ParseScope(scope)
			if err != nil {
				return err
			}
			for len(excerpt.Text) > 0 && !utf8.ValidString(excerpt.Text) {
				excerpt.Text = excerpt.Text[:len(excerpt.Text)-1]
			}
			excerpt.End = excerpt.Start + int64(len(excerpt.Text))
			excerpt.Passage = excerpt.Span.Passage()
			m.Score = float64(scores[id])
			m.Excerpts = []corpus.Excerpt{excerpt}
			byPoint[id] = m
		}
		return rows.Err()
	})
	if err != nil {
		return nil, false, err
	}
	matches := []memories.Match{}
	byMemory := map[string]int{}
	for _, hit := range hits {
		m, ok := byPoint[hit.ID]
		if !ok {
			continue
		}
		if position, ok := byMemory[m.ID]; ok {
			current := &matches[position]
			if len(current.Excerpts) < 3 && !slices.ContainsFunc(current.Excerpts, func(ex corpus.Excerpt) bool { return ex.Span == m.Excerpts[0].Span }) {
				current.Excerpts = append(current.Excerpts, m.Excerpts[0])
			}
			current.Score = max(current.Score, m.Score)
		} else {
			byMemory[m.ID] = len(matches)
			matches = append(matches, m)
		}
	}
	return matches, len(byPoint) < len(hits), nil
}

// CurrentMatches validates a combined ranking in one SQLite snapshot. A text
// candidate and a vector candidate may otherwise refer to different revisions.
func (s *Store) CurrentMatches(ctx context.Context, q memories.SearchQuery, matches []memories.Match) ([]memories.Match, error) {
	if len(matches) == 0 {
		return []memories.Match{}, nil
	}
	if len(matches) > 8192 {
		return nil, corpus.ErrInvalid
	}
	where, args, err := selected(q.Filter)
	if err != nil {
		return nil, err
	}
	where, args, err = narrow(where, args, q.Languages)
	if err != nil {
		return nil, err
	}
	for _, m := range matches {
		args = append(args, m.ID)
	}
	revisions := map[string]int64{}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT d.id,d.revision FROM "+s.table+" d WHERE d.state='active' AND "+where+" AND d.id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(matches)), ",")+")", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var revision int64
			if err := rows.Scan(&id, &revision); err != nil {
				return err
			}
			revisions[id] = revision
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("validate memory matches: %w", err)
	}
	return slices.DeleteFunc(matches, func(m memories.Match) bool { return revisions[m.ID] != m.Revision }), nil
}
