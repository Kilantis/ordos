package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/objects"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// CheckParents refuses a destination reached through a link, including one an
// earlier download created. Local paths and keys are separate names.
func CheckParents(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for p := filepath.Dir(absolute); ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return fmt.Errorf("destination parent %q is not a directory", p)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

// byteRange is a part of a file; a length of -1 reads to the end.
type byteRange struct{ offset, length int64 }

var wholeFile = byteRange{length: -1}

func (r byteRange) whole() bool { return r == wholeFile }

func (r byteRange) query() url.Values {
	if r.whole() {
		return nil
	}
	return url.Values{"offset": {strconv.FormatInt(r.offset, 10)}, "length": {strconv.FormatInt(r.length, 10)}}
}

// remoteFile is a file being downloaded.
type remoteFile struct {
	etag    string
	kind    string
	mode    os.FileMode
	content io.ReadCloser
}

func (c *command) open(ctx context.Context, key string) (remoteFile, error) {
	response, err := c.send(ctx, Request{Method: http.MethodGet, Path: c.at(key), Query: c.part.query()})
	if err != nil {
		return remoteFile{}, err
	}
	etag, err := strconv.Unquote(response.Header.Get("ETag"))
	if err != nil || etag == "" {
		response.Body.Close()
		return remoteFile{}, fmt.Errorf("the server returned no valid ETag for %q", key)
	}
	mode, _ := strconv.ParseUint(response.Header.Get("X-Object-Mode"), 10, 32)
	return remoteFile{etag: etag, kind: response.Header.Get("X-Object-Kind"), mode: os.FileMode(mode) & 0777, content: response.Body}, nil
}

// Check every destination before a batch starts, then recheck each path
// just before downloading it.
func checkDestination(local string) error {
	if err := CheckParents(local); err != nil {
		return err
	}
	info, err := os.Lstat(local)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("destination %q is a directory", local)
	}
	return nil
}

// getFile downloads a file, or a part of it, to a local path or to the
// command's output for "-".
func (c *command) getFile(ctx context.Context, key, local string) error {
	if local != "-" {
		if err := checkDestination(local); err != nil {
			return err
		}
	}
	file, err := c.open(ctx, key)
	if err != nil {
		return err
	}
	defer file.content.Close()
	if file.kind == objects.Symlink && !c.part.whole() {
		return errors.New("a byte range needs a file, not a link")
	}
	if local == "-" {
		_, err = io.Copy(c.out, file.content)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	switch file.kind {
	case objects.Symlink:
		err = file.saveLink(local)
	case objects.File, objects.Chunked:
		err = file.saveContent(local)
	default:
		err = fmt.Errorf("unsupported kind of file %q", file.kind)
	}
	if err != nil {
		return err
	}
	if !c.part.whole() {
		// A part of a file is no version of it.
		file.etag = ""
	}
	return c.remember(key, local, file.etag)
}

// versionName names the version of a file that a local copy holds: two copies
// of one file may hold different ones.
func (c *command) versionName(key, local string) (string, error) {
	absolute, err := filepath.Abs(local)
	return strings.Join(c.path, "/") + "\x00" + key + "\x00" + absolute, err
}

func (c *command) remember(key, local, etag string) error {
	if c.caller.Versions == nil {
		return nil
	}
	name, err := c.versionName(key, local)
	if err != nil {
		return err
	}
	return c.caller.Versions.Save(name, etag)
}

func (c *command) remembered(key, local string) (string, error) {
	if c.caller.Versions == nil {
		return "", nil
	}
	name, err := c.versionName(key, local)
	if err != nil {
		return "", err
	}
	return c.caller.Versions.Load(name)
}

func (f remoteFile) saveLink(local string) error {
	target, err := f.linkTarget()
	if err != nil {
		return err
	}
	// Reserve a sibling name: renaming publishes the link without following it.
	temp, err := os.CreateTemp(filepath.Dir(local), ".ordosw-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	temp.Close()
	os.Remove(name)
	defer os.Remove(name)
	if err := os.Symlink(target, name); err != nil {
		return err
	}
	return os.Rename(name, local)
}

// maxLinkTarget is the server's limit.
const maxLinkTarget = 4096

func (f remoteFile) linkTarget() (string, error) {
	target, err := io.ReadAll(io.LimitReader(f.content, maxLinkTarget+1))
	if err == nil && len(target) > maxLinkTarget {
		return "", fmt.Errorf("the link's target exceeds %d bytes", maxLinkTarget)
	}
	return string(target), err
}

func (f remoteFile) saveContent(local string) error {
	temp, err := os.CreateTemp(filepath.Dir(local), ".ordosw-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = io.Copy(temp, f.content)
	if err == nil {
		err = temp.Chmod(f.mode)
	}
	closeErr := temp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), local)
}

// prefixPath returns the local path of a key below a prefix.
func prefixPath(prefix, key string) (string, error) {
	relative, found := strings.CutPrefix(key, prefix)
	if !found {
		return "", errors.New("the server returned a key outside the requested folder")
	}
	parts := strings.Split(relative, "/")
	local := filepath.FromSlash(relative)
	if strings.Contains(relative, "\\") || slices.Contains(parts, "") || slices.Contains(parts, ".") || slices.Contains(parts, "..") || !filepath.IsLocal(local) {
		return "", fmt.Errorf("key %q is not a local relative path", key)
	}
	return local, nil
}

func directoryPrefix(key string) string {
	if key == "" || strings.HasSuffix(key, "/") {
		return key
	}
	return key + "/"
}

// portablePath is the same for two paths that a case-insensitive or
// Unicode-normalizing file system takes for one.
func portablePath(path string) string {
	return cases.Fold().String(norm.NFC.String(path))
}

// getDirectory downloads a folder. It checks every local path before any
// download.
func (c *command) getDirectory(ctx context.Context, folder, destination string) error {
	prefix := directoryPrefix(folder)
	files, err := c.all(ctx, prefix)
	if err != nil {
		return err
	}
	// An element listing includes deletions. They have no content to download.
	files = slices.DeleteFunc(files, func(file objects.Object) bool { return file.Kind == objects.Hidden })
	locals := make([]string, 0, len(files))
	keys := map[string]string{}
	for _, file := range files {
		relative, err := prefixPath(prefix, file.Key)
		if err != nil {
			return err
		}
		local := filepath.Join(destination, relative)
		if other, taken := keys[portablePath(local)]; taken {
			return fmt.Errorf("keys %q and %q share a local path", other, file.Key)
		}
		keys[portablePath(local)] = file.Key
		if err := checkDestination(local); err != nil {
			return err
		}
		locals = append(locals, local)
	}
	for local, key := range keys {
		for parent := filepath.Dir(local); parent != "." && parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if other, taken := keys[parent]; taken {
				return fmt.Errorf("keys %q and %q cannot both exist in a local directory", key, other)
			}
		}
	}
	for i, file := range files {
		if err := c.getFile(ctx, file.Key, locals[i]); err != nil {
			return fmt.Errorf("get %q: %w", file.Key, err)
		}
	}
	return nil
}

