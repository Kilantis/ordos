package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func (c resourceClient) statePath(key, local string) (string, error) {
	absolute, err := filepath.Abs(local)
	if err != nil {
		return "", err
	}
	identity := c.host.server + "\x00" + c.host.execution + "\x00" + c.endpoint + "\x00" + c.query.Encode() + "\x00" + key + "\x00" + absolute
	digest := sha256.Sum256([]byte(identity))
	return filepath.Join(objectStateDirectory(), hex.EncodeToString(digest[:])+".json"), nil
}
func objectStateDirectory() string {
	if directory := os.Getenv("ORDOS_OBJECTS_STATE"); directory != "" {
		return directory
	}
	return filepath.Join(".ordos", "objects")
}
func (c resourceClient) etag(key, local string) (string, error) {
	path, err := c.statePath(key, local)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var entry struct {
		ETag string `json:"etag"`
	}
	if err = json.Unmarshal(data, &entry); err != nil {
		return "", fmt.Errorf("reading local version state: %w", err)
	}
	return entry.ETag, nil
}
func (c resourceClient) saveETag(key, local, etag string) error {
	if etag == "" {
		return fmt.Errorf("server returned no ETag for %q", key)
	}
	path, err := c.statePath(key, local)
	if err != nil {
		return err
	}
	if err = checkParents(path); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		ETag string `json:"etag"`
	}{etag})
	if err != nil {
		return err
	}
	return atomicFile(path, data, 0600)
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
