package knowledge

import (
	"context"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/corpus"
)

type SearchResponse struct {
	IndexingPending int64   `json:"indexingPending"`
	Results         []Match `json:"results"`
	Partial         bool    `json:"partial"`
}

func validateSearch(q SearchQuery, limits corpus.Limits) (SearchQuery, error) {
	if q.Limit == 0 {
		q.Limit = limits.SearchResults
	}
	if q.Limit < 1 || q.Limit > limits.SearchResults {
		return q, &corpus.ValidationError{Field: "limit", Problem: "exceeds the configured search result limit"}
	}
	if q.Text == "" {
		return q, &corpus.ValidationError{Field: "query", Problem: "must not be empty"}
	}
	if err := corpus.TextLimit("query", q.Text, limits.QueryChars); err != nil {
		return q, err
	}
	var err error
	q.Languages, err = corpus.NormalizeLanguageFilters(q.Languages)
	if err != nil {
		return q, err
	}
	if len(q.Sources) > 256 {
		return q, &corpus.ValidationError{Field: "sources", Problem: "must contain at most 256 values"}
	}
	for _, source := range q.Sources {
		if source == "" {
			return q, &corpus.ValidationError{Field: "sources", Problem: "must not contain empty values"}
		}
		if err := corpus.TextLimit("sources", source, limits.SourceNameChars); err != nil {
			return q, err
		}
	}
	q.Candidates = 0
	return q, nil
}

func (s *Service) Search(ctx context.Context, q SearchQuery, mode string) (SearchResponse, error) {
	filter, err := s.Filter(q.Filter, nil, false)
	if err != nil {
		return SearchResponse{}, err
	}
	q.Filter = filter
	q, err = validateSearch(q, s.store.StorageLimits())
	if err != nil {
		return SearchResponse{}, err
	}
	if mode == "" {
		mode = "vector"
	}
	if mode != "text" && mode != "vector" && mode != "hybrid" {
		return SearchResponse{}, &corpus.ValidationError{Field: "mode", Problem: "must be text, vector or hybrid"}
	}
	var response SearchResponse
	if mode == "text" {
		response.Results, err = s.store.Search(ctx, q)
	} else if s.engine == nil {
		err = corpus.ErrIndexUnavailable
	} else {
		response, err = s.indexSearch(ctx, q, mode)
	}
	if err != nil {
		return SearchResponse{}, err
	}
	refs := make([]Entry, 0, len(response.Results))
	for _, item := range response.Results {
		refs = append(refs, Entry{ID: item.ID, Revision: item.Revision, Identity: item.Identity})
	}
	if err = s.RecordAccess(ctx, "search", refs); err != nil {
		return SearchResponse{}, err
	}
	response.IndexingPending, err = s.store.IndexPending(ctx, q)
	return response, err
}

// indexSearch ranks knowledge entries by embedding similarity, optionally fused with
// the text index. Vectors that no longer match a knowledge entry's current revision
// are dropped by the store, so a result always cites live content.
func (s *Service) indexSearch(ctx context.Context, q SearchQuery, mode string) (SearchResponse, error) {
	response := SearchResponse{Results: []Match{}}
	release, err := s.engine.Begin(ctx)
	if err != nil {
		return response, err
	}
	defer release()
	hasVectors, err := s.store.HasVectors(ctx, q)
	if err != nil {
		return response, err
	}
	candidateLimit := corpus.CandidateLimit(q.Limit)
	var hits []corpus.Hit
	var vector []Match
	var stale bool
	if hasVectors {
		query, err := s.engine.Query(ctx, q.Text)
		if err != nil {
			return response, err
		}
		if hits, err = s.engine.Lookup(ctx, query, q.Filter, q.Sources, q.Languages, candidateLimit); err != nil {
			return response, err
		}
		if vector, stale, err = s.store.Materialize(ctx, q, hits); err != nil {
			return response, err
		}
	}
	sortMatches(vector)
	response.Results = vector
	if mode == "hybrid" {
		textQuery := q
		textQuery.Candidates = min(max(q.Limit, min(candidateLimit, 128)), 4096)
		text, err := s.store.Search(ctx, textQuery)
		if err != nil {
			return response, err
		}
		response.Results = fuseMatches(vector, text)
		if len(text) == textQuery.Candidates && len(response.Results) < q.Limit {
			response.Partial = true
		}
	}
	before := len(response.Results)
	response.Results, err = s.store.CurrentMatches(ctx, q, response.Results)
	if err != nil {
		return response, err
	}
	if len(response.Results) < q.Limit && (stale || len(response.Results) < before || len(hits) == candidateLimit) {
		response.Partial = true
	}
	if len(response.Results) > q.Limit {
		response.Results = response.Results[:q.Limit]
	}
	return response, nil
}

func sortMatches(matches []Match) {
	slices.SortFunc(matches, func(a, b Match) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// fuseMatches merges the vector and text rankings with reciprocal rank
// fusion, keeping only results that cite each knowledge entry's latest revision.
func fuseMatches(vector, text []Match) []Match {
	latest := map[string]int64{}
	for _, list := range [][]Match{vector, text} {
		for _, m := range list {
			latest[m.ID] = max(latest[m.ID], m.Revision)
		}
	}
	positions := map[string]int{}
	result := []Match{}
	for _, list := range [][]Match{vector, text} {
		for rank, m := range list {
			if m.Revision != latest[m.ID] {
				continue
			}
			score := 1 / float64(61+rank)
			position, exists := positions[m.ID]
			if !exists {
				m.Score = score
				positions[m.ID] = len(result)
				result = append(result, m)
				continue
			}
			current := &result[position]
			current.Score += score
			for _, excerpt := range m.Excerpts {
				if len(current.Excerpts) == 3 {
					break
				}
				if !slices.ContainsFunc(current.Excerpts, func(ex corpus.Excerpt) bool { return ex.Span == excerpt.Span }) {
					current.Excerpts = append(current.Excerpts, excerpt)
				}
			}
		}
	}
	sortMatches(result)
	return result
}
