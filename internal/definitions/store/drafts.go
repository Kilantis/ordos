package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/google/uuid"
)

// SetWorkflowPublisher connects workflow-owned dependency validation. Configure
// it before serving requests; the callback must use the supplied transaction.
func (s *Store) SetWorkflowPublisher(publish func(context.Context, *sql.Tx, map[string]workflow.Spec[definitions.Job]) error) {
	s.publishWorkflows = publish
}

// DraftAssets keeps the files that travel with the definitions: those of the
// draft, and those of each published version. Each method runs in the
// transaction that changes the draft.
type DraftAssets interface {
	// DraftCreatedTx gives a new draft a copy of version's assets; version is
	// zero before the first publication.
	DraftCreatedTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error
	// DraftPublishedTx makes the draft's assets those of version, and
	// removes the draft's.
	DraftPublishedTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error
	DraftDeletedTx(ctx context.Context, tx *sql.Tx, draft string) error
	// DraftRestoredTx replaces the draft's assets with a copy of version's.
	DraftRestoredTx(ctx context.Context, tx *sql.Tx, draft string, version int64) error
	// DraftUpdatedTx gives each listed key of the draft's assets the content
	// version has under that key, or removes it where version has none. A key
	// whose draft content or mode changed since it was read is refused.
	DraftUpdatedTx(ctx context.Context, tx *sql.Tx, draft string, version int64, takes []AssetTake) error
	// StatesTx lists the assets of version and those of the draft by key, each
	// with a state that changes with the file.
	StatesTx(ctx context.Context, tx *sql.Tx, draft string, version int64) (published, drafted map[string]objects.FileState, err error)
}

// AssetTake names a draft asset an update takes from the version it updates
// from. Expect and Mode identify the draft file; an empty Expect means absent.
type AssetTake struct {
	Key, Expect string
	Mode        uint32
	// Replaces is set when the draft gives up its own change of the asset.
	Replaces bool
}

// SetDraftAssets connects the assets of drafts and versions. Configure it
// before serving requests.
func (s *Store) SetDraftAssets(assets DraftAssets) { s.assets = assets }

// CreateDraft copies the current version into a new draft.
func (s *Store) CreateDraft(ctx context.Context, edit definitions.DraftEdit) (definitions.Draft, error) {
	return s.CreateDraftFrom(ctx, edit, definitions.DraftStart{})
}

// CreateDraftFrom copies the definitions and assets of version start.From, or
// of the current version when it is zero, into revision 1 of a new draft
// written by edit. The draft starts from that version.
func (s *Store) CreateDraftFrom(ctx context.Context, edit definitions.DraftEdit, start definitions.DraftStart) (definitions.Draft, error) {
	if err := definitions.CheckDraftName(start.Name); err != nil {
		return definitions.Draft{}, err
	}
	if start.Empty && start.From != 0 {
		return definitions.Draft{}, &definitions.Refusal{Faults: []definitions.Fault{{Field: "empty", Want: "no starting version with an empty draft", Got: fmt.Sprintf("from %d", start.From)}}}
	}
	draft := definitions.Draft{ID: uuid.NewString(), Revision: 1, Name: start.Name, Author: edit.Author, CreatedBy: edit.Author, SavedAt: edit.At.UTC()}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.CurrentVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		draft.BaseVersion = start.From
		if start.Empty {
			draft.Definitions = definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{}, Endpoints: map[string]definitions.EndpointDeclaration{}}
		} else if start.From == 0 || start.From == current {
			draft.BaseVersion = current
			snapshot, err := s.SnapshotTx(ctx, tx)
			if err != nil {
				return err
			}
			draft.Definitions = snapshot.Definitions()
		} else {
			if err := s.versionExists(ctx, tx, start.From); err != nil {
				return err
			}
			if draft.Definitions, err = s.versionDefinitions(ctx, tx, start.From); err != nil {
				return err
			}
		}
		data, err := json.Marshal(draft.Definitions)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &draft.Definitions); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"definitions_drafts (id, definitions, name, base_version) VALUES (?, ?, ?, ?)", draft.ID, string(data), draft.Name, draft.BaseVersion); err != nil {
			return err
		}
		if s.assets != nil {
			if err := s.assets.DraftCreatedTx(ctx, tx, draft.ID, draft.BaseVersion); err != nil {
				return err
			}
		}
		draft.AssetsETag, err = s.assetsETag(ctx, tx, draft.ID)
		if err != nil {
			return err
		}
		return s.recordDraft(ctx, tx, draft.ID, draft.Revision, string(data), edit)
	})
	if err != nil {
		return definitions.Draft{}, err
	}
	return draft, nil
}

