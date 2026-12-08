package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
)

// Jobs read this collection as it is when they read it.
func assetCollection(suffix ...string) []string {
	return append([]string{"assets", "objects"}, suffix...)
}

func assetObject(key string, action string) ([]string, error) {
	if key == "" {
		return nil, &mistyped{err: errors.New("an asset key is required")}
	}
	return assetCollection(base64.RawURLEncoding.EncodeToString([]byte(key)) + action), nil
}

type assetCommands struct{}

func (a assetCommands) list(ctx context.Context, c *client, out io.Writer, p *parser) error {
	limit := p.flags.Int("limit", 50, "maximum objects per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	prefix := p.flags.String("prefix", "", "list only keys starting with `PREFIX`")
	sort := p.flags.String("sort", "", "sort by `COLUMN`: key (default) or size")
	order := p.flags.String("order", "", "sort `DIRECTION`: asc (default) or desc")
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	for name, value := range map[string]string{"cursor": *cursor, "prefix": *prefix, "sort": *sort, "order": *order} {
		if value != "" {
			query.Set(name, value)
		}
	}
	return callDefinition(ctx, c, out, http.MethodGet, assetCollection(), query, nil)
}

func (a assetCommands) read(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	at, err := assetObject(named[0], "")
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, append(at, "metadata"), nil, nil)
}

func (a assetCommands) delete(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return deleteAsset(ctx, c, named[0])
}

// deleteAsset removes a key unconditionally.
func deleteAsset(ctx context.Context, c *client, key string) error {
	at, err := assetObject(key, "")
	if err != nil {
		return err
	}
	response, err := assetRequest(ctx, c, http.MethodDelete, at, url.Values{"force": {"true"}}, nil, -1, "")
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func (a assetCommands) rename(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(2)
	if err != nil {
		return err
	}
	at, err := assetObject(named[0], ":rename")
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodPost, at, nil, struct {
		Key string `json:"key"`
	}{named[1]})
}

func (a assetCommands) put(ctx context.Context, c *client, out io.Writer, p *parser) error {
	key := p.flags.String("key", "", "asset key; defaults to the file's name")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	source := named[0]
	if source == "-" {
		if *key == "" {
			return &mistyped{err: errors.New("--key is required when reading from stdin")}
		}
		return publishAsset(ctx, c, out, source, *key)
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return &mistyped{err: errors.New("put accepts one file; use assets sync for a directory")}
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("asset source must be a regular file or stdin")
	}
	if *key == "" {
		*key = filepath.Base(source)
	}
	return publishAsset(ctx, c, out, source, *key)
}

// sync publishes a directory tree under a key prefix, one object per file.
// With --replace, keys under that prefix with no local file are deleted after
// every upload has succeeded.
func (a assetCommands) sync(ctx context.Context, c *client, out io.Writer, p *parser) error {
	prefix := p.flags.String("prefix", "", "publish under this key `PREFIX`")
	replace := p.flags.Bool("replace", false, "also delete keys under the prefix absent from the directory")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	source := named[0]
	local := make(map[string]string)
	var keys []string
	err = filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s is neither a regular file nor a directory", name)
		}
		relative, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		key := *prefix + filepath.ToSlash(relative)
		keys = append(keys, key)
		local[key] = name
		return nil
	})
	if err != nil {
		return err
	}
	// Collect the deletion candidates before uploading replacements.
	var removed []string
	if *replace {
		published, err := listAssetKeys(ctx, c, *prefix)
		if err != nil {
			return err
		}
		for _, key := range published {
			if _, keep := local[key]; !keep {
				removed = append(removed, key)
			}
		}
	}
	for i, key := range keys {
		if err := publishAsset(ctx, c, out, local[key], key); err != nil {
			return fmt.Errorf("upload %s after %d successful uploads; no deletions performed: %w", local[key], i, err)
		}
	}
	for _, key := range removed {
		if err := deleteAsset(ctx, c, key); err != nil {
			return fmt.Errorf("delete %s; earlier sync operations remain applied: %w", key, err)
		}
	}
	return nil
}

// listAssetKeys reads every key under prefix, one page at a time. It asks for
// no delimiter, so a whole tree answers as a flat list of keys.
func listAssetKeys(ctx context.Context, c *client, prefix string) ([]string, error) {
	var keys []string
	cursor := ""
	for {
		var page struct {
			Items []struct {
				Key string `json:"key"`
			} `json:"items"`
			Next string `json:"next"`
		}
		query := url.Values{"limit": {"200"}, "prefix": {prefix}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		if err := c.call(ctx, http.MethodGet, assetCollection(), query, nil, &page); err != nil {
			return nil, err
		}
		for _, object := range page.Items {
			keys = append(keys, object.Key)
		}
		if page.Next == "" {
			return keys, nil
		}
		cursor = page.Next
	}
}

// publishAsset streams one file, allowing creation of a missing key.
func publishAsset(ctx context.Context, c *client, out io.Writer, source, key string) error {
	if strings.HasSuffix(key, "/") || path.Clean("/"+key) != "/"+key {
		return &mistyped{err: fmt.Errorf("asset key %q must be a clean path without a trailing slash", key)}
	}
	var content io.Reader = os.Stdin
	size := int64(-1)
	mode := os.FileMode(0644)
	if source != "-" {
		file, err := os.Open(source)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("asset source must be a regular file or stdin")
		}
		content, size = file, info.Size()
		mode |= info.Mode().Perm() & 0111
	}
	at, err := assetObject(key, "")
	if err != nil {
		return err
	}
	var current struct {
		ETag string `json:"etag"`
	}
	err = c.call(ctx, http.MethodGet, append(at, "metadata"), nil, nil, &current)
	if err != nil {
		var failure *api.Failure
		if !errors.As(err, &failure) || failure.ErrorCode != api.NotFound {
			return err
		}
	} else if current.ETag == "" {
		return fmt.Errorf("asset metadata has no ETag")
	}
	query := url.Values{"allowMissing": {"true"}, "mode": {strconv.FormatUint(uint64(mode), 10)}}
	response, err := assetRequest(ctx, c, http.MethodPut, at, query, content, size, current.ETag)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var result json.RawMessage
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

// assetRequest sends one object request and returns the live response, so
// content streams to and from the file rather than through a buffer. A size
// of -1 leaves the length unknown, as when reading stdin.
func assetRequest(ctx context.Context, c *client, method string, at []string, query url.Values, body io.Reader, size int64, etag string) (*http.Response, error) {
	address, err := c.address(at, query)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	if etag != "" {
		request.Header.Set("If-Match", strconv.Quote(etag))
	}
	if body != nil {
		request.ContentLength = size
		request.Header.Set("Content-Type", "application/octet-stream")
	}
	if err := c.authorize(request); err != nil {
		return nil, err
	}
	if err := c.ensureTransport(); err != nil {
		return nil, err
	}
	response, err := c.web.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		defer response.Body.Close()
		return nil, refusalOf(response)
	}
	return response, nil
}

func (a assetCommands) download(ctx context.Context, c *client, out io.Writer, p *parser) error {
	output := p.flags.String("output", "-", "destination file; - writes stdout")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	at, err := assetObject(named[0], "")
	if err != nil {
		return err
	}
	response, err := assetRequest(ctx, c, http.MethodGet, at, nil, nil, -1, "")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if *output == "-" {
		_, err := io.Copy(out, response.Body)
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(*output), ".ordos-asset-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, copyErr := io.Copy(file, response.Body)
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), *output)
}
