package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/objects"
)

func (c resourceClient) putArchive(ctx context.Context, source, key string, force bool) (objects.Object, error) {
	var empty objects.Object
	if !(strings.HasSuffix(key, ".tar") || strings.HasSuffix(key, ".tar.gz")) {
		return empty, errors.New("--archive requires a destination ending in .tar or .tar.gz")
	}
	state, err := filepath.Abs(objectStateDirectory())
	if err != nil {
		return empty, err
	}
	if err := checkParents(filepath.Join(state, "archive")); err != nil {
		return empty, err
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		return empty, err
	}
	file, err := os.CreateTemp(state, "archive-*")
	if err != nil {
		return empty, err
	}
	defer os.Remove(file.Name())
	err = archive.Pack(ctx, file, source, strings.HasSuffix(key, ".gz"), state)
	closeErr := file.Close()
	if err != nil {
		return empty, err
	}
	if closeErr != nil {
		return empty, closeErr
	}
	return c.putFileState(ctx, file.Name(), key, source, force)
}

func (c resourceClient) getArchive(ctx context.Context, key, destination string, limits archive.Limits) error {
	return c.extractArchive(ctx, keyPath(key), key, destination, limits)
}

// extractArchive downloads and unpacks an archive object addressed by path
// (see fetchToLocal for the path/identity split between objects and input).
func (c resourceClient) extractArchive(ctx context.Context, path, identity, destination string, limits archive.Limits) error {
	if limits.Bytes <= 0 || limits.Entries <= 0 {
		return errors.New("archive extraction limits must be positive")
	}
	meta, err := c.head(ctx, path)
	if err != nil {
		return err
	}
	if (meta.Kind != objects.File && meta.Kind != objects.Chunked) || meta.ETag == "" {
		return fmt.Errorf("%q is not a versioned archive file", identity)
	}
	response, err := c.request(ctx, http.MethodGet, path, nil, nil, 0, meta.ETag, false)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := checkParents(destination); err != nil {
		return err
	}
	if err := archive.Extract(ctx, response.Body, destination, limits); err != nil {
		return err
	}
	// The version belongs to the bundle, never to its individual extracted files.
	return c.saveETag(identity, destination, meta.ETag)
}
