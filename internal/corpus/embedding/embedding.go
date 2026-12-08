//go:build native

// Package embedding runs the bundled multilingual E5 model in the server process.
package embedding

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/native"
	ort "github.com/yalue/onnxruntime_go"
)

const Dimensions = 384
const MaxTokens = 512
const MaxInputBytes = 16 * 1024

// ONNX Runtime's Go binding owns one process-wide environment. Keep it alive
// until every session is closed; no session may race environment destruction.
var runtimeState struct {
	sync.Mutex
	path       string
	references int
}

type Model struct {
	mu        sync.RWMutex
	tokenizer *native.Handle
	session   *ort.DynamicAdvancedSession
	slots     chan struct{}
}

type Encoding struct {
	Tokens  int      `json:"tokens"`
	IDs     []int64  `json:"ids"`
	Mask    []int64  `json:"mask"`
	Types   []int64  `json:"types"`
	Offsets [][2]int `json:"offsets"`
}

type Paths struct{ Model, Tokenizer, Runtime string }

func Open(paths Paths, threads, concurrency int) (*Model, error) {
	if threads < 1 || threads > 256 || concurrency < 1 || concurrency > 256 {
		return nil, errors.New("embedding thread and concurrency limits must be between 1 and 256")
	}
	tokenizer, err := native.Open(2, map[string]string{"path": paths.Tokenizer})
	if err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	if err := acquireRuntime(paths.Runtime); err != nil {
		_ = tokenizer.Close()
		return nil, err
	}
	session, err := openSession(paths.Model, threads)
	if err != nil {
		_ = tokenizer.Close()
		_ = releaseRuntime()
		return nil, err
	}
	return &Model{tokenizer: tokenizer, session: session, slots: make(chan struct{}, concurrency)}, nil
}

func acquireRuntime(path string) error {
	runtimeState.Lock()
	defer runtimeState.Unlock()
	if runtimeState.references > 0 {
		if runtimeState.path != path {
			return errors.New("another embedding runtime is already loaded")
		}
	} else {
		// Disable the uploader before loading ORT, whose POSIX constructor can
		// initialize telemetry before the per-environment API is available.
		if err := os.Setenv("ORT_DISABLE_TELEMETRY", "1"); err != nil {
			return err
		}
		ort.SetSharedLibraryPath(path)
		if err := ort.InitializeEnvironment(); err != nil {
			return fmt.Errorf("embedding runtime: %w", err)
		}
		if err := ort.DisableTelemetry(); err != nil {
			_ = ort.DestroyEnvironment()
			return fmt.Errorf("disable embedding telemetry: %w", err)
		}
		runtimeState.path = path
	}
	runtimeState.references++
	return nil
}

func releaseRuntime() error {
	runtimeState.Lock()
	defer runtimeState.Unlock()
	runtimeState.references--
	if runtimeState.references == 0 {
		runtimeState.path = ""
		return ort.DestroyEnvironment()
	}
	return nil
}

func openSession(path string, threads int) (*ort.DynamicAdvancedSession, error) {
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer options.Destroy()
	for _, apply := range []func() error{
		func() error { return options.SetIntraOpNumThreads(threads) },
		func() error { return options.SetInterOpNumThreads(1) },
		func() error { return options.SetExecutionMode(ort.ExecutionModeSequential) },
		func() error { return options.SetCpuMemArena(false) },
		func() error { return options.AddSessionConfigEntry("session.intra_op.allow_spinning", "0") },
		func() error { return options.AddSessionConfigEntry("session.inter_op.allow_spinning", "0") },
	} {
		if err := apply(); err != nil {
			return nil, err
		}
	}
	return ort.NewDynamicAdvancedSession(path, []string{"input_ids", "attention_mask", "token_type_ids"}, []string{"last_hidden_state"}, options)
}

func (m *Model) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session == nil {
		return nil
	}
	err := errors.Join(m.session.Destroy(), m.tokenizer.Close(), releaseRuntime())
	m.session = nil
	return err
}

