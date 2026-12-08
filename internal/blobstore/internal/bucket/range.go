package bucket

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/minio/minio-go/v7"
)

func (s *Store) GetRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	if offset < 0 || length < -1 {
		return nil, 0, fmt.Errorf("reading %s: invalid range", key)
	}
	if length == 0 {
		return s.emptyRange(ctx, key, offset, false)
	}
	options := minio.GetObjectOptions{}
	if length > 0 {
		end := offset + min(length-1, math.MaxInt64-offset)
		options.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))
	} else {
		options.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	body, info, headers, err := (minio.Core{Client: s.client}).GetObject(ctx, s.name, key, options)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "InvalidRange" {
			return s.emptyRange(ctx, key, offset, true)
		}
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	var first, last, total int64
	n, parseErr := fmt.Sscanf(headers.Get("Content-Range"), "bytes %d-%d/%d", &first, &last, &total)
	if parseErr != nil || n != 3 || first != offset || last < first || last >= total || info.Size != last-first+1 || (length > 0 && info.Size > length) {
		body.Close()
		return nil, 0, fmt.Errorf("reading %s: server returned an invalid byte range", key)
	}
	selected := total - offset
	if length > 0 {
		selected = min(selected, length)
	}
	if info.Size != selected {
		body.Close()
		return nil, 0, fmt.Errorf("reading %s: server returned an invalid byte range", key)
	}
	return hidingReader{body}, info.Size, nil
}

func (s *Store) emptyRange(ctx context.Context, key string, offset int64, requireEOF bool) (io.ReadCloser, int64, error) {
	info, err := s.client.StatObject(ctx, s.name, key, minio.StatObjectOptions{})
	if err != nil {
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	if offset > info.Size {
		return nil, 0, fmt.Errorf("reading %s: offset exceeds object size", key)
	}
	if requireEOF && offset != info.Size {
		return nil, 0, fmt.Errorf("reading %s: server rejected a valid byte range", key)
	}
	return io.NopCloser(strings.NewReader("")), 0, nil
}