// localFile is a file to send and the key it goes to.
type localFile struct {
	path, key string
	// version is the local copy whose version the file replaces, when it is not
	// the file itself.
	version string
	// body is the content of a file that is not on disk.
	body io.Reader
}

// localFiles returns a file, or every file of a directory, whose paths follow
// the key.
func (c Caller) localFiles(source, key string) ([]localFile, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []localFile{{path: source, key: key}}, nil
	}
	prefix := directoryPrefix(key)
	var files []localFile
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			absolute, err := filepath.Abs(path)
			if err == nil && absolute == c.State {
				return filepath.SkipDir
			}
			return err
		}
		if !entry.Type().IsRegular() && entry.Type()&os.ModeSymlink == 0 {
			return fmt.Errorf("%q is neither a file nor a link", path)
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		files = append(files, localFile{path: path, key: prefix + filepath.ToSlash(relative)})
		return nil
	})
	return files, err
}

// requires returns the precondition of a write, and what a dry run says of it.
// A job replaces the version its copy was read from. A person names it, or
// syncs a folder against the files just listed.
func (c *command) requires(file localFile, listed *objects.Object) (http.Header, string, error) {
	if c.force {
		if c.etag != "" {
			return nil, "", misused("choose --force or --etag")
		}
		return replacing(""), "", nil
	}
	etag := c.etag
	if c.caller.Job {
		copied := file.path
		if file.version != "" {
			copied = file.version
		}
		var err error
		if etag, err = c.remembered(file.key, copied); err != nil {
			return nil, "", err
		}
	} else if listed != nil {
		etag = listed.ETag
	}
	if etag == "" {
		return creating(), "a free key", nil
	}
	return replacing(etag), "version " + etag, nil
}

// putFile sends a file and prints what became of it.
func (c *command) putFile(ctx context.Context, file localFile, listed *objects.Object) error {
	precondition, requires, err := c.requires(file, listed)
	if err != nil {
		return err
	}
	if c.dry {
		return c.print(planned{"put", file.key, requires})
	}
	done, err := c.write(ctx, file, precondition)
	if err != nil {
		if c.caller.Job && c.caller.Status(err) == http.StatusPreconditionFailed {
			return fmt.Errorf("%w; get %s, then change that copy, or use --force", err, file.key)
		}
		return err
	}
	if done.File != nil && file.path != "-" {
		copied := file.path
		if file.version != "" {
			copied = file.version
		}
		if err := c.remember(file.key, copied, done.File.ETag); err != nil {
			return fmt.Errorf("sent %q but could not remember its version: %w", file.key, err)
		}
	}
	return c.print(done)
}

