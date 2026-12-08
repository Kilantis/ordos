package bucket

import (
	"context"
	"fmt"

	"github.com/minio/minio-go/v7"
)

func (s *Store) IncompleteUploadsPage(ctx context.Context, prefix, after string, limit int) ([]string, string, error) {
	page, err := (minio.Core{Client: s.client}).ListMultipartUploads(ctx, s.name, prefix+"/", after, "", "", limit)
	if err != nil {
		return nil, "", fmt.Errorf("listing incomplete uploads: %w", storeRefusal(err))
	}
	keys := make([]string, 0, len(page.Uploads))
	for _, upload := range page.Uploads {
		if len(keys) == 0 || keys[len(keys)-1] != upload.Key {
			keys = append(keys, upload.Key)
		}
	}
	var next string
	if page.IsTruncated && len(keys) != 0 {
		// Removing a key removes every upload for it. A key-only cursor skips
		// remaining upload IDs for that same key on the next page.
		next = keys[len(keys)-1]
	}
	return keys, next, nil
}

func (s *Store) IncompleteUploads(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	for upload := range s.client.ListIncompleteUploads(ctx, s.name, prefix+"/", true) {
		if upload.Err != nil {
			return nil, fmt.Errorf("listing incomplete uploads: %w", storeRefusal(upload.Err))
		}
		keys = append(keys, upload.Key)
	}
	return keys, nil
}

func (s *Store) RemoveIncompleteUploads(ctx context.Context, key string) error {
	if err := s.client.RemoveIncompleteUpload(ctx, s.name, key); err != nil {
		return fmt.Errorf("removing incomplete upload %s: %w", key, storeRefusal(err))
	}
	return nil
}
