// Package archive packs and extracts tar archives without following symlinks,
// and reads tar or ZIP archives into memory.
package archive

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Limits bounds the work one archive may cause. Bytes applies separately to the
// stream as read and to its decompressed contents, so a small compressed stream
// cannot expand without bound. Entries counts members.
type Limits struct {
	Bytes   int64
	Entries int
}

// ErrLimit reports an archive that exceeds the Limits given by the caller.
var ErrLimit = errors.New("archive limit exceeded")

// compression states what a stream must be, or that either form is accepted.
type compression int

const (
	detect compression = iota
	plain
	gzipped
)

// walk streams the members of an archive, enforcing limits and member rules,
// and reports each one to visit. visit may read the member's content from the
// supplied reader; content left unread is skipped.
func walk(ctx context.Context, content io.Reader, want compression, limits Limits, visit func(*tar.Header, string, io.Reader) error) error {
	if content == nil || limits.Bytes <= 0 || limits.Entries <= 0 {
		return errors.New("archive content and positive byte and entry limits are required")
	}
	buffered := bufio.NewReader(&reader{ctx: ctx, source: content, limit: limits.Bytes})
	magic, err := buffered.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	isGzipped := len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b
	switch {
	case want == plain && isGzipped:
		return errors.New("gzip content requires a .tar.gz name")
	case want == gzipped && !isGzipped:
		return errors.New("archive name requires gzip content")
	}
	stream := io.Reader(buffered)
	if isGzipped {
		decoder, err := gzip.NewReader(buffered)
		if err != nil {
			return invalid(err)
		}
		defer decoder.Close()
		stream = &reader{ctx: ctx, source: decoder, limit: limits.Bytes}
	}
	ending := &tail{source: stream}
	members := tar.NewReader(ending)
	remaining := limits.Bytes
	seen, links := map[string]bool{}, map[string]bool{}
	for count := 0; ; count++ {
		header, err := members.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return invalid(err)
		}
		if count == limits.Entries {
			return fmt.Errorf("archive holds more than %d entries: %w", limits.Entries, ErrLimit)
		}
		name, err := memberPath(header)
		if err != nil {
			return err
		}
		// Sparse files can expand beyond the size of the tar stream.
		if header.Size > remaining {
			return fmt.Errorf("archive content exceeds the byte limit: %w", ErrLimit)
		}
		remaining -= header.Size
		if seen[name] {
			return fmt.Errorf("archive holds %q twice", name)
		}
		seen[name] = true
		if header.Typeflag == tar.TypeSymlink {
			links[name] = true
		}
		if err := visit(header, name, members); err != nil {
			return err
		}
	}
	// Members may arrive in any order, so nesting is judged once all are known.
	if len(links) > 0 {
		for name := range seen {
			for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
				if links[parent] {
					return fmt.Errorf("archive nests %q beneath symbolic link %q", name, parent)
				}
			}
		}
	}
	if !ending.terminated() {
		return invalid(errors.New("content ends without the two terminating records"))
	}
	return invalid(drain(stream))
}

// memberPath validates one header and returns its cleaned relative path. The
// path of the tree root itself is ".".
func memberPath(header *tar.Header) (string, error) {
	name := header.Name
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	// Reject the absolute forms of every platform, not only the host's.
	if header.Name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || (len(name) > 1 && name[1] == ':') {
		return "", fmt.Errorf("archive path %q must be relative and separated by /", header.Name)
	}
	if header.Typeflag == tar.TypeDir {
		name = strings.TrimSuffix(name, "/")
	}
	if header.Typeflag != tar.TypeReg && header.Size != 0 {
		return "", fmt.Errorf("archive entry %q carries content but is not a regular file", name)
	}
	if name == "" || name == "." {
		if header.Typeflag != tar.TypeDir {
			return "", fmt.Errorf("archive path %q names the tree root but is not a directory", header.Name)
		}
		return ".", nil
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("archive path %q has an empty or relative component", header.Name)
		}
	}
	switch header.Typeflag {
	case tar.TypeDir, tar.TypeReg:
	case tar.TypeSymlink:
		if header.Linkname == "" {
			return "", fmt.Errorf("archive symbolic link %q has no target", name)
		}
	case tar.TypeLink:
		return "", fmt.Errorf("archive entry %q is a hard link, which is not supported", name)
	default:
		return "", fmt.Errorf("archive entry %q has unsupported type %q", name, rune(header.Typeflag))
	}
	return name, nil
}

// invalid reports a malformed archive, passing cancellation and limits through
// so callers can tell a rejected archive from an interrupted read.
func invalid(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrLimit), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("invalid archive: %w", err)
}

// drain consumes what follows the terminating records, which must be padding.
// Reading to the end also verifies the gzip checksum of a compressed stream.
func drain(source io.Reader) error {
	buffer := make([]byte, 4096)
	for {
		n, err := source.Read(buffer)
		for _, value := range buffer[:n] {
			if value != 0 {
				return errors.New("nonzero bytes follow the end of the archive")
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// reader stops a copy when ctx ends and, for a positive limit, when the source
// exceeds it. It reads one byte past the limit to notice the overrun itself
// rather than trusting a declared size.
type reader struct {
	ctx         context.Context
	source      io.Reader
	limit, read int64
}

func (r *reader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.limit > 0 {
		if r.read > r.limit {
			return 0, ErrLimit
		}
		if remaining := r.limit - r.read; remaining < int64(len(data)) {
			data = data[:remaining+1]
		}
	}
	n, err := r.source.Read(data)
	r.read += int64(n)
	if r.limit > 0 && r.read > r.limit {
		return n, fmt.Errorf("archive exceeds the %d byte limit: %w", r.limit, ErrLimit)
	}
	return n, err
}

// tail distinguishes a tar terminator from an exhausted source.
type tail struct {
	source io.Reader
	ended  bool
}

func (t *tail) Read(data []byte) (int, error) {
	n, err := t.source.Read(data)
	if n == 0 && errors.Is(err, io.EOF) {
		t.ended = true
	}
	return n, err
}

func (t *tail) terminated() bool { return !t.ended }