func (c *command) write(ctx context.Context, file localFile, precondition http.Header) (change, error) {
	request := Request{Method: http.MethodPut, Path: c.at(file.key), Query: url.Values{"kind": {objects.File}}, Header: precondition, Body: file.body, Size: -1}
	request.Header.Set("Content-Type", "application/octet-stream")
	if file.body == nil {
		info, err := os.Lstat(file.path)
		if err != nil {
			return change{}, err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(file.path)
			if err != nil {
				return change{}, err
			}
			request.Query.Set("kind", objects.Symlink)
			request.Body, request.Size = strings.NewReader(target), int64(len(target))
		case !info.Mode().IsRegular():
			return change{}, fmt.Errorf("%q is neither a file nor a link", file.path)
		default:
			content, err := os.Open(file.path)
			if err != nil {
				return change{}, err
			}
			defer content.Close()
			opened, err := content.Stat()
			if err != nil {
				return change{}, err
			}
			if !os.SameFile(info, opened) {
				return change{}, fmt.Errorf("%q changed while it was being opened", file.path)
			}
			info = opened
			request.Body, request.Size = content, opened.Size()
		}
		request.Query.Set("mode", strconv.FormatUint(uint64(info.Mode().Perm()), 10))
	}
	response, err := c.send(ctx, request)
	return c.changed("put", file.key, response, err)
}

// unchanged tells whether a local file has the content and the mode of a listed
// one.
func unchanged(path string, listed objects.Object) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if uint32(info.Mode().Perm()) != listed.Mode {
		return false, nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return listed.Kind == objects.Symlink && target == listed.Target, err
	}
	if !info.Mode().IsRegular() || listed.Kind != objects.File && listed.Kind != objects.Chunked || info.Size() != listed.Size {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	etag, err := objects.ContentETag(file)
	return etag == listed.ETag, err
}

// planned is what a dry run prints. Requires is the state the key must be in.
type planned struct {
	Operation string `json:"operation"`
	Key       string `json:"key"`
	Requires  string `json:"requires,omitempty"`
}

// transfer sends the files of a directory. A sync passes the files its folder
// already holds: it skips those that did not change and, with --delete, removes
// those the directory does not have. It deletes nothing once a file has failed.
func (c *command) transfer(ctx context.Context, source, key string, remote []objects.Object) error {
	files, err := c.caller.localFiles(source, key)
	if err != nil {
		return err
	}
	held := make(map[string]*objects.Object, len(remote))
	for i := range remote {
		held[remote[i].Key] = &remote[i]
	}
	var failures []error
	for _, file := range files {
		listed := held[file.key]
		delete(held, file.key)
		if listed != nil {
			same, err := unchanged(file.path, *listed)
			if err != nil {
				failures = append(failures, fmt.Errorf("compare %q: %w", file.key, err))
				continue
			}
			if same {
				continue
			}
		}
		if err := c.putFile(ctx, file, listed); err != nil {
			failures = append(failures, fmt.Errorf("put %q: %w", file.key, err))
		}
	}
	if len(failures) > 0 || !c.deleteMissing {
		return errors.Join(failures...)
	}
	for _, file := range remote {
		if held[file.Key] == nil {
			continue
		}
		if err := c.prune(ctx, file); err != nil {
			failures = append(failures, fmt.Errorf("delete %q: %w", file.Key, err))
		}
	}
	return errors.Join(failures...)
}

func (c *command) prune(ctx context.Context, file objects.Object) error {
	switch {
	case c.dry:
		var requires string
		if !c.force {
			requires = "version " + file.ETag
		}
		return c.print(planned{Operation: "delete", Key: file.Key, Requires: requires})
	case c.force:
		return c.remove(ctx, file.Key, "")
	}
	return c.remove(ctx, file.Key, file.ETag)
}

// Sent is a file SendNew sent.
type Sent struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

// SendNew sends files and directories to an empty collection, each under its own
// name.
func (c Caller) SendNew(ctx context.Context, path []string, sources []string) ([]Sent, error) {
	command := &command{caller: c, path: path}
	var files []localFile
	named := map[string]string{}
	for _, source := range sources {
		// The name of "." is the one of the directory it stands for.
		absolute, err := filepath.Abs(source)
		if err != nil {
			return nil, err
		}
		found, err := c.localFiles(source, filepath.Base(absolute))
		if err != nil {
			return nil, err
		}
		for _, file := range found {
			if other, taken := named[file.key]; taken {
				return nil, fmt.Errorf("%s and %s would both be %q", other, file.path, file.key)
			}
			named[file.key] = file.path
		}
		files = append(files, found...)
	}
	sent := make([]Sent, 0, len(files))
	for _, file := range files {
		done, err := command.write(ctx, file, creating())
		if err != nil {
			return sent, fmt.Errorf("sending %s: %w", file.path, err)
		}
		if done.File == nil {
			return sent, fmt.Errorf("sending %s: the server did not describe the file", file.path)
		}
		sent = append(sent, Sent{done.File.Key, done.File.Size})
	}
	return sent, nil
}
