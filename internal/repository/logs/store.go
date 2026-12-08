// Package logs stores completed attempt logs outside the execution database.
package logs

import (
	"context"
	"fmt"
	"io"
	"strings"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/execution"
)

type Store struct {
	files   *blobstore.Files
	attempt string
}

func NewStore(files *blobstore.Files, attempt string) *Store {
	return &Store{files: files, attempt: attempt}
}

// Keep the original address format so archived logs remain readable.
func address(attempt string) (string, error) {
	if attempt == "" || strings.Contains(attempt, "/") {
		return "", fmt.Errorf("invalid log attempt identifier %q", attempt)
	}
	return blobstore.Key("log/" + attempt)
}
func (s *Store) Archive(ctx context.Context, content io.Reader, size int64) error {
	key, err := address(s.attempt)
	if err != nil {
		return err
	}
	if err = s.files.Write(ctx, key, content, size); err != nil {
		return fmt.Errorf("archive attempt %s log: %w", s.attempt, err)
	}
	return nil
}
func (s *Store) ReadArchive(ctx context.Context) (io.ReadCloser, error) {
	key, err := address(s.attempt)
	if err != nil {
		return nil, err
	}
	content, _, err := s.files.Read(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read archived attempt %s log: %w", s.attempt, err)
	}
	return content, nil
}

// RemoveAttempts returns the log addresses that could not be removed.
func RemoveAttempts(ctx context.Context, files *blobstore.Files, attempts []string) ([]string, error) {
	keys := make([]string, 0, len(attempts))
	for _, attempt := range attempts {
		key, err := address(attempt)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	var remaining []string
	for _, key := range keys {
		if err := files.Delete(ctx, key); err != nil {
			remaining = append(remaining, key)
		}
	}
	return remaining, nil
}

var _ execution.LogArchive = (*Store)(nil)
