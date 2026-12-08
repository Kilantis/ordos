package main

import (
	"context"
	"io"
	"net/url"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// workflowAssetsFolder is where a job finds, in its workflow's objects, the
// assets of its run's definitions version. Stored objects cannot use it.
const workflowAssetsFolder = "assets/"

// assetsPhase starts the cursor of a listing that has gone through the
// workflow's stored objects and continues with the version's assets. Store
// cursors are base64url, which never contains '~'.
const assetsPhase = "~assets~"

// workflowStorageNamespace holds the objects a workflow keeps across its runs
// and versions.
func workflowStorageNamespace(workflowID string) string {
	return "workflow/" + url.PathEscape(workflowID) + "/storage"
}

func checkWorkflowID(id string) error {
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "/\x00") {
		return api.Refuse(api.InvalidArgument, "a workflow ID is required")
	}
	return nil
}

// workflowObjects shows a workflow's stored objects with, under assets/, the
// read-only assets of a definitions version. Without a version, assets/ is
// empty; it is never writable.
type workflowObjects struct {
	api.ObjectCatalog
	storage string
	// assets is the namespace of the version's assets, or empty.
	assets string
}

// asset reports whether address names a version asset, and where it lives.
func (w workflowObjects) asset(address objects.Address) (objects.Address, bool) {
	if address.Namespace != w.storage || !strings.HasPrefix(address.Key, workflowAssetsFolder) {
		return address, false
	}
	return objects.Address{Namespace: w.assets, Key: strings.TrimPrefix(address.Key, workflowAssetsFolder)}, true
}

func (w workflowObjects) shown(object objects.Object) objects.Object {
	object.Namespace = w.storage
	object.Key = workflowAssetsFolder + object.Key
	return object
}

func (w workflowObjects) readable(address objects.Address) error {
	if address.Namespace == "" || address.Key == "" {
		return objects.ErrNotFound
	}
	return nil
}

func (w workflowObjects) Head(ctx context.Context, address objects.Address) (objects.Object, error) {
	if source, ok := w.asset(address); ok {
		if err := w.readable(source); err != nil {
			return objects.Object{}, err
		}
		object, err := w.ObjectCatalog.Head(ctx, source)
		return w.shown(object), err
	}
	return w.ObjectCatalog.Head(ctx, address)
}

func (w workflowObjects) Open(ctx context.Context, address objects.Address, match string, span objects.Range) (io.ReadCloser, objects.Object, error) {
	if source, ok := w.asset(address); ok {
		if err := w.readable(source); err != nil {
			return nil, objects.Object{}, err
		}
		body, object, err := w.ObjectCatalog.Open(ctx, source, match, span)
		return body, w.shown(object), err
	}
	return w.ObjectCatalog.Open(ctx, address, match, span)
}

func (w workflowObjects) Metadata(ctx context.Context, address objects.Address) (objects.Object, error) {
	if source, ok := w.asset(address); ok {
		if err := w.readable(source); err != nil {
			return objects.Object{}, err
		}
		object, err := w.ObjectCatalog.Metadata(ctx, source)
		return w.shown(object), err
	}
	return w.ObjectCatalog.Metadata(ctx, address)
}

func (w workflowObjects) Put(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64, condition objects.Condition) (objects.Object, error) {
	if _, ok := w.asset(address); ok {
		return objects.Object{}, objects.ErrReadOnly
	}
	return w.ObjectCatalog.Put(ctx, address, fields, content, size, condition)
}

func (w workflowObjects) Delete(ctx context.Context, address objects.Address, condition objects.Condition) error {
	if _, ok := w.asset(address); ok {
		return objects.ErrReadOnly
	}
	return w.ObjectCatalog.Delete(ctx, address, condition)
}

func (w workflowObjects) Rename(ctx context.Context, from, to objects.Address, match string) (objects.Object, error) {
	_, source := w.asset(from)
	_, destination := w.asset(to)
	if source || destination {
		return objects.Object{}, objects.ErrReadOnly
	}
	return w.ObjectCatalog.Rename(ctx, from, to, match)
}

