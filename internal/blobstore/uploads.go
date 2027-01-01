package blobstore

import (
	"context"
	"fmt"
	"strings"
)

// IncompleteUploadsPage visits at most limit upload records and returns their
// distinct keys. Its exclusive cursor remains valid after those keys are removed.
func (f *Files) IncompleteUploadsPage(ctx context.Context, prefix, after string, limit int) ([]string, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if _, err := Key(prefix); err != nil {
		return nil, "", err
	}
	if limit < 1 || limit > 1000 {
		return nil, "", fmt.Errorf("listing limit must be from 1 to 1000")
	}
	if after != "" {
		if _, err := Key(after); err != nil {
			return nil, "", err
		}
		if !strings.HasPrefix(after, prefix+"/") {
			return nil, "", fmt.Errorf("cursor is outside prefix %s", prefix)
		}
	}
	keys, next, err := f.bucket.IncompleteUploadsPage(ctx, prefix, after, limit)
	if err != nil {
		return nil, "", err
	}
	previous := after
	for _, key := range keys {
		if _, err := Key(key); err != nil || key <= previous || !strings.HasPrefix(key, prefix+"/") {
			return nil, "", fmt.Errorf("incomplete upload listing is invalid")
		}
		previous = key
	}
	return keys, next, nil
}

// IncompleteUploads lists unfinished multipart uploads under a prefix.
func (f *Files) IncompleteUploads(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := Key(prefix); err != nil {
		return nil, err
	}
	keys, err := f.bucket.IncompleteUploads(ctx, prefix)
	if err != nil {
		return nil, err
	}
	valid := keys[:0]
	for _, key := range keys {
		if _, err := Key(key); err == nil && (key == prefix || strings.HasPrefix(key, prefix+"/")) {
			valid = append(valid, key)
		}
	}
	return valid, nil
}

// RemoveIncompleteUploads discards unfinished uploads for one key. The caller
// must first exclude active writers; this method does not acquire ownership.
func (f *Files) RemoveIncompleteUploads(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := Key(key); err != nil {
		return err
	}
	return f.bucket.RemoveIncompleteUploads(ctx, key)
}