// allowEdit asks whether the author of an edit may affect what it changes in
// the draft at revision. affected receives that draft.
func (s *Store) allowEdit(ctx context.Context, tx *sql.Tx, id string, revision int64, allow definitions.AllowPaths, affected func(definitions.Draft) ([]string, error)) error {
	if allow == nil {
		return nil
	}
	draft, err := s.readDraft(ctx, tx, id)
	if err != nil {
		return err
	}
	if draft.Revision != revision {
		return draft.Changed()
	}
	paths, err := affected(draft)
	if err != nil {
		return err
	}
	return allow(paths)
}

// compareDraft checks the changes against a version and returns the keys the
// worker can place. Links count for authorization but never enter the archive.
func (s *Store) compareDraft(ctx context.Context, tx *sql.Tx, draft definitions.Draft, version int64, allow definitions.AllowPaths) ([]string, error) {
	var published, drafted map[string]objects.FileState
	var err error
	if s.assets != nil {
		published, drafted, err = s.assets.StatesTx(ctx, tx, draft.ID, version)
		if err != nil {
			return nil, err
		}
	}
	var changed []string
	for key, state := range published {
		if drafted[key] != state {
			changed = append(changed, key)
		}
	}
	for key := range drafted {
		if _, exists := published[key]; !exists {
			changed = append(changed, key)
		}
	}
	if err := s.allowChange(ctx, tx, draft.Definitions, changed, version, allow); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(drafted))
	for key, state := range drafted {
		if state.Kind != objects.Symlink {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// allowChange asks whether the author of a change to a version, or to no
// definitions when it is zero, may affect what it changes.
func (s *Store) allowChange(ctx context.Context, tx *sql.Tx, after definitions.Definitions, resources []string, version int64, allow definitions.AllowPaths) error {
	if allow == nil {
		return nil
	}
	change := definitions.Change{After: after, Resources: resources}
	if version > 0 {
		var err error
		if change.Before, err = s.versionDefinitions(ctx, tx, version); err != nil {
			return err
		}
	}
	paths, err := change.Paths()
	if err != nil {
		return err
	}
	return allow(paths)
}

func (s *Store) versionExists(ctx context.Context, tx *sql.Tx, number int64) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.prefix+"definitions_versions WHERE number = ?)", number).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return definitions.ErrNoVersion
	}
	return nil
}

// RestoreVersion replaces the definitions and assets of the draft at revision
// with those of a published version, recording the next revision as written
// by edit. The draft keeps the version it started from, so publishing it
// brings that version's contents back. A draft at another revision is refused
// like SaveDraft.
func (s *Store) RestoreVersion(ctx context.Context, id string, number, revision int64, edit definitions.DraftEdit) (definitions.Draft, error) {
	draft := definitions.Draft{ID: id, Revision: revision + 1, Author: edit.Author, SavedAt: edit.At.UTC()}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.versionExists(ctx, tx, number); err != nil {
			return err
		}
		defs, err := s.versionDefinitions(ctx, tx, number)
		if err != nil {
			return err
		}
		data, err := json.Marshal(defs)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &draft.Definitions); err != nil {
			return err
		}
		if edit.Allow != nil {
			replaced, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			if replaced.Revision != revision {
				return replaced.Changed()
			}
			if _, err := s.compareDraft(ctx, tx, replaced, number, edit.Allow); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+s.prefix+"definitions_drafts SET definitions = ?, revision = revision + 1 WHERE id = ? AND revision = ?", string(data), id, revision)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated == 0 {
			current, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			return current.Changed()
		}
		if s.assets != nil {
			if err := s.assets.DraftRestoredTx(ctx, tx, id, number); err != nil {
				return err
			}
		}
		if err := s.readHeader(ctx, tx, &draft); err != nil {
			return err
		}
		draft.AssetsETag, err = s.assetsETag(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.recordDraft(ctx, tx, id, draft.Revision, string(data), edit)
	})
	if err != nil {
		return definitions.Draft{}, err
	}
	return draft, nil
}

