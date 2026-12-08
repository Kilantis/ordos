package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// ReadRange opens only the requested bytes. Length -1 reads to EOF; zero reads
// no bytes. The returned size describes the selected range, not the full object.
// Callers that need a pinned version must supply an immutable storage key.
func (f *Files) ReadRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if _, err := Key(key); err != nil {
		return nil, 0, err
	}
	if offset < 0 || length < -1 {
		return nil, 0, fmt.Errorf("offset must be nonnegative and length at least -1")
	}
	content, size, err := f.backend.GetRange(ctx, key, offset, length)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, fmt.Errorf("key %s: %w", key, ErrNotFound)
		}
		return nil, 0, err
	}
	return &rangeReader{ctx: ctx, sizedReader: sizedReader{source: content, key: key, size: size}}, size, nil
}

type rangeReader struct {
	ctx context.Context
	sizedReader
}

func (r *rangeReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.sizedReader.Read(data)
}
