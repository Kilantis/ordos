package worker

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// placeResources writes the job's resources from one archive, read-only. A
// broken transfer starts again; a file that cannot be written ends the job.
func placeResources(ctx context.Context, job job, host Host) error {
	if len(job.ResourceFiles) == 0 {
		return nil
	}
	return CallWithRetries(ctx, "placing resources", job.MaxRetryDelay, func() error {
		content, err := host.Resources(ctx)
		if err != nil {
			return err
		}
		defer content.Close()
		return extractResources(content, job.ResourceFiles)
	})
}

// extractResources places the members of the archive at the destinations that
// declare them.
func extractResources(content io.Reader, declared map[string]string) error {
	compressed, err := gzip.NewReader(content)
	if err != nil {
		return err
	}
	defer compressed.Close()
	archive := tar.NewReader(compressed)
	destinations := slices.Sorted(maps.Keys(declared))
	missing := maps.Clone(declared)
	placed := make(map[string]string)
	for {
		member, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		var written string
		for _, destination := range destinations {
			target, found := resourceTarget(destination, declared[destination], member.Name)
			if !found {
				continue
			}
			delete(missing, destination)
			target, err = filePath(target)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrPermanentRejection, err)
			}
			if previous, exists := placed[target]; exists {
				if previous != member.Name {
					return fmt.Errorf("%w: resources %q and %q both target %s", ErrPermanentRejection, previous, member.Name, target)
				}
				continue
			}
			placed[target] = member.Name
			if err := placeResource(target, written, archive, 0o444|member.FileInfo().Mode()&0o111); err != nil {
				return err
			}
			written = target
		}
	}
	// Tar ends before the gzip trailer. Read it to verify the checksum.
	if _, err := io.Copy(io.Discard, compressed); err != nil {
		return err
	}
	if len(missing) > 0 {
		destination := slices.Min(slices.Collect(maps.Keys(missing)))
		return fmt.Errorf("%w: no resource at %q for %s", ErrPermanentRejection, missing[destination], destination)
	}
	return nil
}

func resourceTarget(destination, resource, key string) (string, bool) {
	prefix, several := protocol.ResourcePrefix(resource)
	if !several {
		return destination, key == resource
	}
	name, found := strings.CutPrefix(key, prefix)
	if !found || name == "" || path.Clean("/"+name) != "/"+name {
		return "", false
	}
	return strings.TrimSuffix(destination, "/") + "/" + name, true
}

// placeResource copies from the destination already written when the archive
// member has been read.
func placeResource(target, written string, member io.Reader, mode os.FileMode) error {
	content := &transfer{source: member}
	if written != "" {
		file, err := os.Open(written)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrPermanentRejection, err)
		}
		defer file.Close()
		content.source = file
	}
	err := writeFile(target, content, mode)
	if err != nil && (written != "" || content.err == nil) {
		return fmt.Errorf("%w: write %s: %w", ErrPermanentRejection, target, err)
	}
	return err
}

// transfer remembers a failed read, which another transfer may repair.
type transfer struct {
	source io.Reader
	err    error
}

func (t *transfer) Read(buffer []byte) (int, error) {
	read, err := t.source.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}
	return read, err
}
