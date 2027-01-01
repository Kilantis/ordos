package ordoscli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
)

// projectFolder is a folder of documents on disk, with the files its assets
// directory holds, or a single file of documents.
type projectFolder struct {
	root string
	// files are the files of documents, by slash-separated path.
	files     map[string][]byte
	documents []documents.Document
	// assets are the paths on disk of the assets, by key.
	assets map[string]string
}

// standardInput names the documents read from standard input in messages.
const standardInput = "standard-input.yaml"

// readProject reads a folder, a file of documents or, for -, standard input.
// Dot-files and dot-directories are skipped; symbolic links are refused.
func readProject(name string, stdin io.Reader) (projectFolder, error) {
	found := projectFolder{files: map[string][]byte{}, assets: map[string]string{}}
	if name == "-" {
		content, err := readAtMost(stdin, "standard input", documents.MaxFileBytes)
		if err != nil {
			return found, err
		}
		found.files[standardInput] = content
		return found.read()
	}
	root, err := filepath.EvalSymlinks(name)
	if err != nil {
		return found, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return found, err
	}
	if info.IsDir() {
		found.root = root
		if err := filepath.WalkDir(root, found.add); err != nil {
			return found, err
		}
		return found.read()
	}
	base := filepath.Base(name)
	if !documents.Named(base) {
		return found, fmt.Errorf("%s: a file of documents ends in .yaml, .yml or .json", name)
	}
	found.root = filepath.Dir(root)
	if found.files[base], err = readLimited(root, documents.MaxFileBytes); err != nil {
		return found, err
	}
	return found.read()
}

// add is the function filepath.WalkDir calls for each file of the folder.
func (f *projectFolder) add(name string, entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(f.root, name)
	if err != nil || relative == "." {
		return err
	}
	if strings.HasPrefix(entry.Name(), ".") {
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if entry.IsDir() {
		return nil
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("%s: a project folder holds regular files and directories, not links or devices", name)
	}
	path := filepath.ToSlash(relative)
	if key, held := strings.CutPrefix(path, documents.AssetsDirectory+"/"); held {
		f.assets[key] = name
	} else if documents.Named(path) {
		f.files[path], err = readLimited(name, documents.MaxFileBytes)
	}
	return err
}

func (f projectFolder) read() (projectFolder, error) {
	var err error
	f.documents, err = documents.Read(f.files)
	return f, err
}

// prompt returns the text of a prompt file, without following links out of the
// folder.
func (f projectFolder) prompt(name string) ([]byte, error) {
	if f.root == "" {
		return nil, errors.New("a prompt read from a file needs documents on disk, not standard input")
	}
	root, err := os.OpenRoot(f.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file := filepath.FromSlash(name)
	info, err := root.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	opened, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	return readAtMost(opened, file, folder.MaxFileBytes)
}

// definitions returns the objects of the definitions the documents declare, or
// the parts of them that partial documents do.
func (f projectFolder) definitions(partial bool) (map[string]folder.Object, error) {
	return folder.Read(f.documents, f.prompt, partial)
}

func (f projectFolder) hasConfiguration() bool {
	return slices.ContainsFunc(f.documents, documents.Document.Configuration)
}

// configuration returns the files holding configuration documents, and the
// values their entries read: from the variables of envFile, then the
// environment, and from the files they name, relative to the file naming them.
func (f projectFolder) configuration(envFile string, how api.DocumentsChange) (api.ConfigurationApply, error) {
	request := api.ConfigurationApply{Files: map[string]string{}, Environment: map[string]string{}, Attachments: map[string]string{}}
	for _, document := range f.documents {
		if document.Configuration() {
			request.Files[document.File] = string(f.files[document.File])
		}
	}
	if how.Delete {
		return request, nil
	}
	variables, paths, err := configfiles.References(f.documents, how.Selection)
	if err != nil {
		return request, err
	}
	declared := map[string]string{}
	if envFile != "" {
		content, err := readLimited(envFile, configfiles.MaxTotalBytes)
		if err != nil {
			return request, err
		}
		if declared, err = configfiles.ParseEnv(string(content)); err != nil {
			return request, fmt.Errorf("%s: %w", envFile, err)
		}
	}
	for _, name := range variables {
		value, found := declared[name]
		if !found {
			value, found = os.LookupEnv(name)
		}
		if found {
			request.Environment[name] = value
		}
	}
	for _, path := range paths {
		on := filepath.FromSlash(path)
		if !filepath.IsAbs(on) {
			if f.root == "" {
				return request, fmt.Errorf("%s: a value read from a file needs an absolute path with standard input", path)
			}
			on = filepath.Join(f.root, on)
		}
		content, err := readLimited(on, maxValueBytes)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return request, err
		}
		request.Attachments[path] = string(content)
	}
	return request, nil
}

// maxValueBytes bounds a file holding the value of an entry.
const maxValueBytes = 64 << 10

func readLimited(path string, limit int64) ([]byte, error) {
	opened, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	return readAtMost(opened, path, limit)
}

func readAtMost(input io.Reader, name string, limit int64) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%s holds more than %d bytes", name, limit)
	}
	return content, nil
}
