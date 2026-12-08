//go:build native

package main

import (
	"context"
	"path/filepath"
	"sync"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/edge"
	"code.kilantis.com/ordos/internal/corpus/embedding"
	"code.kilantis.com/ordos/internal/settings"
)

// startIndexes opens separate knowledge and memory indexes because each store
// allocates its own point IDs. Both engines share the same embedding model to
// avoid loading it twice.
func (s *server) startIndexes(ctx context.Context) error {
	manifest, manifestErr := embedding.BundledManifest()
	embedder := &sharedEmbedder{open: func() (corpus.Embedder, error) {
		paths, _, err := embedding.Prepare(under(s.dir, s.settings.DataDirectory))
		if err != nil {
			return nil, err
		}
		return embedding.Open(paths, s.settings.Embedding.Threads, 256)
	}}
	s.embedder = embedder

	engineOptions := func(index settings.Index, concurrency func(configuration.Settings) int) corpus.EngineOptions {
		options := corpus.EngineOptions{
			ModelDirectory: filepath.Join(under(s.dir, s.settings.DataDirectory), "models"),
			Path:           under(s.dir, index.IndexPath), SearchConcurrency: index.SearchThreads, Log: s.log,
			Concurrency:         func() int { return concurrency(*s.runtimeSettings.current.Load()) },
			InitializationError: manifestErr,
		}
		if manifestErr != nil {
			return options
		}
		options.Model = manifest.Model
		options.Languages = manifest.Languages
		options.Fingerprint = manifest.Fingerprint + ":" + corpus.IndexFormatVersion
		options.Limits = corpus.ModelLimits{Tokens: manifest.MaxTokens, InputBytes: manifest.MaxInputBytes, Overlap: manifest.OverlapTokens, PassagePrefix: manifest.DocumentPrefix}
		options.SupportsLanguage = manifest.Supports
		options.OpenIndex = func(path string) (corpus.Index, error) {
			return edge.Open(path, manifest.Dimensions, index.SearchThreads)
		}
		options.OpenEmbedder = embedder.borrow
		return options
	}

	var err error
	s.knowledgeEngine, err = corpus.NewEngine(ctx, s.knowledge, engineOptions(s.settings.Knowledge,
		func(c configuration.Settings) int { return c.KnowledgeIndexConcurrency }))
	if err != nil {
		return err
	}
	s.memoryEngine, err = corpus.NewEngine(ctx, s.memories, engineOptions(s.settings.Memory,
		func(c configuration.Settings) int { return c.MemoryIndexConcurrency }))
	return err
}

// sharedEmbedder loads one model for both engines. Their handles ignore Close;
// the server closes the shared model after both engines stop.
type sharedEmbedder struct {
	mu    sync.Mutex
	open  func() (corpus.Embedder, error)
	model corpus.Embedder
}

type borrowedEmbedder struct{ corpus.Embedder }

func (borrowedEmbedder) Close() error { return nil }

func (s *sharedEmbedder) borrow() (corpus.Embedder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.model == nil {
		model, err := s.open()
		if err != nil {
			return nil, err
		}
		s.model = model
	}
	return borrowedEmbedder{s.model}, nil
}

func (s *sharedEmbedder) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.model == nil {
		return nil
	}
	model := s.model
	s.model = nil
	return model.Close()
}