// readHeader fills the name, starting version and creator of the draft.
func (s *Store) readHeader(ctx context.Context, tx *sql.Tx, draft *definitions.Draft) error {
	var creator sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT d.name, d.base_version, (SELECT author FROM "+s.prefix+"definitions_draft_revisions WHERE draft_id = d.id AND revision = 1) FROM "+s.prefix+"definitions_drafts d WHERE d.id = ?", draft.ID).Scan(&draft.Name, &draft.BaseVersion, &creator)
	if errors.Is(err, sql.ErrNoRows) {
		return definitions.ErrNoDraft
	}
	draft.CreatedBy = creator.String
	return err
}

// readDraft reads the current revision with its author and time.
func (s *Store) readDraft(ctx context.Context, tx *sql.Tx, id string) (definitions.Draft, error) {
	draft := definitions.Draft{ID: id}
	var data string
	var author, at, creator sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT d.definitions, d.revision, d.name, d.base_version, r.author, r.saved_at, (SELECT author FROM "+s.prefix+"definitions_draft_revisions WHERE draft_id = d.id AND revision = 1) FROM "+s.prefix+"definitions_drafts d LEFT JOIN "+s.prefix+"definitions_draft_revisions r ON r.draft_id = d.id AND r.revision = d.revision WHERE d.id = ?", id).Scan(&data, &draft.Revision, &draft.Name, &draft.BaseVersion, &author, &at, &creator)
	draft.CreatedBy = creator.String
	if errors.Is(err, sql.ErrNoRows) {
		return definitions.Draft{}, definitions.ErrNoDraft
	}
	if err != nil {
		return definitions.Draft{}, err
	}
	if draft.Author, draft.SavedAt, err = readEdit(author, at); err != nil {
		return definitions.Draft{}, fmt.Errorf("draft %s revision %d: %w", id, draft.Revision, err)
	}
	err = json.Unmarshal([]byte(data), &draft.Definitions)
	return draft, err
}

// CheckDraftRevisionTx prevents a file transfer authorized against one set of
// declarations from changing the resources of a later revision.
func (s *Store) CheckDraftRevisionTx(ctx context.Context, tx *sql.Tx, id string, revision int64) error {
	var current int64
	err := tx.QueryRowContext(ctx, "SELECT revision FROM "+s.prefix+"definitions_drafts WHERE id = ?", id).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return definitions.ErrNoDraft
	}
	if err != nil {
		return err
	}
	if current != revision {
		return definitions.ErrDraftChanged
	}
	return nil
}

func (s *Store) GetDraft(ctx context.Context, id string) (definitions.Draft, error) {
	var draft definitions.Draft
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) { draft, err = s.readDraft(ctx, tx, id); return err })
	return draft, err
}

// GetDraftWithAssets reads both versions in one snapshot. Asset uploads do
// not advance the revision of the definitions.
func (s *Store) GetDraftWithAssets(ctx context.Context, id string) (definitions.Draft, error) {
	var draft definitions.Draft
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		draft, err = s.readDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		draft.AssetsETag, err = s.assetsETag(ctx, tx, id)
		return err
	})
	return draft, err
}

