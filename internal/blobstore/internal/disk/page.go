package disk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.etcd.io/bbolt"
)

// Stat opens the key like Get, but reads only its size and modification time
// before closing it, so callers checking many keys do not each transfer content.
func (s *Store) Stat(_ context.Context, key string) (int64, time.Time, error) {
	file, _, err := s.open(key)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	return info.Size(), info.ModTime(), nil
}

func (s *Store) KeysPage(ctx context.Context, prefix, after string, limit int) ([]string, error) {
	s.commitMu.RLock()
	defer s.commitMu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keys := []string{}
	err := s.keys.View(func(tx *bbolt.Tx) error {
		cursor := tx.Bucket(keysBucket).Cursor()
		if after == "" {
			if key, _ := cursor.Seek([]byte(prefix)); string(key) == prefix {
				keys = append(keys, prefix)
			}
		}
		start := prefix + "/"
		if after > start {
			start = after
		}
		for key, _ := cursor.Seek([]byte(start)); key != nil && strings.HasPrefix(string(key), prefix+"/"); key, _ = cursor.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(keys) == limit {
				break
			}
			if string(key) > after {
				keys = append(keys, string(key))
			}
		}
		return nil
	})
	if err != nil {
		return nil, hiddenRefusal{message: "cannot read key index", cause: err}
	}
	return keys, nil
}
