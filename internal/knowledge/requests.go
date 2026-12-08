package knowledge

import "code.kilantis.com/ordos/internal/corpus"

// LookupRequest resolves a referenced ID to its scope and key.
type LookupRequest struct {
	ID string `json:"id"`
}

type SearchRequest struct {
	Query     string         `json:"query"`
	Mode      string         `json:"mode,omitempty" enum:"text,vector,hybrid"`
	Scopes    []corpus.Scope `json:"scopes,omitempty"`
	Keys      []string       `json:"keys,omitempty"`
	Sources   []string       `json:"sources,omitempty"`
	Languages []string       `json:"languages,omitempty"`
	Limit     int            `json:"limit,omitempty" minimum:"1"`
}

type StatResponse struct {
	Stat
	ETag string `json:"etag"`
}

type WriteResponse struct {
	Index *corpus.IndexStatus `json:"index,omitempty"`
	WriteResult
	ETag string `json:"etag"`
}

type ReindexRequest struct {
	ID string `json:"id,omitempty" maxLength:"64"`
}

type ReindexResponse struct {
	Request string `json:"request"`
}
