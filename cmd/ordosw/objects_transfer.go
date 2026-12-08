package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/objects"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Local paths are separate from object keys. Never let a downloaded link redirect
// another download, including links already present in the destination.
func checkParents(path string) error {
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
func (c resourceClient) getFile(ctx context.Context, key, local string, offset, length int64) error {
	return c.fetchToLocal(ctx, keyPath(key), key, local, offset, length)
}

// fetchToLocal downloads content to a path or stdout. identity includes the
// event ID for input attachments, keeping their cached versions separate.
// Symlink targets come from the GET body because HEAD has no target field.
func (c resourceClient) fetchToLocal(ctx context.Context, path, identity, local string, offset, length int64) error {
	meta, err := c.head(ctx, path)
	if err != nil {
		return err
	}
	if meta.ETag == "" {
		return fmt.Errorf("server returned no ETag for %q", identity)
	}
	if meta.Kind == objects.Symlink && (offset != 0 || length != -1) {
		return errors.New("byte ranges are only supported for files")
	}
	if local == "-" {
		if meta.Kind == objects.Symlink {
			target, err := c.smallContent(ctx, path, meta.ETag)
			if err != nil {
				return err
			}
			_, err = io.WriteString(os.Stdout, target)
			return err
		}
		response, err := c.request(ctx, http.MethodGet, path, url.Values{"offset": {strconv.FormatInt(offset, 10)}, "length": {strconv.FormatInt(length, 10)}}, nil, 0, meta.ETag, false)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		_, err = io.Copy(os.Stdout, response.Body)
		return err
	}
	if err = checkParents(local); err != nil {
		return err
	}
	if info, e := os.Lstat(local); e == nil && info.IsDir() {
		return fmt.Errorf("destination %q is a directory", local)
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	if err = os.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	switch meta.Kind {
	case objects.Symlink:
		target, err := c.smallContent(ctx, path, meta.ETag)
		if err != nil {
			return err
		}
		// Reserve a sibling name; rename publishes the link without opening its target.
		temp, err := os.CreateTemp(filepath.Dir(local), ".ordosw-*")
		if err != nil {
			return err
		}
		name := temp.Name()
		temp.Close()
		os.Remove(name)
		defer os.Remove(name)
		if err = os.Symlink(target, name); err != nil {
			return err
		}
		if err = os.Rename(name, local); err != nil {
			return err
		}
	// A chunked object is served over the same route and range parameters as a
	// file; its assembly from chunks stays on the server.
	case objects.File, objects.Chunked:
		response, err := c.request(ctx, http.MethodGet, path, url.Values{"offset": {strconv.FormatInt(offset, 10)}, "length": {strconv.FormatInt(length, 10)}}, nil, 0, meta.ETag, false)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		f, err := os.CreateTemp(filepath.Dir(local), ".ordosw-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, response.Body)
		if err == nil {
			err = f.Chmod(os.FileMode(meta.Mode) & 0777)
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if err = os.Rename(f.Name(), local); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported object kind %q", meta.Kind)
	}
	if offset == 0 && length == -1 {
		return c.saveETag(identity, local, meta.ETag)
	}
	// A partial download must not inherit a full file's earlier version token.
	state, err := c.statePath(identity, local)
	if err != nil {
		return err
	}
	if err = os.Remove(state); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// smallContent reads a symlink target within the server's 4096-byte limit.
func (c resourceClient) smallContent(ctx context.Context, path, etag string) (string, error) {
	response, err := c.request(ctx, http.MethodGet, path, nil, nil, 0, etag, false)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err == nil && len(data) > 4096 {
		return "", errors.New("symlink target exceeds 4096 bytes")
	}
	return string(data), err
}
func prefixPath(prefix, key string) (string, error) {
	if !strings.HasPrefix(key, prefix) {
		return "", errors.New("server returned a key outside the requested prefix")
	}
	relative := strings.TrimPrefix(key, prefix)
	if relative == "" || strings.Contains(relative, "\\") || strings.HasPrefix(relative, "/") {
		return "", fmt.Errorf("key %q cannot be materialized under this prefix", key)
	}
	for _, part := range strings.Split(relative, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("key %q is not a local relative path", key)
		}
	}
	local := filepath.FromSlash(relative)
	if !filepath.IsLocal(local) {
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

// Recursive downloads use a conservative comparison on every OS, so a directory
// can be materialized on case-insensitive or Unicode-normalizing filesystems.
// Colliding objects remain accessible through separate single-object downloads.
func portablePath(path string) string {
	return cases.Fold().String(norm.NFC.String(path))
}

func (c resourceClient) getDirectory(ctx context.Context, prefix, destination string) error {
	prefix = directoryPrefix(prefix)
	items, err := c.all(ctx, prefix)
	if err != nil {
		return err
	}
	paths := map[string]string{}
	for _, object := range items {
		relative, err := prefixPath(prefix, object.Key)
		if err != nil {
			return err
		}
		local := filepath.Join(destination, relative)
		if old, ok := paths[portablePath(local)]; ok {
			return fmt.Errorf("keys %q and %q share a local path", old, object.Key)
		}
		paths[portablePath(local)] = object.Key
		if err = checkParents(local); err != nil {
			return err
		}
	}
	for local, key := range paths {
		for parent := filepath.Dir(local); parent != "." && parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if other, ok := paths[parent]; ok {
				return fmt.Errorf("keys %q and %q cannot coexist in a local directory", key, other)
			}
		}
	}
	for _, object := range items {
		relative, _ := prefixPath(prefix, object.Key)
		if err = c.getFile(ctx, object.Key, filepath.Join(destination, relative), 0, -1); err != nil {
			return fmt.Errorf("get %q: %w", object.Key, err)
		}
	}
	return nil
}

// getObjectsToDirectory downloads objects from any readable scopes into one directory,
// each under the last segment of its key, in the order given. File names are
// checked before any download. With ignoreMissing, an absent object is
// reported and skipped; otherwise the first failure stops the command.
func getObjectsToDirectory(ctx context.Context, h *host, sources []string, directory string, ignoreMissing bool, errs io.Writer) error {
	if directory == "-" {
		return errors.New("several sources need a destination directory, not -")
	}
	type download struct {
		client              resourceClient
		address, key, local string
	}
	downloads := make([]download, 0, len(sources))
	names := map[string]string{}
	for _, address := range sources {
		c, key, err := resourceAddress(h, "objects", address)
		if err != nil {
			return err
		}
		name := key[strings.LastIndex(key, "/")+1:]
		if name == "" {
			return fmt.Errorf("%s has no file name; download a prefix with --recursive", address)
		}
		if name == "." || name == ".." || strings.Contains(name, "\\") || !filepath.IsLocal(name) {
			return fmt.Errorf("%s: %q is not a local file name", address, name)
		}
		if other, ok := names[portablePath(name)]; ok {
			return fmt.Errorf("%s and %s share the file name %q", other, address, name)
		}
		names[portablePath(name)] = address
		local := filepath.Join(directory, name)
		if err := checkParents(local); err != nil {
			return err
		}
		downloads = append(downloads, download{c, address, key, local})
	}
	for _, d := range downloads {
		err := d.client.getFile(ctx, d.key, d.local, 0, -1)
		if err != nil && !isNotFound(err) {
			return fmt.Errorf("%s: %w", d.address, err)
		}
		if err := handleMissingResource(err, "objects", d.address, "object", ignoreMissing, errs); err != nil {
			return err
		}
	}
	return nil
}

type localResource struct{ path, key string }

func localResources(source, prefix string) ([]localResource, bool, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return nil, false, err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return nil, false, fmt.Errorf("unsupported local file %q", source)
		}
		return []localResource{{source, prefix}}, false, nil
	}
	prefix = directoryPrefix(prefix)
	stateDirectory, err := filepath.Abs(objectStateDirectory())
	if err != nil {
		return nil, true, err
	}
	var files []localResource
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if absolute == stateDirectory {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() && entry.Type()&os.ModeSymlink == 0 {
			return fmt.Errorf("unsupported local file %q", path)
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		files = append(files, localResource{path, prefix + filepath.ToSlash(relative)})
		return nil
	})
	return files, true, err
}
func (c resourceClient) putFile(ctx context.Context, local, key string, force bool) (objects.Object, error) {
	return c.putFileState(ctx, local, key, local, force)
}

func (c resourceClient) putFileState(ctx context.Context, local, key, versionPath string, force bool) (objects.Object, error) {
	var empty objects.Object
	info, err := os.Lstat(local)
	if err != nil {
		return empty, err
	}
	kind := "file"
	var body io.Reader
	size := info.Size()
	if info.Mode()&os.ModeSymlink != 0 {
		kind = "symlink"
		target, err := os.Readlink(local)
		if err != nil {
			return empty, err
		}
		body = strings.NewReader(target)
		size = int64(len(target))
	} else {
		if !info.Mode().IsRegular() {
			return empty, fmt.Errorf("unsupported local file %q", local)
		}
		f, err := os.Open(local)
		if err != nil {
			return empty, err
		}
		defer f.Close()
		opened, err := f.Stat()
		if err != nil {
			return empty, err
		}
		if !os.SameFile(info, opened) {
			return empty, errors.New("local file changed while opening")
		}
		info = opened
		size = opened.Size()
		body = f
	}
	etag := ""
	if !force {
		etag, err = c.etag(key, versionPath)
		if err != nil {
			return empty, err
		}
	}
	query := url.Values{"kind": {kind}, "mode": {strconv.FormatUint(uint64(info.Mode().Perm()), 10)}, "force": {strconv.FormatBool(force)}}
	// Output uses a query key and always permits creation. Objects use an
	// encoded path key and require allowMissing for create-or-replace.
	path := "/content"
	if c.endpoint == "output" {
		query.Set("key", key)
	} else {
		path = keyPath(key)
		query.Set("allowMissing", "true")
	}
	object, err := decodeResource[objects.Object](c.request(ctx, http.MethodPut, path, query, body, size, etag, !force && etag == ""))
	if err != nil {
		return empty, err
	}
	if err = c.saveETag(key, versionPath, object.ETag); err != nil {
		return empty, fmt.Errorf("uploaded %q but could not save its ETag: %w", key, err)
	}
	return object, nil
}

type transferOptions struct {
	force, sync, dry, delete bool
}

// Like a size/time sync, this avoids content reads over the network. It does not
// establish an editing baseline: only get and successful put record an ETag.
func localUnchanged(path string, object objects.Object) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if uint32(info.Mode().Perm()) != object.Mode {
		return false, nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return object.Kind == objects.Symlink && target == object.Target, err
	}
	return info.Mode().IsRegular() && (object.Kind == objects.File || object.Kind == objects.Chunked) &&
		info.Size() == object.Size && !object.UpdatedAt.IsZero() &&
		!info.ModTime().After(object.UpdatedAt), nil
}

func (c resourceClient) putPath(ctx context.Context, source, prefix string, options transferOptions, out io.Writer) error {
	files, isDirectory, err := localResources(source, prefix)
	if err != nil {
		return err
	}
	if options.sync && !isDirectory {
		return errors.New("sync requires a local directory")
	}
	var remote []objects.Object
	if options.sync {
		remote, err = c.all(ctx, directoryPrefix(prefix))
		if err != nil {
			return err
		}
	}
	byKey := make(map[string]objects.Object, len(remote))
	for _, object := range remote {
		byKey[object.Key] = object
	}
	localKeys := map[string]bool{}
	var failures []error
	for _, file := range files {
		localKeys[file.key] = true
		if object, exists := byKey[file.key]; exists {
			unchanged, err := localUnchanged(file.path, object)
			if err != nil {
				failures = append(failures, fmt.Errorf("compare %q: %w", file.key, err))
				continue
			}
			if unchanged {
				continue
			}
		}
		if options.dry {
			condition := "force"
			if !options.force {
				etag, err := c.etag(file.key, file.path)
				if err != nil {
					return err
				}
				condition = "create only"
				if etag != "" {
					condition = "cached version must match"
				}
			}
			fmt.Fprintf(out, "put %s (%s)\n", file.key, condition)
			continue
		}
		object, err := c.putFile(ctx, file.path, file.key, options.force)
		if err != nil {
			failures = append(failures, fmt.Errorf("put %q: %w", file.key, err))
			continue
		}
		if err = json.NewEncoder(out).Encode(object); err != nil {
			return err
		}
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	if !options.delete {
		return nil
	}
	sort.Slice(remote, func(i, j int) bool { return remote[i].Key < remote[j].Key })
	for _, object := range remote {
		if localKeys[object.Key] {
			continue
		}
		if options.dry {
			fmt.Fprintf(out, "delete %s\n", object.Key)
			continue
		}
		if err = c.remove(ctx, object.Key, object.ETag, options.force); err != nil {
			failures = append(failures, fmt.Errorf("delete %q: %w", object.Key, err))
		} else {
			fmt.Fprintf(out, "deleted %s\n", object.Key)
		}
	}
	return errors.Join(failures...)
}