// Encode returns only Tokens when the token budget is exceeded, so a chunker
// can reduce its window without receiving oversized token arrays.
func (m *Model) Encode(ctx context.Context, text string) (Encoding, error) {
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return Encoding{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return Encoding{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.session == nil {
		return Encoding{}, errors.New("embedding model is closed")
	}
	return m.encode(text, true)
}

func (m *Model) encode(text string, offsets bool) (Encoding, error) {
	if len(text) > MaxInputBytes {
		return Encoding{}, fmt.Errorf("%w: maximum %d UTF-8 bytes including prefix", corpus.ErrModelInput, MaxInputBytes)
	}
	var encoding Encoding
	err := m.tokenizer.Call(map[string]any{"text": text, "max_tokens": MaxTokens, "offsets": offsets}, &encoding)
	return encoding, err
}

// Embed adds the model's trained retrieval prefix. It refuses oversized input;
// callers must chunk entries or reformulate queries rather than lose tokens.
func (m *Model) Embed(ctx context.Context, text string, query bool) ([]float32, error) {
	prefix := "passage: "
	if query {
		prefix = "query: "
	}
	if len(text) > MaxInputBytes-len(prefix) {
		return nil, fmt.Errorf("%w: maximum %d UTF-8 bytes including prefix", corpus.ErrModelInput, MaxInputBytes)
	}

	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.session == nil {
		return nil, errors.New("embedding model is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	encoded, err := m.encode(prefix+text, false)
	if err != nil {
		return nil, err
	}
	if encoded.Tokens > MaxTokens {
		return nil, fmt.Errorf("%w: %d tokens; maximum %d including prefix", corpus.ErrModelInput, encoded.Tokens, MaxTokens)
	}
	n := len(encoded.IDs)
	if n == 0 || len(encoded.Mask) != n || len(encoded.Types) != n {
		return nil, errors.New("invalid tokenizer output")
	}
	var inputs []ort.Value
	defer func() {
		for _, input := range inputs {
			_ = input.Destroy()
		}
	}()
	for _, values := range [][]int64{encoded.IDs, encoded.Mask, encoded.Types} {
		tensor, err := ort.NewTensor(ort.NewShape(1, int64(n)), values)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, tensor)
	}
	outputs := make([]ort.Value, 1)
	defer func() {
		for _, output := range outputs {
			if output != nil {
				_ = output.Destroy()
			}
		}
	}()
	if err := m.session.Run(inputs, outputs); err != nil {
		return nil, fmt.Errorf("embedding inference: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tensor, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return nil, errors.New("unexpected embedding output type")
	}
	shape := tensor.GetShape()
	if len(shape) != 3 || shape[0] != 1 || shape[1] != int64(n) || shape[2] != Dimensions {
		return nil, errors.New("unexpected embedding output shape")
	}
	return meanPool(tensor.GetData(), encoded.Mask)
}

func meanPool(hidden []float32, mask []int64) ([]float32, error) {
	sums := make([]float64, Dimensions)
	var count float64
	for token, included := range mask {
		if included == 0 {
			continue
		}
		count++
		for dim := range sums {
			sums[dim] += float64(hidden[token*Dimensions+dim])
		}
	}
	if count == 0 {
		return nil, errors.New("empty embedding output")
	}
	var norm float64
	for i := range sums {
		sums[i] /= count
		norm += sums[i] * sums[i]
	}
	norm = math.Sqrt(norm)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, errors.New("invalid embedding output")
	}
	result := make([]float32, Dimensions)
	for i := range result {
		result[i] = float32(sums[i] / norm)
	}
	return result, nil
}

func (m *Model) Tokenize(ctx context.Context, text string) (corpus.Tokens, error) {
	encoded, err := m.Encode(ctx, text)
	return corpus.Tokens{Count: encoded.Tokens, Offsets: encoded.Offsets}, err
}