func (s *Store) assetsETag(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	if s.assets == nil {
		return "", nil
	}
	_, files, err := s.assets.StatesTx(ctx, tx, id, 0)
	if err != nil {
		return "", err
	}
	return objects.FilesETag(files)
}

// ListDrafts returns every draft, the most recently saved first.
func (s *Store) ListDrafts(ctx context.Context) ([]definitions.Draft, error) {
	drafts := []definitions.Draft{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		// Saved times are UTC RFC3339Nano. Remove Z for ordering so a
		// shorter fractional part sorts before its later extensions.
		rows, err := tx.QueryContext(ctx, "SELECT d.id FROM "+s.prefix+"definitions_drafts d LEFT JOIN "+s.prefix+"definitions_draft_revisions r ON r.draft_id = d.id AND r.revision = d.revision ORDER BY rtrim(r.saved_at, 'Z') DESC, d.id")
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, id := range ids {
			draft, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			drafts = append(drafts, draft)
		}
		return nil
	})
	return drafts, err
}

// SaveDraft replaces the definitions of the draft at revision, recording the
// next revision as written by edit. A draft at another revision is refused
// with a DraftChangedError describing its current revision.
func (s *Store) SaveDraft(ctx context.Context, id string, defs definitions.Definitions, revision int64, edit definitions.DraftEdit) (definitions.Draft, error) {
	return s.SaveDraftWithAssets(ctx, id, defs, revision, edit, "", nil)
}

// SaveDraftWithAssets checks both versions before changing the catalog or draft.
func (s *Store) SaveDraftWithAssets(ctx context.Context, id string, defs definitions.Definitions, revision int64, edit definitions.DraftEdit, assetsETag string, apply func(context.Context, *sql.Tx) error) (definitions.Draft, error) {
	data, err := json.Marshal(defs)
	if err != nil {
		return definitions.Draft{}, err
	}
	draft := definitions.Draft{ID: id, Revision: revision + 1, Author: edit.Author, SavedAt: edit.At.UTC()}
	if err := json.Unmarshal(data, &draft.Definitions); err != nil {
		return definitions.Draft{}, err
	}
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.allowEdit(ctx, tx, id, revision, edit.Allow, func(replaced definitions.Draft) ([]string, error) {
			return definitions.Change{Before: replaced.Definitions, After: draft.Definitions}.Paths()
		}); err != nil {
			return err
		}
		if apply != nil {
			if err := s.checkDraftAssets(ctx, tx, id, assetsETag); err != nil {
				return err
			}
			if err := apply(ctx, tx); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+s.prefix+"definitions_drafts SET definitions = ?, revision = revision + 1 WHERE id = ? AND revision = ?", string(data), id, revision)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated == 0 {
			current, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			return current.Changed()
		}
		if err := s.readHeader(ctx, tx, &draft); err != nil {
			return err
		}
		draft.AssetsETag, err = s.assetsETag(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.recordDraft(ctx, tx, id, draft.Revision, string(data), edit)
	})
	if err != nil {
		return definitions.Draft{}, err
	}
	return draft, nil
}

