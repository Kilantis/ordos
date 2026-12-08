package corpus

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const inferenceUnavailable = "embedding inference unavailable"

type DiskUsage struct {
	IndexBytes int64     `json:"indexBytes"`
	ModelBytes int64     `json:"modelBytes"`
	MeasuredAt time.Time `json:"measuredAt"`
	Error      string    `json:"error,omitempty"`
}

// DiskUsage measures allocated files only on authenticated status requests.
func (e *Engine) DiskUsage(ctx context.Context) DiskUsage {
	e.diskMu.Lock()
	defer e.diskMu.Unlock()
	if time.Since(e.disk.MeasuredAt) < 30*time.Second {
		return e.disk
	}
	request := ctx
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	usage := DiskUsage{MeasuredAt: time.Now().UTC()}
	var err error
	usage.IndexBytes, err = allocatedBytes(ctx, e.indexPath())
	if err == nil {
		usage.ModelBytes, err = allocatedBytes(ctx, e.options.ModelDirectory)
	}
	if err != nil {
		usage.Error = "disk usage measurement unavailable"
	}
	if request.Err() != nil {
		return usage
	}
	e.disk = usage
	return usage
}

func allocatedBytes(ctx context.Context, root string) (int64, error) {
	if root == "" {
		return 0, nil
	}
	var bytes int64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			bytes += stat.Blocks * 512
		}
		return nil
	})
	return bytes, err
}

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
		e.options.Log.Error("entry embedding inference failed", "reason", err)
	}
	return vector, err
}
