//go:build native

package embedding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"golang.org/x/text/language"
)

func modelFiles() (fs.FS, error) {
	directory := os.Getenv("ORDOS_MODELS_DIR")
	if directory == "" {
		executable, err := os.Executable()
		if err != nil {
			return nil, err
		}
		executable, err = filepath.EvalSymlinks(executable)
		if err != nil {
			return nil, err
		}
		directory = filepath.Join(filepath.Dir(executable), "..", "models")
	}
	return os.DirFS(directory), nil
}

type Manifest struct {
	MaxInputBytes  int               `json:"maxInputBytes"`
	Model          string            `json:"model"`
	Revision       string            `json:"revision"`
	Dimensions     int               `json:"dimensions"`
	MaxTokens      int               `json:"maxTokens"`
	Pooling        string            `json:"pooling"`
	QueryPrefix    string            `json:"queryPrefix"`
	DocumentPrefix string            `json:"documentPrefix"`
	OverlapTokens  int               `json:"overlapTokens"`
	Languages      []string          `json:"languages"`
	Tokenizers     string            `json:"tokenizers"`
	Runtime        string            `json:"runtime"`
	RuntimeFile    string            `json:"runtimeFile"`
	Platform       string            `json:"platform"`
	Files          map[string]string `json:"files"`
	Fingerprint    string            `json:"-"`
}

func BundledManifest() (Manifest, error) {
	files, err := modelFiles()
	if err != nil {
		return Manifest{}, err
	}
	data, err := fs.ReadFile(files, "manifest.json")
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, err
	}
	sum := sha256.Sum256(data)
	manifest.Fingerprint = hex.EncodeToString(sum[:])
	if manifest.Platform != runtime.GOOS+"_"+runtime.GOARCH {
		return Manifest{}, errors.New("embedding assets were prepared for another platform")
	}
	if manifest.Dimensions != Dimensions || manifest.MaxTokens != MaxTokens || manifest.MaxInputBytes != MaxInputBytes || manifest.Pooling != "masked-mean-l2" || manifest.QueryPrefix != "query: " || manifest.DocumentPrefix != "passage: " {
		return Manifest{}, errors.New("unsupported embedding manifest")
	}
	for name, digest := range manifest.Files {
		if filepath.Base(name) != name || name == "." || len(digest) != 64 {
			return Manifest{}, errors.New("invalid embedding manifest file")
		}
	}
	for _, name := range []string{"model.onnx", "tokenizer.json", manifest.RuntimeFile} {
		if _, ok := manifest.Files[name]; !ok {
			return Manifest{}, errors.New("missing embedding manifest file")
		}
	}
	return manifest, nil
}

// Prepare verifies and reuses a private cache, or publishes a complete new copy.
// The cache is reconstructible; the distribution is the source of truth.
// The server owns one initialization sequence per data directory.
func Prepare(dataDirectory string) (Paths, Manifest, error) {
	manifest, err := BundledManifest()
	if err != nil {
		return Paths{}, Manifest{}, err
	}
	parent := filepath.Join(dataDirectory, "models")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return Paths{}, manifest, err
	}
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Paths{}, manifest, errors.New("model cache must be a directory, not a symlink")
	}
	dir := filepath.Join(parent, manifest.Fingerprint)
	if err := verifyCache(dir, manifest); err == nil {
		return modelPaths(dir, manifest), manifest, nil
	}
	stage, err := os.MkdirTemp(parent, ".extract-")
	if err != nil {
		return Paths{}, manifest, err
	}
	defer os.RemoveAll(stage)
	for name, digest := range manifest.Files {
		if err := extractFile(stage, name, digest); err != nil {
			return Paths{}, manifest, err
		}
	}
	// A malformed cache is disposable. RemoveAll does not follow a symlink at dir.
	if err := os.RemoveAll(dir); err != nil {
		return Paths{}, manifest, err
	}
	if err := os.Rename(stage, dir); err != nil {
		return Paths{}, manifest, err
	}
	return modelPaths(dir, manifest), manifest, nil
}

func modelPaths(dir string, m Manifest) Paths {
	return Paths{Model: filepath.Join(dir, "model.onnx"), Tokenizer: filepath.Join(dir, "tokenizer.json"), Runtime: filepath.Join(dir, m.RuntimeFile)}
}

func verifyCache(dir string, manifest Manifest) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid model cache directory")
	}
	for name, want := range manifest.Files {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("invalid model cache file")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		got, hashErr := fileDigest(file)
		closeErr := file.Close()
		if err := errors.Join(hashErr, closeErr); err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("model cache checksum: %s", name)
		}
	}
	return nil
}

func fileDigest(reader io.Reader) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func extractFile(dir, name, want string) error {
	files, err := modelFiles()
	if err != nil {
		return err
	}
	source, err := files.Open(name)
	if err != nil {
		return err
	}
	defer source.Close()
	dest, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(0600))
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dest, hash), source)
	err = errors.Join(copyErr, dest.Close())
	if err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return fmt.Errorf("model source checksum: %s", name)
	}
	return nil
}

// Supports describes model coverage, not search-filter matching. Documents keep
// their full BCP-47 tag so callers can still select a particular region or script.
func (m Manifest) Supports(code string) bool {
	tag, err := language.Parse(code)
	if err != nil {
		return false
	}
	base, _, _ := tag.Raw()
	return slices.Contains(m.Languages, base.String())
}
