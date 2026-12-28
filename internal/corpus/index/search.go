package index

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
)

const (
	// maxExcerpts is how many passages one result cites.
	maxExcerpts = 3
	// fusionDepth is how many entries each ranking contributes to a hybrid
	// search, so an entry ranked low in one and high in the other still counts.
	fusionDepth = 100
	// fusionOffset is the usual constant of reciprocal rank fusion. It keeps
	// the first ranks of one list from outweighing agreement between both.
	fusionOffset = 60
)

// Selection restricts entries aliased d to the authorized scopes and keys
// before ranking or pagination. An empty filter grants no access.
func Selection(filter corpus.Filter) (string, []any, error) {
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

// Query searches the active entries selected by Where, a condition on the
// entries table aliased d.
type Query struct {
	Where string
	Args  []any
	// Words is ranked by full text, Vector by similarity. A query with both is
	// hybrid. Every word must match.
	Words        string
	Vector       *corpus.QueryVector
	Limit        int
	SnippetBytes int
}

// Match is one entry found, best first. Scores compare only within one search.
type Match struct {
	Entry    string
	Score    float64
	Excerpts []corpus.Excerpt
}

// Search ranks entries within the caller's snapshot, so results always cite
// the text the caller reads in the same transaction. It returns
// ErrIndexUnavailable while the embeddings a vector query needs are rebuilt.
func (x *Index) Search(ctx context.Context, tx *sql.Tx, q Query) ([]Match, error) {
	depth := q.Limit
	if q.Words != "" && q.Vector != nil {
		depth = max(depth, fusionDepth)
	}
	var terms string
	var rankings [][]Match
	if q.Vector != nil {
		ready, err := x.ready(ctx, tx, q.Vector.Fingerprint)
		if err != nil {
			return nil, err
		}
		if !ready {
			return nil, corpus.ErrIndexUnavailable
		}
		ranked, err := x.rank(ctx, tx, "SELECT p.entry,1-min(vec_distance_cosine(p.embedding,?)) AS score FROM "+x.passages+" p JOIN "+x.entries+" d ON d.id=p.entry"+
			" WHERE d.state='active' AND "+q.Where+" GROUP BY p.entry ORDER BY score DESC,p.entry LIMIT ?", encode(q.Vector.Values), q.Args, depth)
		if err != nil {
			return nil, err
		}
		rankings = append(rankings, ranked)
	}
	if q.Words != "" {
		var err error
		if terms, err = searchTerms(q.Words); err != nil {
			return nil, err
		}
		ranked, err := x.rank(ctx, tx, "SELECT d.id,-bm25("+x.search+") AS score FROM "+x.search+" JOIN "+x.entries+" d ON d.seq="+x.search+".rowid"+
			" WHERE "+x.search+" MATCH ? AND d.state='active' AND "+q.Where+" ORDER BY score DESC,d.id LIMIT ?", terms, q.Args, depth)
		if err != nil {
			return nil, err
		}
		rankings = append(rankings, ranked)
	}
	matches := []Match{}
	switch len(rankings) {
	case 1:
		matches = rankings[0]
	case 2:
		matches = fuse(rankings)
	}
	matches = matches[:min(len(matches), q.Limit)]
	for i := range matches {
		if err := x.cite(ctx, tx, &matches[i], q, terms); err != nil {
			return nil, err
		}
	}
	return matches, nil
}

// rank runs a query of entries and scores whose first argument is what it
// ranks by and whose last is the number of entries.
func (x *Index) rank(ctx context.Context, tx *sql.Tx, query string, by any, args []any, limit int) ([]Match, error) {
	arguments := append(append([]any{by}, args...), limit)
	rows, err := tx.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := []Match{}
	for rows.Next() {
		var match Match
		if err := rows.Scan(&match.Entry, &match.Score); err != nil {
			return nil, err
		}
		matches = append(matches, match)
	}
	return matches, rows.Err()
}

// fuse merges rankings by reciprocal rank fusion, which needs no common scale
// between their scores.
func fuse(rankings [][]Match) []Match {
	scores := map[string]float64{}
	for _, ranking := range rankings {
		for rank, match := range ranking {
			scores[match.Entry] += 1 / float64(fusionOffset+1+rank)
		}
	}
	fused := make([]Match, 0, len(scores))
	for entry, score := range scores {
		fused = append(fused, Match{Entry: entry, Score: score})
	}
	slices.SortFunc(fused, func(a, b Match) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Entry, b.Entry))
	})
	return fused
}

