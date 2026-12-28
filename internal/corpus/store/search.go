package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/index"
)

// Mode selects how a search ranks entries. The default is Hybrid, or Text while
// the index has no embeddings to rank by meaning.
type Mode string

const (
	// Text ranks by the query's words, which must all match.
	Text Mode = "text"
	// Vector ranks by similarity to the query's meaning.
	Vector Mode = "vector"
	Hybrid Mode = "hybrid"
)

const (
	DefaultResults = 10
	MaxResults     = 50
	// snippetBytes bounds one excerpt of a result.
	snippetBytes = 512
)

type SearchQuery struct {
	// Views are searched together, in one ranking.
	Views  []View
	Filter Filter
	Text   string
	Mode   Mode
	// Limit defaults to DefaultResults.
	Limit int
}

type SearchResult struct {
	Matches []corpus.Match `json:"items"`
	Mode    Mode           `json:"mode" enum:"text,vector,hybrid" doc:"The ranking used."`
	// IndexingPending counts the searched entries whose text has no embeddings
	// yet. A vector ranking cannot find them.
	IndexingPending int64 `json:"indexingPending"`
}

// Search ranks the active entries of its views.
func (s *Store) Search(ctx context.Context, q SearchQuery) (SearchResult, error) {
	if q.Mode != "" {
		return s.search(ctx, q, q.Mode)
	}
	result, err := s.search(ctx, q, Hybrid)
	if errors.Is(err, corpus.ErrIndexUnavailable) {
		return s.search(ctx, q, Text)
	}
	return result, err
}

func (s *Store) search(ctx context.Context, q SearchQuery, mode Mode) (SearchResult, error) {
	result := SearchResult{Matches: []corpus.Match{}, Mode: mode}
	if q.Limit == 0 {
		q.Limit = DefaultResults
	}
	if q.Limit < 1 || q.Limit > MaxResults {
		return result, &corpus.ValidationError{Field: "limit", Problem: fmt.Sprintf("must be between 1 and %d", MaxResults)}
	}
	if err := corpus.CheckQuery(q.Text); err != nil {
		return result, err
	}
	if len(q.Views) == 0 {
		return result, errors.New("a search needs a view")
	}
	var selected condition
	for _, view := range q.Views {
		part, err := s.filtered(view, q.Filter)
		if err != nil {
			return result, err
		}
		selected.add(part.sql(), part.args...)
	}
	query := index.Query{Where: "(" + strings.Join(selected.parts, " OR ") + ")", Args: selected.args, Limit: q.Limit, SnippetBytes: snippetBytes}
	switch mode {
	case Text, Hybrid:
		query.Words = q.Text
	case Vector:
	default:
		return result, &corpus.ValidationError{Field: "mode", Problem: "must be text, vector or hybrid"}
	}
	if mode != Text {
		if s.engine == nil {
			return result, corpus.ErrIndexUnavailable
		}
		var err error
		if query.Vector, err = s.engine.Query(ctx, q.Text); err != nil {
			return result, err
		}
	}
	err := s.observe(ctx, func(tx *sql.Tx) error {
		found, err := s.index.Search(ctx, tx, query)
		if err != nil {
			return err
		}
		for _, match := range found {
			entry, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+table+" d WHERE d.id=?", match.Entry))
			if err != nil {
				return err
			}
			result.Matches = append(result.Matches, corpus.Match{Entry: entry, Score: match.Score, Excerpts: match.Excerpts})
		}
		if result.IndexingPending, err = s.index.Pending(ctx, tx, query.Where, query.Args); err != nil {
			return err
		}
		return s.activity.Record(ctx, tx, s.caller, s.searchCalls(q, result.Matches)...)
	})
	if err != nil {
		return SearchResult{}, err
	}
	return result, nil
}

// searchCalls records what a search found, and each collection where it found
// nothing.
func (s *Store) searchCalls(q SearchQuery, matches []corpus.Match) []activity.Call {
	var calls []activity.Call
	found := map[corpus.Collection]bool{}
	for _, match := range matches {
		call := s.call(activity.Search, match.Collection)
		call.Element, call.Key, call.Query, call.Version = match.Element, match.Key, q.Text, version(match.Entry)
		calls = append(calls, call)
		found[match.Collection] = true
	}
	for _, view := range q.Views {
		if !found[view.Collection] {
			call := s.call(activity.Search, view.Collection)
			call.Element, call.Query = view.Element, q.Text
			calls = append(calls, call)
			found[view.Collection] = true
		}
	}
	return calls
}

// Reindex computes one entry's embeddings again and returns the request
// Overview reports on.
func (s *Store) Reindex(ctx context.Context, view View, key string) (string, error) {
	var request string
	if err := checkTarget(view, key); err != nil {
		return request, err
	}
	err := s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		if found.own == nil || found.own.State != corpus.Active {
			return corpus.ErrNotFound
		}
		request, err = s.index.Reindex(ctx, tx, found.own.ID)
		return err
	})
	return request, err
}

// ReindexAll computes every entry's embeddings again.
func (s *Store) ReindexAll(ctx context.Context) (string, error) {
	var request string
	err := s.change(ctx, func(tx *sql.Tx) (err error) {
		request, err = s.index.Reindex(ctx, tx, "")
		return err
	})
	return request, err
}

// IndexOverview reports the search index, the engine and one reindex request:
// the given one, or the latest for every entry.
func (s *Store) IndexOverview(ctx context.Context, request string) (corpus.IndexOverview, error) {
	overview, err := s.index.Overview(ctx, request)
	if err != nil {
		return overview, err
	}
	if s.engine == nil {
		overview.Engine.Error = "this build has no embedding model"
		return overview, nil
	}
	overview.Engine = s.engine.Status()
	overview.Disk.ModelBytes, err = s.engine.ModelBytes()
	return overview, err
}

// IndexStatus reports where one entry stands in the search index.
func (s *Store) IndexStatus(ctx context.Context, id string) (corpus.IndexStatus, error) {
	var status corpus.IndexStatus
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		status, err = s.index.Status(ctx, tx, id)
		return err
	})
	return status, err
}
