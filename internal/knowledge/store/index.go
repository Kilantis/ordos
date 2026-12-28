package store

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/index"
	"code.kilantis.com/ordos/internal/knowledge"
)

func (s *Store) StorageLimits() corpus.Limits { return *s.limits.Load() }

// Index exposes the search index to the engine that fills it.
func (s *Store) Index() corpus.IndexStore { return s.index }

func (s *Store) IndexStatus(ctx context.Context, id string) (corpus.IndexStatus, error) {
	var status corpus.IndexStatus
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		status, err = s.index.Status(ctx, tx, id)
		return err
	})
	return status, err
}

func (s *Store) IndexOverview(ctx context.Context, request string) (corpus.IndexOverview, error) {
	return s.index.Overview(ctx, request)
}

// Reindex recomputes the embeddings of one active knowledge entry at the given
// revision, or of all of them when id is empty.
func (s *Store) Reindex(ctx context.Context, id string, revision int64) (string, error) {
	var request string
	err := s.write(ctx, func(tx *sql.Tx) error {
		if id != "" {
			d, err := s.get(ctx, tx, id)
			if err != nil {
				return err
			}
			if d.Revision != revision {
				return corpus.ErrConflict
			}
			if d.State != corpus.Active {
				return corpus.ErrInvalid
			}
		}
		var err error
		request, err = s.index.Reindex(ctx, tx, id)
		return err
	})
	return request, err
}

// Search returns references to current revisions, not whole knowledge entries;
// Content reads them separately. A vector ranks by similarity.
func (s *Store) Search(ctx context.Context, q knowledge.SearchQuery, vector *corpus.QueryVector) (knowledge.SearchResponse, error) {
	response := knowledge.SearchResponse{Results: []knowledge.Match{}}
	limits := *s.limits.Load()
	if _, err := pageParams(q.Limit, limits.SearchResults, ""); err != nil {
		return response, err
	}
	where, args, err := index.Selection(q.Filter)
	if err != nil {
		return response, err
	}
	where, args, err = narrow(where, args, q.Sources, q.Languages, limits)
	if err != nil {
		return response, err
	}
	query := index.Query{Where: where, Args: args, Vector: vector, Limit: q.Limit, SnippetBytes: limits.SnippetBytes}
	if q.Mode != knowledge.VectorSearch {
		query.Words = q.Text
	}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		found, err := s.index.Search(ctx, tx, query)
		if err != nil {
			return err
		}
		for _, match := range found {
			d, err := s.get(ctx, tx, match.Entry)
			if err != nil {
				return err
			}
			response.Results = append(response.Results, knowledge.Match{ID: d.ID, Revision: d.Revision, Identity: d.Identity, Title: d.Title, Source: d.Source, Score: match.Score, Excerpts: match.Excerpts})
		}
		response.IndexingPending, err = s.index.Pending(ctx, tx, where, args)
		return err
	})
	if err != nil {
		return response, fmt.Errorf("search knowledge entries: %w", err)
	}
	return response, nil
}
