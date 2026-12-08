//go:build native

// Package edge adapts the embedded vector index to entry authorization filters.
package edge

import (
	"context"
	"errors"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/native"
)

type Index struct {
	handle     *native.Handle
	dimensions int
}

func Open(path string, dimensions, threads int) (*Index, error) {
	if path == "" || dimensions < 1 || dimensions > 4096 || threads < 1 || threads > 256 {
		return nil, errors.New("invalid index configuration")
	}
	h, err := native.Open(1, map[string]any{"path": path, "dimensions": dimensions, "threads": threads})
	if err != nil {
		return nil, err
	}
	return &Index{handle: h, dimensions: dimensions}, nil
}

func (i *Index) Close() error { return i.handle.Close() }
func (i *Index) Flush() error { return i.handle.Call(map[string]string{"operation": "flush"}, nil) }
func (i *Index) Optimize() (bool, error) {
	var changed bool
	err := i.handle.Call(map[string]string{"operation": "optimize"}, &changed)
	return changed, err
}

func (i *Index) Upsert(ctx context.Context, points []corpus.Point) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(points) == 0 || len(points) > 256 {
		return errors.New("upsert requires 1 to 256 points")
	}
	for _, p := range points {
		if err := i.checkDimensions(p.Vector); err != nil {
			return err
		}
	}
	return i.handle.Call(map[string]any{"operation": "upsert", "points": points}, nil)
}

func (i *Index) Delete(ctx context.Context, ids []uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(ids) == 0 || len(ids) > 4096 {
		return errors.New("delete requires 1 to 4096 IDs")
	}
	return i.handle.Call(map[string]any{"operation": "delete", "ids": ids}, nil)
}

func (i *Index) SetPayload(ctx context.Context, ids []uint64, payload corpus.Payload) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(ids) == 0 || len(ids) > 4096 {
		return errors.New("payload update requires 1 to 4096 IDs")
	}
	return i.handle.Call(map[string]any{"operation": "set_payload", "ids": ids, "payload": payload}, nil)
}

var _ corpus.Index = (*Index)(nil)

// Search normalizes tags; callers enforce configured source-name size limits.
func (i *Index) Search(ctx context.Context, vector []float32, filter corpus.Filter, sources, languages []string, limit int) ([]corpus.Hit, error) {
	var err error
	languages, err = corpus.NormalizeLanguageFilters(languages)
	if err != nil {
		return nil, err
	}
	if len(sources) > 256 {
		return nil, &corpus.ValidationError{Field: "sources", Problem: "must contain at most 256 values"}
	}
	for _, source := range sources {
		if source == "" {
			return nil, &corpus.ValidationError{Field: "sources", Problem: "must not contain empty values"}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := i.checkDimensions(vector); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 4096 {
		return nil, errors.New("search limit must be between 1 and 4096")
	}
	f := queryFilter(filter, sources, languages)
	if len(f.Alternatives) == 0 {
		return []corpus.Hit{}, nil
	}
	var hits []corpus.Hit
	err = i.handle.Call(map[string]any{"operation": "search", "vector": vector, "filter": f, "limit": limit}, &hits)
	return hits, err
}

func (i *Index) checkDimensions(v []float32) error {
	if len(v) != i.dimensions {
		return errors.New("incorrect vector dimension")
	}
	return nil
}

type scopeFilter struct {
	Scope *string  `json:"scope,omitempty"`
	Keys  []string `json:"keys,omitempty"`
}

type searchFilter struct {
	Alternatives []scopeFilter `json:"alternatives"`
	Sources      []string      `json:"sources"`
	Languages    []string      `json:"languages"`
}

func queryFilter(filter corpus.Filter, sources, languages []string) searchFilter {
	result := searchFilter{Sources: sources, Languages: languages}
	for _, selector := range filter {
		if selector.Keys != nil && len(selector.Keys) == 0 {
			continue
		}
		scope := scopeFilter{Keys: selector.Keys}
		if !selector.AllScopes {
			key := selector.Scope.String()
			scope.Scope = &key
		}
		result.Alternatives = append(result.Alternatives, scope)
	}
	return result
}
