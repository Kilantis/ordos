//go:build native

package main

import (
	"path/filepath"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/embedding"
)

// embeddingModel describes the model bundled with this build.
func (s *server) embeddingModel() (corpus.EngineOptions, bool) {
	directory := under(s.dir, s.settings.DataDirectory)
	options := corpus.EngineOptions{ModelDirectory: filepath.Join(directory, "models")}
	manifest, err := embedding.BundledManifest()
	if err != nil {
		options.InitializationError = err
		return options, true
	}
	options.Model = manifest.Model
	options.Languages = manifest.Languages
	options.Fingerprint = manifest.Fingerprint + ":" + corpus.IndexFormatVersion
	options.Limits = corpus.ModelLimits{Tokens: manifest.MaxTokens, InputBytes: manifest.MaxInputBytes, Overlap: manifest.OverlapTokens, PassagePrefix: manifest.DocumentPrefix}
	options.SupportsLanguage = manifest.Supports
	options.OpenEmbedder = func() (corpus.Embedder, error) {
		paths, _, err := embedding.Prepare(directory)
		if err != nil {
			return nil, err
		}
		return embedding.Open(paths, s.settings.Embedding.Threads, 256)
	}
	return options, true
}