// UpdateDraft replaces the definitions of the draft at revision with those an
// update from version computed, makes version its starting version, takes the
// listed assets from version, and records the next revision as written by
// edit. A draft at another revision is refused like SaveDraft.
func (s *Store) UpdateDraft(ctx context.Context, id string, defs definitions.Definitions, revision, version int64, assetsETag string, takes []AssetTake, edit definitions.DraftEdit) (definitions.Draft, error) {
	data, err := json.Marshal(defs)
	if err != nil {
		return definitions.Draft{}, err
	}
	draft := definitions.Draft{ID: id, Revision: revision + 1, Author: edit.Author, SavedAt: edit.At.UTC()}
	if err := json.Unmarshal(data, &draft.Definitions); err != nil {
		return definitions.Draft{}, err
	}
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.CurrentVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		if current != version {
			return definitions.ErrDraftChanged
		}
		if err := s.allowEdit(ctx, tx, id, revision, edit.Allow, func(replaced definitions.Draft) ([]string, error) {
			change := definitions.Change{Before: replaced.Definitions, After: draft.Definitions}
			for _, take := range takes {
				if take.Replaces {
					change.Resources = append(change.Resources, take.Key)
				}
			}
			var base definitions.Definitions
			if replaced.BaseVersion > 0 {
				var err error
				if base, err = s.versionDefinitions(ctx, tx, replaced.BaseVersion); err != nil {
					return nil, err
				}
			}
			published, err := s.versionDefinitions(ctx, tx, version)
			if err != nil {
				return nil, err
			}
			return change.PathsBeyond(base, published)
		}); err != nil {
			return err
		}
		if err := s.checkDraftAssets(ctx, tx, id, assetsETag); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+s.prefix+"definitions_drafts SET definitions = ?, base_version = ?, revision = revision + 1 WHERE id = ? AND revision = ?", string(data), version, id, revision)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated == 0 {
			current, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			return current.Changed()
		}
		if s.assets != nil && len(takes) > 0 {
			if err := s.assets.DraftUpdatedTx(ctx, tx, id, version, takes); err != nil {
				return err
			}
		}
		if err := s.readHeader(ctx, tx, &draft); err != nil {
			return err
		}
		draft.AssetsETag, err = s.assetsETag(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.recordDraft(ctx, tx, id, draft.Revision, string(data), edit)
	})
	if err != nil {
		return definitions.Draft{}, err
	}
	return draft, nil
}

// checkDraftAssets refuses a draft whose assets no longer have assetsETag. An
// empty tag omits the check.
func (s *Store) checkDraftAssets(ctx context.Context, tx *sql.Tx, id, assetsETag string) error {
	if assetsETag == "" {
		return nil
	}
	current, err := s.assetsETag(ctx, tx, id)
	if err != nil {
		return err
	}
	if current != assetsETag {
		return fmt.Errorf("draft assets changed: %w", definitions.ErrDraftChanged)
	}
	return nil
}

// DeleteDraft discards the draft if revision is zero or still current.
// allow receives the changes since the draft's base version.
func (s *Store) DeleteDraft(ctx context.Context, id string, revision int64, allow definitions.AllowPaths) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if allow != nil || revision != 0 {
			draft, err := s.readDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			if revision != 0 && draft.Revision != revision {
				return draft.Changed()
			}
			if allow != nil {
				if _, err := s.compareDraft(ctx, tx, draft, draft.BaseVersion, allow); err != nil {
					return err
				}
			}
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.prefix+"definitions_drafts WHERE id = ?", id)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if deleted == 0 {
			return definitions.ErrNoDraft
		}
		if s.assets != nil {
			return s.assets.DraftDeletedTx(ctx, tx, id)
		}
		return nil
	})
}

var errDraftChecked = errors.New("draft validated; roll back candidate")

// CheckDraft exercises publication in a transaction that is always rolled back.
// A later publication repeats these checks against the then-current dependencies.
func (s *Store) CheckDraft(ctx context.Context, id string, checks definitions.PublicationChecks) error {
	_, err := s.publishDraft(ctx, id, 0, nil, checks)
	// A joined error also reports a rollback failure.
	if err == errDraftChecked {
		return nil
	}
	return err
}

// CheckDefinitions makes the same checks for definitions that no draft holds.
func (s *Store) CheckDefinitions(ctx context.Context, candidate definitions.Candidate, checks definitions.PublicationChecks) error {
	if s.publishWorkflows == nil {
		return errors.New("definitions publication requires a workflow publisher")
	}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.CurrentVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.allowChange(ctx, tx, candidate.Definitions, candidate.Changed, current, checks.Allow); err != nil {
			return err
		}
		if err := s.stage(ctx, tx, candidate.Definitions, candidate.Resources, checks); err != nil {
			return err
		}
		return errDraftChecked
	})
	// A joined error also reports a rollback failure.
	if err == errDraftChecked {
		return nil
	}
	return err
}

