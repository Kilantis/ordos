package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"code.kilantis.com/ordos/internal/corpus"
)

// versions remembers the ETag of what this job attempt read or wrote, so that a
// write replaces the version it started from. Every command of the attempt
// shares it.
type versions struct{ directory string }

func (h *host) versions() versions {
	digest := sha256.Sum256([]byte(h.server + "\x00" + h.execution))
	return versions{filepath.Join(os.TempDir(), "ordosw-"+hex.EncodeToString(digest[:16]))}
}

func (v versions) path(name string) string {
	digest := sha256.Sum256([]byte(name))
	return filepath.Join(v.directory, hex.EncodeToString(digest[:]))
}

func (v versions) Load(name string) (string, error) {
	etag, err := os.ReadFile(v.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(etag), err
}

func (v versions) Save(name, etag string) error {
	if err := os.MkdirAll(v.directory, 0700); err != nil {
		return err
	}
	return atomicFile(v.path(name), []byte(etag), 0600)
}

func atomicFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ordosw-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// entryVersions remembers memory and knowledge entries.
type entryVersions struct{ versions }

func (v entryVersions) Load(collection corpus.Collection, key string) (string, error) {
	return v.versions.Load(string(collection) + "\x00" + key)
}

func (v entryVersions) Save(collection corpus.Collection, key, etag string) error {
	return v.versions.Save(string(collection)+"\x00"+key, etag)
}
