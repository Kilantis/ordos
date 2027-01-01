package documents

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// AssetsDirectory is the top-level directory of a folder that holds files
// published with the definitions rather than documents.
const AssetsDirectory = "assets"

// Reader returns the content of a file by its path in the folder, separated by
// slashes, or an error matching fs.ErrNotExist.
type Reader func(name string) ([]byte, error)

// MapReader reads the files of a folder held in memory.
func MapReader(files map[string][]byte) Reader {
	return func(name string) ([]byte, error) {
		data, found := files[name]
		if !found {
			return nil, fs.ErrNotExist
		}
		return data, nil
	}
}

// Named reports whether a path in the folder names a file of documents: a
// .yaml, .yml or .json file outside the top-level assets directory, dot-files
// and dot-directories.
func Named(name string) bool {
	if ignored(name) || strings.HasPrefix(name, AssetsDirectory+"/") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

// Plain reports whether a path in the folder names neither a file of documents,
// nor an asset, nor a dot-file.
func Plain(name string) bool {
	return !ignored(name) && !Named(name) && !strings.HasPrefix(name, AssetsDirectory+"/")
}

// ignored reports a path inside a dot-directory or naming a dot-file.
func ignored(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// Assets maps the files below the top-level assets directory to asset keys,
// their paths below that directory. Dot-files and dot-directories are skipped.
func Assets[T any](files map[string]T) map[string]T {
	assets := map[string]T{}
	for name, data := range files {
		key, found := strings.CutPrefix(name, AssetsDirectory+"/")
		if found && !ignored(name) {
			assets[key] = data
		}
	}
	return assets
}

// Unwrap returns the files of the folder an archive holds, keyed by their paths
// in that folder. The folder is the archive root, unless every file outside
// dot-directories lies in a single top-level directory other than assets:
// archiving a folder commonly stores it under its own name.
func Unwrap[T any](files map[string]T) map[string]T {
	top := ""
	for name := range files {
		if ignored(name) {
			continue
		}
		first, _, nested := strings.Cut(name, "/")
		if !nested || (top != "" && first != top) {
			return files
		}
		top = first
	}
	if top == "" || top == AssetsDirectory {
		return files
	}
	unwrapped := make(map[string]T, len(files))
	for name, data := range files {
		if rest, found := strings.CutPrefix(name, top+"/"); found {
			unwrapped[rest] = data
		}
	}
	return unwrapped
}

// objectKinds are the first parts of the paths of objects: those of the
// definitions, then the configuration types.
var objectKinds = slices.Concat([]string{"workflows", "triggers", "variables", "experiments", "prompts", "context", "elements", "resources"}, Configuration)

// Selection chooses the undeclared objects to delete and the objects to leave
// unchanged. An object has a path: its kind and its name, such as
// workflows/build or secrets/gitlab-token.
type Selection struct {
	// Prune deletes the objects no document declares.
	Prune bool
	// Prefix limits Prune to the paths starting with it.
	Prefix string
	// Ignore lists objects, or whole kinds of objects, left unchanged.
	Ignore []string
}

// Check refuses paths whose kind does not exist, which would select nothing.
func (s Selection) Check() error {
	if s.Prefix != "" && !s.Prune {
		return errors.New("a prefix limits the deletion of undeclared objects, which is not requested")
	}
	if slices.Contains(s.Ignore, "") {
		return errors.New("empty ignore path")
	}
	for _, one := range append([]string{s.Prefix}, s.Ignore...) {
		if kind, _, _ := strings.Cut(one, "/"); one != "" && !slices.Contains(objectKinds, kind) {
			return fmt.Errorf("%q: a path starts with one of %s", one, strings.Join(objectKinds, ", "))
		}
	}
	return nil
}

// Prunes reports whether the object at path is deleted when no document
// declares it.
func (s Selection) Prunes(path string) bool {
	if !s.Prune || s.Ignores(path) {
		return false
	}
	// A workflow path ends in a slash even when the object ID does not.
	if strings.HasPrefix(path, "workflows/") {
		path += "/"
	}
	return strings.HasPrefix(path, s.Prefix)
}

// Ignores reports whether the object at path is left unchanged.
func (s Selection) Ignores(path string) bool {
	kind, _, _ := strings.Cut(path, "/")
	return slices.Contains(s.Ignore, path) || slices.Contains(s.Ignore, kind)
}
