package corpus

import (
	"context"
	"errors"
	"fmt"
)

// Begin reserves one of the engine's search slots. It reports
// ErrIndexUnavailable while the index is rebuilding or closed. The returned
// function releases the slot.
func (e *Engine) Begin(ctx context.Context) (func(), error) {
	e.mu.RLock()
	ready := e.ready && !e.restart && e.index != nil
	e.mu.RUnlock()
	if !ready {
		return nil, ErrIndexUnavailable
	}
	select {
	case e.searchSlots <- struct{}{}:
		return func() { <-e.searchSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Query embeds one search query. A query the model cannot fit is a client
// error, reported against the query field.
func (e *Engine) Query(ctx context.Context, text string) ([]float32, error) {
	model, err := e.getModel(ctx)
	if err != nil {
		return nil, e.unavailable(err)
	}
	vector, err := e.embed(ctx, model, text, true)
	if errors.Is(err, ErrModelInput) {
		return nil, &ValidationError{Field: "query", Problem: fmt.Sprintf("exceeds the model's %d tokens or %d UTF-8 bytes including prefix", e.options.Limits.Tokens, e.options.Limits.InputBytes)}
	}
	if err != nil {
		return nil, e.unavailable(err)
	}
	return vector, nil
}

// Lookup searches the vector index. A failing index is taken out of service
// and rebuilt by the background engine.
func (e *Engine) Lookup(ctx context.Context, vector []float32, filter Filter, sources, languages []string, limit int) ([]Hit, error) {
	e.mu.RLock()
	if !e.ready || e.restart || e.index == nil {
		e.mu.RUnlock()
		return nil, ErrIndexUnavailable
	}
	hits, err := e.index.Search(ctx, vector, filter, sources, languages, limit)
	e.mu.RUnlock()
	if err != nil {
		if ctx.Err() == nil {
			e.mu.Lock()
			e.restart = true
			e.ready = false
			e.indexError = "index unavailable"
			e.mu.Unlock()
		}
		return nil, e.unavailable(err)
	}
	return hits, nil
}

// CandidateLimit is how many index hits one search asks for before ranking.
func CandidateLimit(limit int) int { return min(max(limit, 8), 512) * 8 }
