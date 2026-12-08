package archive

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Extract validates and stages the archive before merging it into destination.
// Unrelated entries remain; matching files and links are replaced without
// following symlinks. A merge failure may leave some members already replaced.
func Extract(ctx context.Context, content io.Reader, destination string, limits Limits) error {
	root, err := open(destination)
	if err != nil {
		return err
	}
	defer root.Close()
	staging, err := os.MkdirTemp(destination, ".archive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	base := filepath.Base(staging)
	area, err := root.OpenRoot(base)
	if err != nil {
		return err
	}
	defer area.Close()
	var entries []entry
	err = walk(ctx, content, detect, limits, func(header *tar.Header, name string, content io.Reader) error {
		// The root member is the destination itself, which keeps its own mode.
		if name == "." {
			return nil
		}
		mode := header.FileInfo().Mode().Perm()
		if err := stage(area, header, name, content, mode); err != nil {
			return err
		}
		entries = append(entries, entry{name: name, kind: header.Typeflag, mode: mode, modified: header.ModTime})
		return nil
	})
	if err != nil {
		return err
	}
	return merge(ctx, root, base, entries)
}

// entry is a validated member waiting to be merged into the destination.
type entry struct {
	name     string
	kind     byte
	mode     fs.FileMode
	modified time.Time
}

// stage writes one member below the staging area, where it is complete and
// carries its final mode before it is moved into the destination.
func stage(area *os.Root, header *tar.Header, name string, content io.Reader, mode fs.FileMode) error {
	if err := parents(area, name); err != nil {
		return err
	}
	switch header.Typeflag {
	case tar.TypeDir:
		// Staged directories only have to hold their members; the archive's
		// mode is applied to the destination once nothing more is written.
		return directory(area, name, 0o700)
	case tar.TypeSymlink:
		return area.Symlink(header.Linkname, name)
	}
	file, err := area.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, content); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := area.Chmod(name, mode); err != nil {
		return err
	}
	return area.Chtimes(name, time.Time{}, header.ModTime)
}

// merge moves the staged members into the destination.
func merge(ctx context.Context, root *os.Root, staging string, entries []entry) (err error) {
	// Prepare directory parents first, including when headers arrive out of order.
	sort.SliceStable(entries, func(i, j int) bool {
		if (entries[i].kind == tar.TypeDir) != (entries[j].kind == tar.TypeDir) {
			return entries[i].kind == tar.TypeDir
		}
		return strings.Count(entries[i].name, "/") < strings.Count(entries[j].name, "/")
	})
	var directories []entry
	defer func() {
		// Restore permissions even if copying a later member fails.
		for i := len(directories) - 1; i >= 0; i-- {
			member := directories[i]
			err = errors.Join(err, root.Chmod(member.name, member.mode), root.Chtimes(member.name, time.Time{}, member.modified))
		}
	}()
	for _, member := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := parents(root, member.name); err != nil {
			return err
		}
		if member.kind == tar.TypeDir {
			// A directory that is already there keeps its unrelated contents.
			if err := directory(root, member.name, 0o700); err != nil {
				return err
			}
			if err := root.Chmod(member.name, 0o700); err != nil {
				return err
			}
			directories = append(directories, member)
			continue
		}
		switch existing, err := root.Lstat(member.name); {
		case err == nil && existing.IsDir():
			return fmt.Errorf("cannot replace directory %q with a file", member.name)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
		// Renaming replaces a file or link of the same name without following it.
		if err := root.Rename(path.Join(staging, member.name), member.name); err != nil {
			return err
		}
	}

	return nil
}

// open prepares destination for contained access, creating it when absent.
func open(destination string) (*os.Root, error) {
	info, err := os.Lstat(destination)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(destination, 0o755); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("destination %q is a symbolic link", destination)
	case !info.IsDir():
		return nil, fmt.Errorf("destination %q is not a directory", destination)
	}
	return os.OpenRoot(destination)
}

// parents creates the directories leading to name, refusing to descend through
// a symbolic link even when it stays inside root.
func parents(root *os.Root, name string) error {
	var prefix string
	for _, part := range strings.Split(path.Dir(name), "/") {
		if part == "." {
			continue
		}
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := root.Mkdir(prefix, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("refusing to write through symbolic link %q", prefix)
		case !info.IsDir():
			return fmt.Errorf("cannot write below %q, which is not a directory", prefix)
		}
	}
	return nil
}

// directory creates name unless a directory is already there, and reports an
// entry of any other kind rather than replacing it.
func directory(root *os.Root, name string, mode fs.FileMode) error {
	err := root.Mkdir(name, mode)
	if errors.Is(err, fs.ErrExist) {
		info, statErr := root.Lstat(name)
		if statErr != nil {
			return statErr
		}
		if !info.IsDir() {
			return fmt.Errorf("cannot create directory %q: an entry of another kind is there", name)
		}
		return nil
	}
	return err
}
