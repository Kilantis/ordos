package corpus

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	inferenceUnavailable = "embedding inference unavailable"
	modelUnavailable     = "embedding model unavailable"

	// maxConcurrency bounds how many entries are embedded at once.
	maxConcurrency = 256
	// pollInterval bounds how late the engine notices a due retry.
	pollInterval = 2 * time.Second
)

type EngineOptions struct {
	// InitializationError keeps the engine unavailable and reports why.
	InitializationError error
	ModelDirectory      string
	Model               string
	// Fingerprint names the model and passage format. Another fingerprint
	// makes every stored embedding obsolete.
	Fingerprint      string
	Limits           ModelLimits
	Languages        []string
	SupportsLanguage func(string) bool
	OpenEmbedder     func() (Embedder, error)
	Concurrency      func() int
	Log              *slog.Logger
}

type EngineStatus struct {
	Languages   []string `json:"languages,omitempty"`
	Available   bool     `json:"available"`
	Ready       bool     `json:"ready"`
	Error       string   `json:"error,omitempty"`
	Model       string   `json:"model,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
}

// Engine embeds one collection's entries in the background and its search
// queries on demand. It loads the model when either first needs it.
type Engine struct {
	store   IndexStore
	options EngineOptions
	ctx     context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	done    chan struct{}

	mu         sync.RWMutex
	ready      bool
	indexError string

	modelMu       sync.Mutex
	model         Embedder
	loading       chan struct{}
	modelError    string
	modelRetry    time.Time
	modelFailures uint
	modelClosed   bool
	modelUsers    sync.WaitGroup

	closeOnce  sync.Once
	closeError error
}

func NewEngine(ctx context.Context, store IndexStore, options EngineOptions) (*Engine, error) {
	if store == nil || options.Concurrency == nil || options.InitializationError == nil && (options.Fingerprint == "" || options.OpenEmbedder == nil || options.SupportsLanguage == nil) {
		return nil, errors.New("incomplete search engine configuration")
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	options.Languages = slices.Clone(options.Languages)
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{store: store, options: options, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1)}
	go e.run()
	return e, nil
}

// Wake makes the engine look for work without waiting for its next poll.
func (e *Engine) Wake() {
	if e != nil {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
}

func (e *Engine) Status() EngineStatus {
	e.mu.RLock()
	status := EngineStatus{Available: true, Ready: e.ready, Error: e.indexError, Model: e.options.Model, Fingerprint: e.options.Fingerprint, Languages: slices.Clone(e.options.Languages)}
	e.mu.RUnlock()
	e.modelMu.Lock()
	if status.Error == "" {
		status.Error = e.modelError
	}
	if e.loading != nil || e.ctx.Err() != nil || status.Error != "" {
		status.Ready = false
	}
	e.modelMu.Unlock()
	return status
}

// ModelBytes measures the embedding model's files. It is zero until the model
// is first prepared.
func (e *Engine) ModelBytes() (int64, error) {
	var bytes int64
	err := filepath.WalkDir(e.options.ModelDirectory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			bytes += info.Size()
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return bytes, err
}

func (e *Engine) Close() error {
	e.closeOnce.Do(func() {
		e.cancel()
		<-e.done
		e.modelMu.Lock()
		e.modelClosed = true
		e.modelMu.Unlock()
		e.modelUsers.Wait()
		e.modelMu.Lock()
		defer e.modelMu.Unlock()
		if e.model != nil {
			e.closeError = e.model.Close()
			e.model = nil
		}
	})
	return e.closeError
}

// Query embeds one search query. A query the model cannot fit is a client
// error, reported against the query field.
func (e *Engine) Query(ctx context.Context, text string) (*QueryVector, error) {
	// Register before opening the model so Close waits for in-flight queries.
	e.modelMu.Lock()
	if e.modelClosed {
		e.modelMu.Unlock()
		return nil, ErrIndexUnavailable
	}
	e.modelUsers.Add(1)
	e.modelMu.Unlock()
	defer e.modelUsers.Done()

	model, err := e.getModel(ctx)
	if err != nil {
		return nil, err
	}
	values, err := e.embed(ctx, model, text, true)
	if errors.Is(err, ErrModelInput) {
		return nil, &ValidationError{Field: "query", Problem: fmt.Sprintf("exceeds the model's %d tokens or %d UTF-8 bytes including prefix", e.options.Limits.Tokens, e.options.Limits.InputBytes)}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIndexUnavailable, err)
	}
	return &QueryVector{Values: values, Fingerprint: e.options.Fingerprint}, nil
}

func (e *Engine) getModel(ctx context.Context) (Embedder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.modelMu.Lock()
	if e.modelClosed || e.ctx.Err() != nil || e.options.InitializationError != nil {
		e.modelMu.Unlock()
		return nil, ErrIndexUnavailable
	}
	if e.model != nil {
		model := e.model
		e.modelMu.Unlock()
		return model, nil
	}
	if e.loading == nil {
		if time.Now().Before(e.modelRetry) {
			e.modelMu.Unlock()
			return nil, ErrIndexUnavailable
		}
		e.loading = make(chan struct{})
		e.modelUsers.Go(e.loadModel)
	}
	loading := e.loading
	e.modelMu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.ctx.Done():
		return nil, ErrIndexUnavailable
	case <-loading:
	}
	e.modelMu.Lock()
	defer e.modelMu.Unlock()
	if e.model == nil || e.ctx.Err() != nil {
		return nil, ErrIndexUnavailable
	}
	return e.model, nil
}

func (e *Engine) loadModel() {
	model, err := e.options.OpenEmbedder()
	e.modelMu.Lock()
	defer e.modelMu.Unlock()
	if err != nil {
		e.modelError = modelUnavailable
		e.modelFailures = min(e.modelFailures+1, 6)
		e.modelRetry = time.Now().Add(time.Duration(min(1<<e.modelFailures, 60)) * time.Second)
		e.options.Log.Error("opening the embedding model failed", "reason", err)
	} else {
		e.model = model
		e.modelError = ""
		e.modelFailures = 0
	}
	close(e.loading)
	e.loading = nil
}

// embed reports inference failures in Status until inference works again. A
// refused input or a cancelled request says nothing about the model.
func (e *Engine) embed(ctx context.Context, model Embedder, text string, query bool) ([]float32, error) {
	vector, err := model.Embed(ctx, text, query)
	if ctx.Err() != nil || errors.Is(err, ErrModelInput) {
		return vector, err
	}
	e.modelMu.Lock()
	report := false
	if err != nil {
		report = e.modelError != inferenceUnavailable
		e.modelError = inferenceUnavailable
	} else if e.modelError == inferenceUnavailable {
		e.modelError = ""
	}
	e.modelMu.Unlock()
	if report {
		e.options.Log.Error("embedding inference failed", "reason", err)
	}
	return vector, err
}

func (e *Engine) run() {
	defer close(e.done)
	var reported string
	for e.ctx.Err() == nil {
		worked, err := e.work()
		if e.ctx.Err() != nil {
			return
		}
		// A model that does not load has its own status and retry delay.
		if errors.Is(err, ErrIndexUnavailable) {
			err = nil
		}
		message := ""
		if err != nil {
			message = "search index unavailable"
			if err.Error() != reported {
				e.options.Log.Error("indexing failed", "reason", err)
				reported = err.Error()
			}
		} else {
			reported = ""
		}
		e.mu.Lock()
		e.indexError = message
		e.mu.Unlock()
		if worked {
			continue
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-e.ctx.Done():
		case <-e.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// work embeds the entries that are due and reports whether there were any.
func (e *Engine) work() (bool, error) {
	if e.options.InitializationError != nil {
		return false, e.options.InitializationError
	}
	ready, err := e.store.IndexReady(e.ctx, e.options.Fingerprint)
	if err != nil {
		return false, err
	}
	e.mu.Lock()
	e.ready = ready
	e.mu.Unlock()
	due, err := e.store.IndexWork(e.ctx, e.options.Fingerprint, max(1, min(e.options.Concurrency(), maxConcurrency)))
	if err != nil || len(due) == 0 {
		return false, err
	}
	model, err := e.getModel(e.ctx)
	if err != nil {
		return false, err
	}
	failures := make([]error, len(due))
	var entries sync.WaitGroup
	for i, item := range due {
		entries.Go(func() {
			result := e.embedEntry(model, item)
			if failures[i] = e.ctx.Err(); failures[i] == nil {
				failures[i] = e.store.SaveIndex(e.ctx, result)
			}
		})
	}
	entries.Wait()
	err = errors.Join(failures...)
	return err == nil, err
}

func (e *Engine) embedEntry(model Embedder, work IndexWork) IndexResult {
	result := IndexResult{Work: work}
	if !e.options.SupportsLanguage(work.Language) {
		result.Failure, result.Permanent = "the embedding model does not cover the entry's language", true
		return result
	}
	chunks, err := ChunkText(e.ctx, model, e.options.Limits, work.Title, work.MediaType, work.Text)
	for _, chunk := range chunks {
		var vector []float32
		if vector, err = e.embed(e.ctx, model, EmbeddingText(work.Title, work.Text[chunk.Start:chunk.End]), false); err != nil {
			break
		}
		result.Passages = append(result.Passages, EmbeddedPassage{Chunk: chunk, Vector: vector})
	}
	if err != nil {
		result.Passages = nil
		result.Failure = "embedding the entry failed"
		if errors.Is(err, ErrModelInput) {
			result.Failure, result.Permanent = "the entry's title or content does not fit the embedding model", true
		}
		if e.ctx.Err() == nil {
			e.options.Log.Error("embedding an entry failed", "entry", work.Entry, "reason", err)
		}
	}
	return result
}
