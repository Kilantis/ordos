package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func searchTerms(query string, limit int) (string, error) {
	if err := corpus.TextLimit("query", query, limit); err != nil {
		return "", err
	}
	words := strings.FieldsFunc(query, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !unicode.IsMark(c) })
	words = slices.DeleteFunc(words, func(word string) bool {
		return !strings.ContainsFunc(word, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) })
	})
	if len(words) == 0 {
		return "", fmt.Errorf("query must contain a word: %w", corpus.ErrInvalid)
	}
	for i, word := range words {
		words[i] = `"` + word + `"`
	}
	return strings.Join(words, " AND "), nil
}

// Search treats input as words, never FTS syntax. Matches contain references to
// current revisions, not whole knowledge entries; Content can be fetched separately.
func (s *Store) Search(ctx context.Context, q knowledge.SearchQuery) ([]knowledge.Match, error) {
	limits := *s.limits.Load()
	if _, err := pageParams(q.Limit, limits.SearchResults, ""); err != nil {
		return nil, err
	}
	terms, err := searchTerms(q.Text, limits.QueryChars)
	if err != nil {
		return nil, err
	}
	where, args, err := selected(q.Filter)
	if err != nil {
		return nil, err
	}
	where, args, err = narrow(where, args, q.Sources, q.Languages, limits)
	if err != nil {
		return nil, err
	}
	args = append([]any{terms}, args...)
	candidateLimit := q.Limit
	if q.Candidates != 0 {
		if q.Candidates < 1 || q.Candidates > 4096 {
			return nil, corpus.ErrInvalid
		}
		candidateLimit = q.Candidates
	}
	args = append(args, candidateLimit, limits.SnippetBytes)
	query := "WITH ranked AS MATERIALIZED (SELECT d.id,d.revision,d.scope,d.key,d.title,d.source_name,d.source_id,d.source_url,d.source_version," +
		"-bm25(" + s.index + ") AS score,snippet(" + s.index + ",1,'','','',32) AS excerpt FROM " + s.index + " JOIN " + s.table + " d ON d.seq=" + s.index + ".rowid" +
		" WHERE " + s.index + " MATCH ? AND d.state='active' AND " + where +
		" ORDER BY bm25(" + s.index + "),d.id LIMIT ?)" +
		" SELECT r.id,r.revision,r.scope,r.key,r.title,r.source_name,r.source_id,r.source_url,r.source_version,r.score," +
		"instr(CAST(d.text AS BLOB),CAST(r.excerpt AS BLOB))-1,substr(CAST(r.excerpt AS BLOB),1,?)" +
		" FROM ranked r JOIN " + s.table + " d ON d.id=r.id ORDER BY r.score DESC,r.id"
	var matches []knowledge.Match
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m knowledge.Match
			var scope string
			var excerpt corpus.Excerpt
			if err := rows.Scan(&m.ID, &m.Revision, &scope, &m.Identity.Key, &m.Title,
				&m.Source.Name, &m.Source.ID, &m.Source.URL, &m.Source.Version, &m.Score, &excerpt.Start, &excerpt.Text); err != nil {
				return err
			}
			if m.Identity.Scope, err = corpus.ParseScope(scope); err != nil {
				return fmt.Errorf("decode stored knowledge entry scope: %v", err)
			}
			if excerpt.Start < 0 {
				m.Excerpts = []corpus.Excerpt{}
				matches = append(matches, m)
				continue
			}
			for len(excerpt.Text) > 0 && !utf8.ValidString(excerpt.Text) {
				excerpt.Text = excerpt.Text[:len(excerpt.Text)-1]
			}
			excerpt.End = excerpt.Start + int64(len(excerpt.Text))
			excerpt.Passage = excerpt.Span.Passage()
			m.Excerpts = []corpus.Excerpt{excerpt}
			matches = append(matches, m)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("search knowledge entries: %w", err)
	}
	return matches, nil
}
