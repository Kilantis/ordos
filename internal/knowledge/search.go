package knowledge

import (
	"context"

	"code.kilantis.com/ordos/internal/corpus"
)

// Search modes. The default is VectorSearch.
const (
	TextSearch   = "text"
	VectorSearch = "vector"
	HybridSearch = "hybrid"
)

type SearchResponse struct {
	// IndexingPending counts the selected entries a vector search cannot find
	// yet, because their current text has no embeddings.
	IndexingPending int64   `json:"indexingPending"`
	Results         []Match `json:"results"`
	// Partial reports results left out to keep the response within its limit.
	Partial bool `json:"partial"`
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
	switch q.Mode {
	case "":
		q.Mode = VectorSearch
	case TextSearch, VectorSearch, HybridSearch:
	default:
		return q, &corpus.ValidationError{Field: "mode", Problem: "must be text, vector or hybrid"}
	}
	return q, nil
}

// Search ranks by full text, by similarity to the query, or by both. Results
// cite the knowledge entries as they are when the search runs.
func (s *Service) Search(ctx context.Context, q SearchQuery) (SearchResponse, error) {
	filter, err := s.Filter(q.Filter, nil, false)
	if err != nil {
		return SearchResponse{}, err
	}
	q.Filter = filter
	q, err = validateSearch(q, s.store.StorageLimits())
	if err != nil {
		return SearchResponse{}, err
	}
	var vector *corpus.QueryVector
	if q.Mode != TextSearch {
		if s.engine == nil {
			return SearchResponse{}, corpus.ErrIndexUnavailable
		}
		if vector, err = s.engine.Query(ctx, q.Text); err != nil {
			return SearchResponse{}, err
		}
	}
	response, err := s.store.Search(ctx, q, vector)
	if err != nil {
		return SearchResponse{}, err
	}
	refs := make([]Entry, 0, len(response.Results))
	for _, item := range response.Results {
		refs = append(refs, Entry{ID: item.ID, Revision: item.Revision, Identity: item.Identity})
	}
	if err := s.RecordAccess(ctx, "search", refs); err != nil {
		return SearchResponse{}, err
	}
	return response, nil
}
