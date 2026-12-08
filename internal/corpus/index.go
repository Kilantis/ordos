package corpus

import "context"

const IndexFormatVersion = "chunks-1:index-1"

type Point struct {
	ID      uint64    `json:"id"`
	Vector  []float32 `json:"vector"`
	Payload Payload   `json:"payload"`
}

type Payload struct {
	Scope      string `json:"scope"`
	Key        string `json:"key"`
	SourceName string `json:"sourceName"`
	Language   string `json:"language"`
}

type Hit struct {
	ID    uint64  `json:"id"`
	Score float32 `json:"score"`
}

type Index interface {
	Upsert(context.Context, []Point) error
	Delete(context.Context, []uint64) error
	SetPayload(context.Context, []uint64, Payload) error
	Search(ctx context.Context, vector []float32, filter Filter, sources, languages []string, limit int) ([]Hit, error)
	Flush() error
	Optimize() (bool, error)
	Close() error
}

type Tokens struct {
	Count   int
	Offsets [][2]int
}

type Embedder interface {
	Tokenize(context.Context, string) (Tokens, error)
	Embed(context.Context, string, bool) ([]float32, error)
	Close() error
}

type ModelLimits struct {
	Tokens, InputBytes, Overlap int
	PassagePrefix               string
}

type Span struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

type Chunk struct {
	Span
	Section string `json:"section"`
}

type Excerpt struct {
	Chunk
	Passage string `json:"passage"`
	Text    string `json:"text"`
}