// cite adds the passages closest to the query, then the text around its words.
func (x *Index) cite(ctx context.Context, tx *sql.Tx, match *Match, q Query, terms string) error {
	match.Excerpts = []corpus.Excerpt{}
	if q.Vector != nil {
		rows, err := tx.QueryContext(ctx, "SELECT p.start,p.section,substr(CAST(d.text AS BLOB),p.start+1,min(p.end-p.start,?)) FROM"+
			" (SELECT entry,start,end,section,vec_distance_cosine(embedding,?) AS distance FROM "+x.passages+" WHERE entry=? ORDER BY distance,start LIMIT ?) p"+
			" JOIN "+x.entries+" d ON d.id=p.entry ORDER BY p.distance,p.start", q.SnippetBytes, encode(q.Vector.Values), match.Entry, maxExcerpts)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var start int64
			var section string
			var text []byte
			if err := rows.Scan(&start, &section, &text); err != nil {
				return err
			}
			match.Excerpts = append(match.Excerpts, excerpt(start, section, text))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
	}
	if terms == "" || len(match.Excerpts) >= maxExcerpts {
		return nil
	}
	var start int64
	var text []byte
	err := tx.QueryRowContext(ctx, "SELECT instr(CAST(d.text AS BLOB),CAST(s.around AS BLOB))-1,substr(CAST(s.around AS BLOB),1,?) FROM"+
		" (SELECT rowid AS seq,snippet("+x.search+",1,'','','',32) AS around FROM "+x.search+" WHERE "+x.search+" MATCH ? AND rowid=(SELECT seq FROM "+x.entries+" WHERE id=?)) s"+
		" JOIN "+x.entries+" d ON d.seq=s.seq", q.SnippetBytes, terms, match.Entry).Scan(&start, &text)
	if errors.Is(err, sql.ErrNoRows) {
		// The entry came from the vector ranking alone.
		return nil
	}
	if err != nil {
		return err
	}
	cited := excerpt(start, "", text)
	if start >= 0 && !slices.ContainsFunc(match.Excerpts, func(other corpus.Excerpt) bool { return other.Span == cited.Span }) {
		match.Excerpts = append(match.Excerpts, cited)
	}
	return nil
}

// excerpt drops the partial character a byte limit may leave at the end.
func excerpt(start int64, section string, text []byte) corpus.Excerpt {
	for len(text) > 0 && !utf8.Valid(text) {
		text = text[:len(text)-1]
	}
	cited := corpus.Excerpt{Chunk: corpus.Chunk{Span: corpus.Span{Start: start, End: start + int64(len(text))}, Section: section}, Text: string(text)}
	cited.Passage = cited.Span.Passage()
	return cited
}

// Pending counts the active entries selected by where that have no embeddings
// yet.
func (x *Index) Pending(ctx context.Context, tx *sql.Tx, where string, args []any) (int64, error) {
	var count int64
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+x.targets+" t JOIN "+x.entries+" d ON d.id=t.entry"+
		" WHERE t.state='pending' AND d.state='active' AND "+where, args...).Scan(&count)
	return count, err
}

// searchTerms quotes each word, so a query never uses full-text syntax.
func searchTerms(query string) (string, error) {
	words := strings.FieldsFunc(query, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !unicode.IsMark(c) })
	words = slices.DeleteFunc(words, func(word string) bool {
		return !strings.ContainsFunc(word, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) })
	})
	if len(words) == 0 {
		return "", &corpus.ValidationError{Field: "query", Problem: "must contain a word"}
	}
	for i, word := range words {
		words[i] = `"` + word + `"`
	}
	return strings.Join(words, " AND "), nil
}
