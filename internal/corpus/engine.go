package corpus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

var errModelLoading = errors.New("embedding model unavailable")

type EngineOptions struct {
	InitializationError error
	Path                string
	ModelDirectory      string
	SearchConcurrency   int
	Model               string
	Fingerprint         string
	Limits              ModelLimits
	Languages           []string
	SupportsLanguage    func(string) bool
	OpenIndex           func(string) (Index, error)
	OpenEmbedder        func() (Embedder, error)
	Concurrency         func() int
	Log                 *slog.Logger
}

type EngineStatus struct {
	Languages   []string `json:"languages,omitempty"`
	Available   bool     `json:"available"`
	Ready       bool     `json:"ready"`
	Error       string   `json:"error,omitempty"`
	Model       string   `json:"model,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
}

// Engine owns the one native index and its durable SQLite queue for this project.
type Engine struct {
	searchSlots   chan struct{}
	diskMu        sync.Mutex
	disk          DiskUsage
	store         IndexStore
	options       EngineOptions
	ctx           context.Context
	cancel        context.CancelFunc
	wake          chan struct{}
	done          chan struct{}
	mu            sync.RWMutex
	index         Index
	ready         bool
	restart       bool
	indexError    string
	lock          *os.File
	modelMu       sync.Mutex
	model         Embedder
	loading       chan struct{}
	modelError    string
	modelRetry    time.Time
	modelFailures uint
	modelClosed   bool
	load          sync.WaitGroup
	closeOnce     sync.Once
	closeError    error
}

func NewEngine(ctx context.Context, store IndexStore, options EngineOptions) (*Engine, error) {
	if store == nil || options.Path == "" || options.Concurrency == nil || options.InitializationError == nil && (options.Fingerprint == "" || options.OpenIndex == nil || options.OpenEmbedder == nil || options.SupportsLanguage == nil) {
		return nil, errors.New("incomplete entry engine configuration")
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	if options.SearchConcurrency == 0 {
		options.SearchConcurrency = 2
	}
	if options.SearchConcurrency < 1 || options.SearchConcurrency > 256 {
		return nil, errors.New("search concurrency must be between 1 and 256")
	}
	options.Languages = slices.Clone(options.Languages)
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{store: store, options: options, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), searchSlots: make(chan struct{}, options.SearchConcurrency)}
	go e.run()
	return e, nil
}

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
	status := EngineStatus{Available: true, Ready: e.ready && !e.restart, Error: e.indexError, Model: e.options.Model, Fingerprint: e.options.Fingerprint, Languages: slices.Clone(e.options.Languages)}
	e.mu.RUnlock()
	e.modelMu.Lock()
	if status.Error == "" {
		status.Error = e.modelError
	}
	e.modelMu.Unlock()
	if status.Error != "" {
		status.Ready = false
	}
	return status
}

func (e *Engine) Close() error {
	e.closeOnce.Do(func() {
		e.cancel()
		<-e.done
		e.modelMu.Lock()
		e.modelClosed = true
		e.modelMu.Unlock()
		e.load.Wait()
		e.modelMu.Lock()
		if e.model != nil {
			e.closeError = errors.Join(e.closeError, e.model.Close())
			e.model = nil
		}
		e.modelMu.Unlock()
		e.closeError = errors.Join(e.closeError, e.dropIndex())
		if e.lock != nil {
			e.closeError = errors.Join(e.closeError, e.lock.Close())
		}
	})
	return e.closeError
}

func (e *Engine) getModel(ctx context.Context) (Embedder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.modelMu.Lock()
	if e.modelClosed || e.ctx.Err() != nil {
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
		e.load.Add(1)
		go func() {
			defer e.load.Done()
			model, err := e.options.OpenEmbedder()
			e.modelMu.Lock()
			defer e.modelMu.Unlock()
			if err != nil {
				e.modelError = "embedding model unavailable"
				e.modelFailures = min(e.modelFailures+1, 6)
				e.modelRetry = time.Now().Add(time.Duration(min(1<<e.modelFailures, 60)) * time.Second)
				e.options.Log.Error("opening entry embedding model failed", "reason", err)
			} else if e.modelClosed || e.ctx.Err() != nil {
				_ = model.Close()
			} else {
				e.model = model
				e.modelError = ""
				e.modelFailures = 0
			}
			close(e.loading)
			e.loading = nil
		}()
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
	if e.model == nil {
		return nil, ErrIndexUnavailable
	}
	return e.model, nil
}

func (e *Engine) run() {
	defer close(e.done)
	var lastError string
	for e.ctx.Err() == nil {
		delay := 2 * time.Second
		err := e.ensureIndex()
		if err == nil {
			var worked bool
			worked, err = e.process()
			if err == nil {
				lastError = ""
				if worked {
					continue
				}
			}
		}
		if err != nil && e.ctx.Err() == nil {
			if err.Error() != lastError {
				e.options.Log.Error("entry indexing failed", "reason", err)
				lastError = err.Error()
			}
			if !errors.Is(err, errModelLoading) {
				_ = e.dropIndex()
				e.mu.Lock()
				e.indexError = "entry index unavailable"
				e.mu.Unlock()
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-e.ctx.Done():
			timer.Stop()
			return
		case <-e.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (e *Engine) dropIndex() error {
	e.mu.Lock()
	index := e.index
	e.index = nil
	e.ready = false
	e.mu.Unlock()
	if index != nil {
		return index.Close()
	}
	return nil
}

func (e *Engine) process() (bool, error) {
	work, err := e.store.IndexWork(e.ctx, max(1, min(e.options.Concurrency(), 256)))
	if err != nil {
		return false, err
	}
	if len(work) == 0 {
		snapshot, err := e.store.IndexSnapshot(e.ctx)
		if err != nil {
			return false, err
		}
		ready := !snapshot.Rebuilding && !snapshot.ResetRequested
		if snapshot.Rebuilding {
			ready, err = e.store.FinishRebuild(e.ctx)
		}
		if err == nil {
			e.mu.Lock()
			e.ready = ready
			e.mu.Unlock()
		}
		return false, err
	}

	plans := make([]IndexPlan, len(work))
	preparationErrors := make([]error, len(work))
	var preparation sync.WaitGroup
	for i, item := range work {
		preparation.Go(func() { plans[i], preparationErrors[i] = e.prepare(item) })
	}
	preparation.Wait()
	if err := errors.Join(preparationErrors...); err != nil {
		return false, err
	}
	if err := e.ctx.Err(); err != nil {
		return false, err
	}
	batch, err := e.store.PrepareIndex(e.ctx, plans)
	if err != nil {
		return false, err
	}
	if batch.ID == "" {
		return true, nil
	}
	if err := e.writeMark(batch.Snapshot, batch.ID); err != nil {
		return false, err
	}
	failures, err := e.publish(batch)
	if err != nil {
		return false, err
	}
	if _, err := e.index.Optimize(); err != nil {
		return false, err
	}
	if err := e.index.Flush(); err != nil {
		return false, err
	}
	if err := e.store.CompleteIndex(e.ctx, batch, failures); err != nil {
		return false, err
	}
	batch.Snapshot.Checkpoint++
	return true, e.writeMark(batch.Snapshot, "")
}

func (e *Engine) prepare(work IndexWork) (IndexPlan, error) {
	plan := IndexPlan{Work: work}
	if work.State != Active {
		return plan, nil
	}
	if !e.options.SupportsLanguage(work.Language) {
		plan.Failure = "entry language is not covered by the embedding model"
		plan.Permanent = true
		return plan, nil
	}
	if !work.Force && work.IndexedRevision > 0 && work.Hash == work.IndexedHash {
		plan.Reuse = true
		return plan, nil
	}
	model, err := e.getModel(e.ctx)
	if err != nil {
		return plan, errModelLoading
	}
	plan.Chunks, err = ChunkText(e.ctx, model, e.options.Limits, work.Title, work.MediaType, work.Text)
	if err != nil {
		plan.Failure = "entry embedding failed"
		plan.Permanent = errors.Is(err, ErrModelInput)
		if plan.Permanent {
			plan.Failure = "entry title or content cannot fit the embedding model limits"
		}
		e.options.Log.Error("preparing entry embeddings failed", "entry", work.ID, "reason", err)
	}
	return plan, nil
}

type embeddingPacket struct {
	entry  int
	points []Point
	err    error
}

func (e *Engine) publish(batch IndexBatch) ([]IndexFailure, error) {
	var failures []IndexFailure
	for _, item := range batch.Entries {
		if item.Reuse {
			for ids := item.OldIDs; len(ids) > 0; {
				n := min(len(ids), 4096)
				if err := e.index.SetPayload(e.ctx, ids[:n], item.Work.Payload()); err != nil {
					return nil, err
				}
				ids = ids[n:]
			}
		} else if err := deletePoints(e.ctx, e.index, item.OldIDs); err != nil {
			return nil, err
		}
		if item.Failure != "" {
			failures = append(failures, IndexFailure{Entry: item.Work.ID, Reason: item.Failure, Permanent: item.Permanent})
		}
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	packets := make(chan embeddingPacket, len(batch.Entries))
	var workers sync.WaitGroup
	for i, item := range batch.Entries {
		if item.Reuse || item.Failure != "" || item.Work.State != Active {
			continue
		}
		workers.Go(func() {
			model, err := e.getModel(ctx)
			if err != nil {
				select {
				case packets <- embeddingPacket{entry: i, err: err}:
				case <-ctx.Done():
				}
				return
			}
			for first := 0; first < len(item.Points); {
				end := min(first+256, len(item.Points))
				packet := embeddingPacket{entry: i, points: make([]Point, 0, end-first)}
				for _, point := range item.Points[first:end] {
					vector, err := e.embed(ctx, model, EmbeddingText(item.Work.Title, item.Work.Text[point.Start:point.End]), false)
					if err != nil {
						packet.err = err
						break
					}
					packet.points = append(packet.points, Point{ID: point.ID, Vector: vector, Payload: item.Work.Payload()})
				}
				select {
				case packets <- packet:
				case <-ctx.Done():
					return
				}
				if packet.err != nil {
					return
				}
				first = end
			}
		})
	}
	go func() { workers.Wait(); close(packets) }()
	var writeError error
	for packet := range packets {
		if writeError != nil {
			continue
		}
		if packet.err != nil {
			if errors.Is(packet.err, ErrIndexUnavailable) {
				writeError = packet.err
				cancel()
				continue
			}
			failures = append(failures, IndexFailure{Entry: batch.Entries[packet.entry].Work.ID, Reason: "entry embedding failed", Permanent: errors.Is(packet.err, ErrModelInput)})
			continue
		}
		if len(packet.points) > 0 {
			if err := e.index.Upsert(ctx, packet.points); err != nil {
				writeError = err
				cancel()
			}
		}
	}
	if writeError != nil {
		return nil, writeError
	}
	if err := e.ctx.Err(); err != nil {
		return nil, err
	}
	for _, failure := range failures {
		for _, item := range batch.Entries {
			if item.Work.ID != failure.Entry {
				continue
			}
			ids := make([]uint64, len(item.Points))
			for n, point := range item.Points {
				ids[n] = point.ID
			}
			if err := deletePoints(e.ctx, e.index, ids); err != nil {
				return nil, err
			}
		}
	}
	return failures, nil
}

func deletePoints(ctx context.Context, index Index, ids []uint64) error {
	for len(ids) > 0 {
		n := min(len(ids), 4096)
		if err := index.Delete(ctx, ids[:n]); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

func (e *Engine) indexPath() string { return filepath.Join(e.options.Path, "edge") }

func (e *Engine) unavailable(err error) error {
	return fmt.Errorf("%w: %v", ErrIndexUnavailable, err)
}
