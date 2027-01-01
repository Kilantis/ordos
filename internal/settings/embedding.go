package settings

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// Embedding configures the embedding model. Every search index shares it.
type Embedding struct {
	Threads int
}

func (r *configReader) readEmbedding(node *yaml.Node) Embedding {
	settings := Embedding{Threads: 1}
	threads := r.readFields(node, "embedding", "embedding model settings", "threads")["threads"]
	if blank(threads) {
		return settings
	}
	const where, want = "embedding.threads", "an integer from 1 to 256"
	faults := len(r.faults)
	settings.Threads = r.readNumber(threads, where, want)
	if len(r.faults) == faults && (settings.Threads < 1 || settings.Threads > 256) {
		r.refuse(where, want, strconv.Itoa(settings.Threads))
	}
	return settings
}
