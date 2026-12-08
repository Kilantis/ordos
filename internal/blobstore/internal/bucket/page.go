package bucket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/minio/minio-go/v7"
)

// Stat reports an existing key's size and last-write time with one HEAD
// request, without transferring its content.
func (s *Store) Stat(ctx context.Context, key string) (int64, time.Time, error) {
	info, err := s.client.StatObject(ctx, s.name, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	return info.Size, info.LastModified, nil
}

func (s *Store) KeysPage(ctx context.Context, prefix, after string, limit int) ([]string, error) {
	keys := []string{}
	if after == "" {
		if _, err := s.client.StatObject(ctx, s.name, prefix, minio.StatObjectOptions{}); err == nil {
			keys = append(keys, prefix)
		} else if cause := storeRefusal(err); !errors.Is(cause, fs.ErrNotExist) {
			return nil, fmt.Errorf("listing prefix %s: %w", prefix, cause)
		}
	}
	if len(keys) == limit {
		return keys, nil
	}
	for object := range s.client.ListObjectsIter(ctx, s.name, minio.ListObjectsOptions{Prefix: prefix + "/", StartAfter: after, Recursive: true, MaxKeys: limit - len(keys)}) {
		if object.Err != nil {
			return nil, fmt.Errorf("listing prefix %s: %w", prefix, storeRefusal(object.Err))
		}
		keys = append(keys, object.Key)
		if len(keys) == limit {
			break
		}
	}
	return keys, nil
}
