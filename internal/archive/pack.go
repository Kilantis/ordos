package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Pack archives a directory's contents without following symlinks. exclude is
// an optional absolute subtree path, used to omit local CLI state.
func Pack(ctx context.Context, output io.Writer, source string, compressed bool, exclude string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("pack source %q is not a directory", source)
	}
	base, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	if exclude != "" {
		if !filepath.IsAbs(exclude) {
			return fmt.Errorf("pack exclusion %q must be an absolute path", exclude)
		}
		exclude = filepath.Clean(exclude)
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	stream := output
	var compressor *gzip.Writer
	if compressed {
		compressor = gzip.NewWriter(output)
		stream = compressor
	}
	archive := tar.NewWriter(stream)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if exclude != "" && filepath.Join(base, name) == exclude {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if name == "." {
			return nil
		}
		return write(ctx, archive, root, name, filepath.ToSlash(name), entry)
	})
	if err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if compressor != nil {
		return compressor.Close()
	}
	return nil
}

// write adds one tree entry to the archive under the relative path.
func write(ctx context.Context, archive *tar.Writer, root *os.Root, name, relative string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		return err
	}
	var target string
	switch {
	case info.IsDir(), info.Mode().IsRegular():
	case info.Mode()&fs.ModeSymlink != 0:
		if target, err = root.Readlink(name); err != nil {
			return err
		}
	default:
		return fmt.Errorf("cannot pack %q: %s files have no archive representation", relative, info.Mode().Type())
	}
	header, err := tar.FileInfoHeader(info, target)
	if err != nil {
		return err
	}
	header.Name = relative
	if info.IsDir() {
		header.Name += "/"
	}
	if _, err := memberPath(header); err != nil {
		return err
	}
	// Keep permissions and precise modification times, but omit host ownership.
	header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
	header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
	header.Format = tar.FormatPAX
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fmt.Errorf("%q changed while opening it", relative)
	}
	written, err := io.Copy(archive, &reader{ctx: ctx, source: file})
	if err != nil {
		return err
	}
	if written != info.Size() {
		return fmt.Errorf("%q changed while it was read: %d of %d bytes", relative, written, info.Size())
	}
	return nil
}
