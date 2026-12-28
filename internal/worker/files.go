package worker

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// WriteFile replaces a regular file without following symbolic links. Missing
// parent directories are created with mode 0700, owned by the job user, so a
// created directory never widens access to what it holds.
func WriteFile(path, value string, mode os.FileMode) error {
	return writeFile(path, strings.NewReader(value), mode)
}

func writeFile(path string, content io.Reader, mode os.FileMode) error {
	if mode&^0o777 != 0 {
		return fmt.Errorf("mode must contain only permission bits")
	}
	path, err := filePath(path)
	if err != nil {
		return err
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	for _, part := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err == unix.ENOENT {
			if err = unix.Mkdirat(fd, part, 0700); err != nil && err != unix.EEXIST {
				return err
			}
			next, err = unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		if err != nil {
			return fmt.Errorf("open directory %q: %w", part, err)
		}
		_ = unix.Close(fd)
		fd = next
	}
	name := parts[len(parts)-1]
	var info unix.Stat_t
	if err := unix.Fstatat(fd, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil && err != unix.ENOENT {
		return err
	} else if err == nil && info.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("destination is not a regular file")
	}
	temporary := ".ordos-write-" + rand.Text()
	out, err := unix.Openat(fd, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(fd, temporary, 0)
	file := os.NewFile(uintptr(out), temporary)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	_, err = io.Copy(file, content)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return unix.Renameat(fd, temporary, fd, name)
}

func filePath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home := os.Getenv("HOME")
		if home == "" {
			return "", fmt.Errorf("HOME is not set")
		}
		path = filepath.Join(home, path[2:])
	}
	if path == "" || strings.HasPrefix(path, "~") || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("invalid file path")
	}
	return filepath.Abs(path)
}
