package ordoscli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/objects"
)

// syncDefinitions applies the definitions of a folder to a draft, which it does
// not publish.
func syncDefinitions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	how := api.DocumentsChange{}
	declarePrune(p, &how.Selection)
	declareIgnore(p, &how.Selection)
	named, err := p.read(2)
	if err != nil {
		return err
	}
	if err := how.Check(); err != nil {
		return &mistyped{err: err}
	}
	project, err := readProject(named[1], os.Stdin)
	if err != nil {
		return err
	}
	declared, err := project.definitions(false)
	if err != nil {
		return err
	}
	var draft api.DefinitionsDraft
	if err := c.call(ctx, http.MethodGet, draftPath(named[0]), nil, nil, &draft); err != nil {
		return err
	}
	planned, err := planDefinitions(ctx, c, draft.Definitions, draftAssetsPath(draft.ID), project, declared, how)
	if err != nil {
		return err
	}
	rows, unchanged := definitionRows(planned)
	if len(rows) > 0 {
		if err := writeList(out, []string{"OBJECT", "CHANGE"}, rows); err != nil {
			return err
		}
	}
	if err := writeUnchanged(out, len(rows), unchanged); err != nil {
		return err
	}
	if !planned.changed() {
		return nil
	}
	if err := writeDraft(ctx, c, &draft, planned, project); err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("draft %s revision %d saved, not published", draft.ID, draft.Revision))
}

func draftAssetsPath(id string) []string { return append(draftPath(id), "assets", "objects") }

// planDefinitions compares a folder with definitions and the assets listed at
// assetPath, nil when there are none.
func planDefinitions(ctx context.Context, c *client, current api.Definitions, assetPath []string, project projectFolder, declared map[string]folder.Object, how api.DocumentsChange) (*definitionsPlan, error) {
	how = how.Over(project.documents, len(project.assets))
	planned := &definitionsPlan{}
	var err error
	planned.next, planned.changes, err = api.ChangeDefinitions(current, declared, how)
	var refused *api.Failure
	if errors.As(err, &refused) {
		return nil, errors.New(correctionOf(refused))
	}
	if err != nil {
		return nil, err
	}
	stored := map[string]objects.Object{}
	if assetPath != nil {
		if stored, err = listAssets(ctx, c, assetPath); err != nil {
			return nil, err
		}
	}
	planned.stored = stored
	before, after := map[string]api.Resource{}, map[string]api.Resource{}
	keys := map[string]bool{}
	for key, object := range stored {
		before[key] = api.ResourceOf(object)
		// A link is kept, but no job can use it as a resource.
		keys[key] = object.Kind != objects.Symlink
	}
	for key, name := range project.assets {
		if how.Ignores("resources/" + key) {
			continue
		}
		if how.Delete {
			after[key] = api.Resource{}
			continue
		}
		if after[key], err = readAsset(name); err != nil {
			return nil, err
		}
	}
	planned.resources = api.ChangeResources(before, after, how)
	for _, change := range planned.resources {
		keys[strings.TrimPrefix(change.Path, "resources/")] = change.Change != api.ObjectRemoved
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if keys[key] {
			planned.keys = append(planned.keys, key)
		}
	}
	return planned, nil
}

// readAsset identifies the content of a file as the server does.
func readAsset(name string) (api.Resource, error) {
	file, err := os.Open(name)
	if err != nil {
		return api.Resource{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return api.Resource{}, err
	}
	etag, err := objects.ContentETag(file)
	if err != nil {
		return api.Resource{}, fmt.Errorf("read %s: %w", name, err)
	}
	return api.Resource{ETag: etag, Executable: info.Mode().Perm()&0o111 != 0}, nil
}

// listAssets returns the assets of a draft or a version by key.
func listAssets(ctx context.Context, c *client, assetPath []string) (map[string]objects.Object, error) {
	assets := map[string]objects.Object{}
	query := url.Values{"pageSize": {"1000"}}
	for {
		var page struct {
			Items []objects.Object `json:"items"`
			Next  string           `json:"nextPageToken"`
		}
		if err := c.call(ctx, http.MethodGet, assetPath, query, nil, &page); err != nil {
			return nil, err
		}
		for _, object := range page.Items {
			assets[object.Key] = object
		}
		if page.Next == "" {
			return assets, nil
		}
		query.Set("pageToken", page.Next)
	}
}

// writeDraft brings a draft to the planned definitions and assets.
func writeDraft(ctx context.Context, c *client, draft *api.DefinitionsDraft, planned *definitionsPlan, project projectFolder) error {
	if api.Changed(planned.changes) {
		contents := api.DraftContents{ETag: draft.ETag, Definitions: planned.next}
		if err := c.call(ctx, http.MethodPut, draftPath(draft.ID), nil, contents, draft); err != nil {
			return err
		}
	}
	assetPath := draftAssetsPath(draft.ID)
	for _, change := range planned.resources {
		key := strings.TrimPrefix(change.Path, "resources/")
		var err error
		switch change.Change {
		case api.ObjectCreated, api.ObjectUpdated:
			err = sendAsset(ctx, c, assetPath, key, project.assets[key], planned.stored[key].ETag)
		case api.ObjectRemoved:
			err = removeAsset(ctx, c, assetPath, key, planned.stored[key].ETag)
		}
		if err != nil {
			return fmt.Errorf("%s/%s: %w", documents.AssetsDirectory, key, err)
		}
	}
	return nil
}

func removeAsset(ctx context.Context, c *client, assetPath []string, key, etag string) error {
	response, err := c.stream(ctx, http.MethodDelete, append(slices.Clone(assetPath), base64.RawURLEncoding.EncodeToString([]byte(key))), nil, http.Header{"If-Match": {strconv.Quote(etag)}}, nil, 0)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// sendAsset streams one file into a draft's assets, creating or replacing it.
func sendAsset(ctx context.Context, c *client, assetPath []string, key, name, etag string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	address := append(slices.Clone(assetPath), base64.RawURLEncoding.EncodeToString([]byte(key)))
	query := url.Values{"mode": {strconv.FormatUint(uint64(0o644|info.Mode().Perm()&0o111), 10)}}
	header := http.Header{"Content-Type": {"application/octet-stream"}}
	if etag == "" {
		header.Set("If-None-Match", "*")
	} else {
		header.Set("If-Match", strconv.Quote(etag))
	}
	response, err := c.stream(ctx, http.MethodPut, address, query, header, file, info.Size())
	if err != nil {
		return err
	}
	return response.Body.Close()
}
