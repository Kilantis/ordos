package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/objects"
)

// putArchive packs a directory and sends it as one file. The version belongs to
// the directory, so that extracting an archive, changing the copy and packing it
// again replaces the version read.
func (c *command) putArchive(ctx context.Context, source, key string) error {
	if !strings.HasSuffix(key, ".tar") && !strings.HasSuffix(key, ".tar.gz") {
		return misused("--archive requires a key ending in .tar or .tar.gz")
	}
	if c.caller.State != "" {
		if err := os.MkdirAll(c.caller.State, 0700); err != nil {
			return err
		}
	}
	file, err := os.CreateTemp(c.caller.State, "ordos-archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	excluded := c.caller.State
	if excluded == "" {
		excluded = file.Name()
	}
	err = archive.Pack(ctx, file, source, strings.HasSuffix(key, ".gz"), excluded)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return c.putFile(ctx, localFile{path: file.Name(), key: key, version: source}, nil)
}

func (c *command) getArchive(ctx context.Context, key, destination string) error {
	if c.limits.Bytes <= 0 || c.limits.Entries <= 0 {
		return misused("the limits of an extraction must be positive")
	}
	if err := CheckParents(destination); err != nil {
		return err
	}
	file, err := c.open(ctx, key)
	if err != nil {
		return err
	}
	defer file.content.Close()
	if file.kind != objects.File && file.kind != objects.Chunked {
		return fmt.Errorf("%q is not an archive", key)
	}
	if err := archive.Extract(ctx, file.content, destination, c.limits); err != nil {
		return err
	}
	return c.remember(key, destination, file.etag)
}
