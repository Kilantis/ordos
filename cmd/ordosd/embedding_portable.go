//go:build !native

package main

import "code.kilantis.com/ordos/internal/corpus"

// embeddingModel reports that a portable build has no model: it searches by
// words only.
func (s *server) embeddingModel() (corpus.EngineOptions, bool) { return corpus.EngineOptions{}, false }
