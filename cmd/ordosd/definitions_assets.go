package main

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strconv"

	"code.kilantis.com/ordos/internal/api"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

// The assets of the draft and of each published version are object
// collections. A version's collection is immutable; copies share their bytes.
func draftAssetsNamespace(draft string) string { return "draft/" + draft + "/assets" }

func versionAssetsNamespace(version int64) string {
	return "version/" + strconv.FormatInt(version, 10) + "/assets"
}

// draftAssets keeps draft and version assets in the object catalog.
type draftAssets struct{ objects *objectstore.Store }

func (a draftAssets) DraftCreatedTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error {
	return a.objects.Replace(ctx, tx, versionAssetsNamespace(version), draftAssetsNamespace(draft))
}

func (a draftAssets) DraftPublishedTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error {
	if err := a.objects.Snapshot(ctx, tx, draftAssetsNamespace(draft), versionAssetsNamespace(version)); err != nil {
		return err
	}
	return a.objects.Remove(ctx, tx, draftAssetsNamespace(draft))
}

func (a draftAssets) DraftDeletedTx(ctx context.Context, tx *sql.Tx, draft string) error {
	return a.objects.Remove(ctx, tx, draftAssetsNamespace(draft))
}

func (a draftAssets) DraftRestoredTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error {
	return a.objects.Replace(ctx, tx, versionAssetsNamespace(version), draftAssetsNamespace(draft))
}

func (a draftAssets) DraftUpdatedTx(ctx context.Context, tx *sql.Tx, draft string, version int64, takes []definitionsstore.AssetTake) error {
	keys := make([]objectstore.Take, len(takes))
	for at, take := range takes {
		keys[at] = objectstore.Take{Key: take.Key, Expect: take.Expect, Mode: take.Mode}
	}
	return a.objects.TakeKeys(ctx, tx, versionAssetsNamespace(version), draftAssetsNamespace(draft), keys)
}

func (a draftAssets) StatesTx(ctx context.Context, tx *sql.Tx, draft string, version int64) (before, after map[string]objects.FileState, err error) {
	if before, err = a.objects.States(ctx, tx, versionAssetsNamespace(version)); err != nil {
		return nil, nil, err
	}
	after, err = a.objects.States(ctx, tx, draftAssetsNamespace(draft))
	return before, after, err
}

// assetState identifies an asset file by its content and permissions.
type assetState struct {
	Kind string `json:"kind"`
	ETag string `json:"etag"`
	Mode uint32 `json:"mode"`
}

// assetStates lists every key of a namespace with its state.
func (s *server) assetStates(ctx context.Context, namespace string) (map[string]assetState, error) {
	files, err := s.listFiles(ctx, namespace, "")
	if err != nil {
		return nil, err
	}
	states := make(map[string]assetState, len(files))
	for _, file := range files {
		states[file.Key] = assetState{Kind: file.Kind, ETag: file.ETag, Mode: file.Mode}
	}
	return states, nil
}

// mergeAssets combines independent asset changes and reports conflicting files.
func mergeAssets(base, mine, theirs map[string]assetState) ([]definitionsstore.AssetTake, []api.MergeConflict) {
	keys := map[string]bool{}
	for _, states := range []map[string]assetState{base, mine, theirs} {
		for key := range states {
			keys[key] = true
		}
	}
	var takes []definitionsstore.AssetTake
	var conflicts []api.MergeConflict
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		baseAsset, draftAsset, publishedAsset := base[key], mine[key], theirs[key]
		switch {
		case draftAsset == publishedAsset, baseAsset == publishedAsset:
		case baseAsset == draftAsset:
			takes = append(takes, definitionsstore.AssetTake{Key: key, Expect: draftAsset.ETag, Mode: draftAsset.Mode})
		default:
			conflicts = append(conflicts, api.MergeConflict{Path: []any{"assets", key}, Base: assetValue(baseAsset), Mine: assetValue(draftAsset), Theirs: assetValue(publishedAsset)})
		}
	}
	return takes, conflicts
}

func assetValue(state assetState) any {
	if state.ETag == "" {
		return nil
	}
	return state
}