// stage replaces the published definitions and their roles.
func (s *Store) stage(ctx context.Context, tx *sql.Tx, defs definitions.Definitions, resources []string, checks definitions.PublicationChecks) error {
	if err := s.stageDefinitions(ctx, tx, defs, resources); err != nil {
		return err
	}
	if checks.Roles == nil {
		return nil
	}
	return checks.Roles(ctx, tx, defs)
}

// PublishDraft consumes the draft after publication and records the published
// definitions as a new version, whose number it returns. A draft that started
// from another version than the current one is refused with a
// DraftBehindError unless publication.AsIs. Other drafts remain. Retrying a
// successful publication whose response was lost returns ErrNoDraft without
// republishing.
func (s *Store) PublishDraft(ctx context.Context, id string, revision int64, publication definitions.Publication) (int64, error) {
	if err := definitions.CheckVersionMetadata(publication.Metadata); err != nil {
		return 0, err
	}
	if err := definitions.CheckVersionName(publication.Name); err != nil {
		return 0, err
	}
	return s.publishDraft(ctx, id, revision, &publication, publication.PublicationChecks)
}

// publishDraft only checks the draft when publication is nil.
func (s *Store) publishDraft(ctx context.Context, id string, revision int64, publication *definitions.Publication, checks definitions.PublicationChecks) (int64, error) {
	if s.publishWorkflows == nil {
		return 0, errors.New("definitions publication requires a workflow publisher")
	}
	var version int64
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		draft, err := s.readDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if publication != nil && draft.Revision != revision {
			return draft.Changed()
		}
		current, err := s.CurrentVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		if publication != nil {
			if !publication.AsIs && draft.BaseVersion != current {
				return &definitions.DraftBehindError{Base: draft.BaseVersion, Current: current}
			}
			if err := s.checkDraftAssets(ctx, tx, id, publication.AssetsETag); err != nil {
				return err
			}
		}
		resources, err := s.compareDraft(ctx, tx, draft, current, checks.Allow)
		if err != nil {
			return err
		}
		if err := s.stage(ctx, tx, draft.Definitions, resources, checks); err != nil {
			return err
		}
		if publication == nil {
			return errDraftChecked
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.prefix+"definitions_drafts WHERE id = ?", id); err != nil {
			return err
		}
		version, err = s.recordVersion(ctx, tx, *publication, draft.Definitions)
		if err != nil || s.assets == nil {
			return err
		}
		return s.assets.DraftPublishedTx(ctx, tx, id, version)
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

// stageDefinitions validates the candidate against its resources before replacing the published definitions.
func (s *Store) stageDefinitions(ctx context.Context, tx *sql.Tx, defs definitions.Definitions, resources []string) error {
	previous, err := s.SnapshotTx(ctx, tx)
	if err != nil {
		return err
	}
	var refusal definitions.Refusal
	if err := definitions.CheckIDs(defs); err != nil {
		var invalid *definitions.Refusal
		if !errors.As(err, &invalid) {
			return err
		}
		refusal.Faults = invalid.Faults
	}
	// Runs keep the variables used by their workflow.
	snapshot := Snapshot{Workflows: make(map[string]workflow.Spec[definitions.Job], len(defs.Workflows)), Variables: defs.Variables, Experiments: defs.Experiments, Prompts: defs.Prompts, Context: defs.Context, Elements: defs.Elements, Resources: resources}
	for id, spec := range defs.Workflows {
		snapshot.Workflows[id] = definitions.WithVersionVariables(spec, defs)
	}
	for _, id := range slices.Sorted(maps.Keys(defs.Endpoints)) {
		snapshot.Endpoints = append(snapshot.Endpoints, definitions.HookEndpoint{ID: id, Definition: defs.Endpoints[id]})
	}
	if err := s.validate(ctx, tx, snapshot); err != nil {
		var invalid *definitions.Refusal
		if !errors.As(err, &invalid) {
			return err
		}
		// The engine refuses the same workflow identifiers, repeating them as
		// they are.
		for _, fault := range invalid.Faults {
			if !slices.ContainsFunc(refusal.Faults, func(id definitions.Fault) bool { return id.Field == fault.Field }) {
				refusal.Faults = append(refusal.Faults, fault)
			}
		}
	}
	if len(refusal.Faults) > 0 {
		return &refusal
	}
	// Clear only dependency links while staging; unchanged declarations retain
	// their revision and insertion order, and workflows retain pause status.
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.prefix+"hook_workflows"); err != nil {
		return err
	}
	for _, endpoint := range snapshot.Endpoints {
		data, err := json.Marshal(endpoint.Definition)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"hook_endpoints (id, definition) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET definition = excluded.definition, revision = revision + 1 WHERE definition <> excluded.definition", endpoint.ID, string(data))
		if err != nil {
			return err
		}
	}
	for _, endpoint := range previous.Endpoints {
		if _, exists := defs.Endpoints[endpoint.ID]; exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.prefix+"hook_endpoints WHERE id = ?", endpoint.ID); err != nil {
			return err
		}
	}
	if err := s.publishWorkflows(ctx, tx, snapshot.Workflows); err != nil {
		return err
	}
	// Link every workflow to the endpoints it subscribes to. Validation above
	// already rejected a subscription naming an endpoint outside this draft,
	// so every Endpoint here has a matching row from the upserts above.
	for _, id := range slices.Sorted(maps.Keys(defs.Workflows)) {
		seen := make(map[string]bool)
		for _, subscription := range defs.Workflows[id].Triggers {
			if seen[subscription.Endpoint] {
				continue
			}
			seen[subscription.Endpoint] = true
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"hook_workflows (endpoint_id, workflow_id) VALUES (?, ?)", subscription.Endpoint, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// recordDraft keeps a revision readable until the draft is published or
// discarded. An empty author or a zero time is stored as absent.
func (s *Store) recordDraft(ctx context.Context, tx *sql.Tx, id string, revision int64, data string, edit definitions.DraftEdit) error {
	var author, at sql.NullString
	if edit.Author != "" {
		author = sql.NullString{String: edit.Author, Valid: true}
	}
	if !edit.At.IsZero() {
		at = sql.NullString{String: edit.At.UTC().Format(time.RFC3339Nano), Valid: true}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+s.prefix+"definitions_draft_revisions (draft_id, revision, definitions, author, saved_at) VALUES (?, ?, ?, ?, ?)", id, revision, data, author, at)
	return err
}

// readEdit decodes the author and time stored with a revision.
func readEdit(author, at sql.NullString) (string, time.Time, error) {
	if !at.Valid {
		return author.String, time.Time{}, nil
	}
	saved, err := time.Parse(time.RFC3339Nano, at.String)
	return author.String, saved, err
}

// GetDraftRevision reads one revision of a draft that still exists, with its
// author and time when they were recorded, and the draft's name, creator and
// current starting version.
func (s *Store) GetDraftRevision(ctx context.Context, id string, revision int64) (definitions.Draft, error) {
	draft := definitions.Draft{ID: id, Revision: revision}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var data string
		var author, at sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT definitions, author, saved_at FROM "+s.prefix+"definitions_draft_revisions WHERE draft_id = ? AND revision = ?", id, revision).Scan(&data, &author, &at)
		if errors.Is(err, sql.ErrNoRows) {
			return definitions.ErrNoDraft
		}
		if err != nil {
			return err
		}
		if draft.Author, draft.SavedAt, err = readEdit(author, at); err != nil {
			return fmt.Errorf("draft %s revision %d: %w", id, revision, err)
		}
		if err := s.readHeader(ctx, tx, &draft); err != nil {
			return err
		}
		return json.Unmarshal([]byte(data), &draft.Definitions)
	})
	return draft, err
}
