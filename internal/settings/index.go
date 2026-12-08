package settings

import (
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Index configures the search index of one stored-text resource.
type Index struct {
	IndexPath     string
	SearchThreads int
}

// Embedding configures the embedding model the knowledge and memory indexes
// share: it is loaded once.
type Embedding struct {
	Threads int
}

// readIndex reads the knowledge or memory section. Its index directory
// defaults to one named after the section under the data directory.
func (r *configReader) readIndex(node *yaml.Node, section, dataDirectory string) Index {
	settings := Index{IndexPath: filepath.Join(dataDirectory, section), SearchThreads: 2}
	if blank(node) {
		return settings
	}
	fields := r.readFields(node, section, section+" index settings", "index-path", "search-threads")
	if !blank(fields["index-path"]) {
		if value := r.readText(fields["index-path"], section+".index-path", "a directory path"); value != "" {
			settings.IndexPath = value
		}
	}
	settings.SearchThreads = r.readThreads(fields["search-threads"], section+".search-threads", 2)
	return settings
}

func (r *configReader) readEmbedding(node *yaml.Node) Embedding {
	settings := Embedding{Threads: 1}
	if blank(node) {
		return settings
	}
	fields := r.readFields(node, "embedding", "embedding model settings", "threads")
	settings.Threads = r.readThreads(fields["threads"], "embedding.threads", 1)
	return settings
}

func (r *configReader) readThreads(node *yaml.Node, where string, fallback int) int {
	if blank(node) {
		return fallback
	}
	count := len(r.faults)
	value := r.readNumber(node, where, "an integer from 1 to 256")
	if len(r.faults) == count && (value < 1 || value > 256) {
		r.refuse(where, "an integer from 1 to 256", strconv.Itoa(value))
	}
	return value
}