func (w workflowObjects) SetMetadata(ctx context.Context, address objects.Address, labels map[string]string, limits objects.MetadataLimits, condition objects.Condition) (objects.Object, error) {
	if _, ok := w.asset(address); ok {
		return objects.Object{}, objects.ErrReadOnly
	}
	return w.ObjectCatalog.SetMetadata(ctx, address, labels, limits, condition)
}

func (w workflowObjects) PatchMetadata(ctx context.Context, address objects.Address, changes map[string]*string, limits objects.MetadataLimits, condition objects.Condition) (objects.Object, error) {
	if _, ok := w.asset(address); ok {
		return objects.Object{}, objects.ErrReadOnly
	}
	return w.ObjectCatalog.PatchMetadata(ctx, address, changes, limits, condition)
}

// List lists the stored objects, then the version's assets under assets/.
// A listing grouped by "/" shows them as the assets/ prefix; an ungrouped
// listing continues with them once the stored objects are exhausted.
func (w workflowObjects) List(ctx context.Context, namespace string, options objects.ListOptions) (objects.Page, error) {
	if namespace != w.storage {
		return w.ObjectCatalog.List(ctx, namespace, options)
	}
	if strings.HasPrefix(options.Prefix, workflowAssetsFolder) {
		options.Prefix = strings.TrimPrefix(options.Prefix, workflowAssetsFolder)
		return w.listAssets(ctx, options, false)
	}
	reaches := strings.HasPrefix(workflowAssetsFolder, options.Prefix) && w.assets != ""
	if inner, ok := strings.CutPrefix(options.Cursor, assetsPhase); ok {
		if !reaches {
			return objects.Page{}, objects.ErrInvalid
		}
		options.Cursor, options.Prefix = inner, ""
		if options.Delimiter == "/" && inner == "" {
			// The final stored page was full. Validate the continuation and
			// filters through the catalog before returning the asset group.
			assets, err := w.ObjectCatalog.List(ctx, w.assets, options)
			page := objects.Page{Items: []objects.Object{}, Prefixes: []string{}}
			if err == nil && len(assets.Items)+len(assets.Prefixes) > 0 {
				page.Prefixes = append(page.Prefixes, workflowAssetsFolder)
			}
			return page, err
		}
		if options.Delimiter != "" {
			return objects.Page{}, objects.ErrInvalid
		}
		return w.listAssets(ctx, options, true)
	}
	page, err := w.ObjectCatalog.List(ctx, namespace, options)
	if err != nil {
		return page, err
	}
	page.Items = slices.DeleteFunc(page.Items, func(object objects.Object) bool {
		return strings.HasPrefix(object.Key, workflowAssetsFolder)
	})
	page.Prefixes = slices.DeleteFunc(page.Prefixes, func(prefix string) bool {
		return strings.HasPrefix(prefix, workflowAssetsFolder)
	})
	if !reaches || page.Next != "" {
		return page, nil
	}
	first, err := w.ObjectCatalog.List(ctx, w.assets, objects.ListOptions{Limit: 1, Metadata: options.Metadata, MetaPrefixes: options.MetaPrefixes})
	if err != nil || len(first.Items) == 0 {
		return page, err
	}
	switch options.Delimiter {
	case "/":
		if len(page.Items)+len(page.Prefixes) == options.Limit {
			page.Next = assetsPhase
			return page, nil
		}
		page.Prefixes = append(page.Prefixes, workflowAssetsFolder)
		slices.Sort(page.Prefixes)
		if options.Order == objects.Descending {
			slices.Reverse(page.Prefixes)
		}
	case "":
		page.Next = assetsPhase
	}
	return page, nil
}

// listAssets lists the version's assets as keys under assets/. Continuing a
// listing of the whole workflow marks its cursor so the next page comes from
// the assets again.
func (w workflowObjects) listAssets(ctx context.Context, options objects.ListOptions, continuing bool) (objects.Page, error) {
	if w.assets == "" {
		return objects.Page{}, nil
	}
	page, err := w.ObjectCatalog.List(ctx, w.assets, options)
	if err != nil {
		return page, err
	}
	for i := range page.Items {
		page.Items[i] = w.shown(page.Items[i])
	}
	for i := range page.Prefixes {
		page.Prefixes[i] = workflowAssetsFolder + page.Prefixes[i]
	}
	if continuing && page.Next != "" {
		page.Next = assetsPhase + page.Next
	}
	return page, nil
}
