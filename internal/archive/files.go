package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// File is a regular archive member with its contents and permission bits.
type File struct {
	Data []byte
	Mode fs.FileMode
}

// ReadFiles reads the regular files of a ZIP archive or a gzip-compressed tar
// archive into memory, keyed by their cleaned slash-separated relative paths.
// Directories are skipped. Absolute paths, relative components, symbolic and
// hard links, and other special members are refused. limits.Entries counts
// every member; limits.Bytes bounds the uncompressed content, and for a tar
// archive also the compressed stream.
func ReadFiles(ctx context.Context, content []byte, limits Limits) (map[string]File, error) {
	if limits.Bytes <= 0 || limits.Entries <= 0 {
		return nil, errors.New("positive byte and entry limits are required")
	}
	switch {
	case bytes.HasPrefix(content, []byte("PK\x03\x04")), bytes.HasPrefix(content, []byte("PK\x05\x06")):
		return readZip(ctx, content, limits)
	case bytes.HasPrefix(content, []byte{0x1f, 0x8b}):
		files := map[string]File{}
		err := walk(ctx, bytes.NewReader(content), gzipped, limits, func(header *tar.Header, name string, member io.Reader) error {
			switch header.Typeflag {
			case tar.TypeDir:
				return nil
			case tar.TypeSymlink:
				return fmt.Errorf("archive entry %q is a symbolic link, which is not supported", name)
			}
			data, err := io.ReadAll(member)
			if err != nil {
				return invalid(err)
			}
			files[name] = File{Data: data, Mode: fs.FileMode(header.Mode).Perm()}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return files, nil
	}
	return nil, errors.New("the archive must be a ZIP file or a gzip-compressed tar file")
}

// readZip applies the tar member rules to the entries of a ZIP archive. The
// content limit counts the bytes actually decompressed, not declared sizes.
func readZip(ctx context.Context, content []byte, limits Limits) (map[string]File, error) {
	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, invalid(err)
	}
	if len(reader.File) > limits.Entries {
		return nil, fmt.Errorf("archive holds more than %d entries: %w", limits.Entries, ErrLimit)
	}
	files := map[string]File{}
	seen := map[string]bool{}
	remaining := limits.Bytes
	for _, member := range reader.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mode := member.Mode()
		header := &tar.Header{Name: member.Name, Typeflag: tar.TypeReg}
		switch {
		case mode.IsDir():
			header.Typeflag = tar.TypeDir
		case mode&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("archive entry %q is a symbolic link, which is not supported", member.Name)
		case !mode.IsRegular():
			return nil, fmt.Errorf("archive entry %q is not a regular file or directory", member.Name)
		}
		name, err := memberPath(header)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, fmt.Errorf("archive holds %q twice", name)
		}
		seen[name] = true
		if header.Typeflag == tar.TypeDir {
			continue
		}
		data, err := readMember(member, remaining)
		if err != nil {
			return nil, err
		}
		remaining -= int64(len(data))
		files[name] = File{Data: data, Mode: mode.Perm()}
	}
	return files, nil
}

func readMember(member *zip.File, remaining int64) ([]byte, error) {
	source, err := member.Open()
	if err != nil {
		return nil, invalid(err)
	}
	defer source.Close()
	data, err := io.ReadAll(io.LimitReader(source, remaining+1))
	if err != nil {
		return nil, invalid(err)
	}
	if int64(len(data)) > remaining {
		return nil, fmt.Errorf("archive content exceeds the byte limit: %w", ErrLimit)
	}
	return data, nil
}
