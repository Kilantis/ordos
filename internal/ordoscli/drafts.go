package ordoscli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/documents"
)

// Draft edits preserve untouched collections and definition fields. Only publish
// changes the active definitions.
type definitionsDraft struct {
	ID          string                     `json:"id"`
	ETag        string                     `json:"etag"`
	Revision    int64                      `json:"revision"`
	Definitions map[string]json.RawMessage `json:"definitions"`
}

// A draft can contain many definitions; this matches the API's body limit.
const maxDefinitionsDraftBytes = 16 << 20

func createDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "name of the draft")
	from := p.flags.Int64("from", 0, "copy published `VERSION` instead of the current version")
	empty := p.flags.Bool("empty", false, "start from no definitions and no assets")
	if _, err := p.read(0); err != nil {
		return err
	}
	if *from < 0 {
		return &mistyped{err: errors.New("--from takes a version number from 1")}
	}
	if *empty && *from != 0 {
		return &mistyped{err: errors.New("--empty and --from cannot be combined")}
	}
	return callDefinition(ctx, c, out, http.MethodPost, []string{"definitions", "drafts"}, nil, api.DraftCreation{Name: *name, From: *from, Empty: *empty})
}

// listDefinitionsDrafts shows every draft, the most recently saved first.
func listDefinitionsDrafts(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	drafts, err := listDrafts(ctx, c)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(drafts))
	for _, draft := range drafts {
		changes := "-"
		if draft.Changes != nil {
			changes = strconv.Itoa(*draft.Changes)
		}
		row := []string{draft.ID, draftName(draft), strconv.FormatInt(draft.BaseVersion, 10), strconv.FormatInt(draft.Revision, 10), changes, draft.Author, showTime(draft.SavedAt)}
		for index, value := range row {
			if value == "" {
				row[index] = "-"
			}
		}
		rows = append(rows, row)
	}
	return writeList(out, []string{"DRAFT", "NAME", "FROM", "REVISION", "CHANGES", "AUTHOR", "SAVED"}, rows)
}

func listDrafts(ctx context.Context, c *client) ([]api.DefinitionsDraftSummary, error) {
	var list api.DefinitionsDraftList
	if err := c.call(ctx, http.MethodGet, []string{"definitions", "drafts"}, nil, nil, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// draftName is the draft's name, or its creator's when it has none.
func draftName(draft api.DefinitionsDraftSummary) string {
	switch {
	case draft.Name != "":
		return draft.Name
	case draft.CreatedBy != "":
		return "draft by " + draft.CreatedBy
	}
	return ""
}

// onlyDraft returns the identifier of the only draft, refusing when there is
// none or several, which it lists.
func onlyDraft(ctx context.Context, c *client) (string, error) {
	drafts, err := listDrafts(ctx, c)
	if err != nil {
		return "", err
	}
	switch len(drafts) {
	case 0:
		return "", errors.New("no draft exists: create one with ordos definitions create")
	case 1:
		return drafts[0].ID, nil
	}
	names := make([]string, len(drafts))
	for at, draft := range drafts {
		names[at] = draft.ID
		if name := draftName(draft); name != "" {
			names[at] += " (" + name + ")"
		}
	}
	return "", fmt.Errorf("%d drafts exist; name one: %s", len(drafts), strings.Join(names, ", "))
}

// rebaseDefinitionsDraft brings a draft up to the current version.
func rebaseDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	prefer := p.flags.String("prefer", "", "settle every conflict with `mine` (the draft) or theirs (the current version)")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *prefer != "" && *prefer != "mine" && *prefer != "theirs" {
		return &mistyped{err: fmt.Errorf("--prefer takes mine or theirs, got %q", *prefer)}
	}
	draft, err := getDefinitionsDraft(ctx, c, named[0])
	if err != nil {
		return err
	}
	updated, err := rebaseDraft(ctx, c, out, draft.ID, draft.ETag, *prefer)
	if err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("draft %s revision %d starts from version %d", updated.ID, updated.Revision, updated.BaseVersion))
}

// rebaseDraft brings the draft read with etag up to the current version. The
// conflicts are settled with prefer; without it, they are listed and refuse
// the rebase.
func rebaseDraft(ctx context.Context, c *client, out io.Writer, id, etag, prefer string) (api.DefinitionsDraft, error) {
	path := draftPath(id)
	path[len(path)-1] += ":rebase"
	var updated api.DefinitionsDraft
	err := c.call(ctx, http.MethodPost, path, nil, api.DraftRebase{ETag: etag}, &updated)
	conflicts := mergeConflicts(err)
	if conflicts == nil {
		return updated, err
	}
	if prefer == "" {
		for _, conflict := range conflicts {
			if err := writeLine(out, "conflict at "+showPath(conflict.Path)); err != nil {
				return updated, err
			}
		}
		return updated, fmt.Errorf("the rebase has %d conflicts: settle them with --prefer mine or --prefer theirs, or in the interface", len(conflicts))
	}
	resolutions := make([]api.MergeResolution, len(conflicts))
	for at, conflict := range conflicts {
		resolutions[at] = api.MergeResolution{Path: conflict.Path, Take: prefer}
	}
	err = c.call(ctx, http.MethodPost, path, nil, api.DraftRebase{ETag: etag, Resolutions: resolutions}, &updated)
	return updated, err
}

// mergeConflicts returns the conflicts a refused rebase lists, nil otherwise.
func mergeConflicts(err error) []api.MergeConflict {
	var failure *api.Failure
	if !errors.As(err, &failure) || failure.ErrorCode != api.Conflict {
		return nil
	}
	for _, detail := range failure.Details {
		if detail.Type == api.OfMergeConflicts {
			return detail.Conflicts
		}
	}
	return nil
}

// showPath writes a conflict path as workflows.build.steps[test].timeout.
func showPath(path []any) string {
	var text strings.Builder
	for at, part := range path {
		switch part := part.(type) {
		case string:
			if at > 0 {
				text.WriteByte('.')
			}
			text.WriteString(part)
		case map[string]any:
			fmt.Fprintf(&text, "[%v]", part["step"])
		default:
			fmt.Fprintf(&text, "[%v]", part)
		}
	}
	return text.String()
}

func readDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	published := p.flags.Bool("published", false, "read the published definitions instead of a draft")
	version := p.flags.Int64("version", 0, "read this published definitions `version` instead of a draft")
	named, err := parseFlags(p.flags, p.args)
	if err != nil {
		return &mistyped{err: err}
	}
	if len(named) > 1 {
		return &mistyped{err: fmt.Errorf("definitions read accepts at most one draft ID")}
	}
	if p.flagProvided("version") {
		switch {
		case *version < 1:
			return &mistyped{err: fmt.Errorf("--version must be a number from 1")}
		case *published:
			return &mistyped{err: fmt.Errorf("--version and --published read different definitions; give one")}
		case len(named) != 0:
			return &mistyped{err: fmt.Errorf("--version does not accept a draft ID")}
		}
		return callDefinition(ctx, c, out, http.MethodGet, versionPath(*version), nil, nil)
	}
	if *published {
		if len(named) != 0 {
			return &mistyped{err: fmt.Errorf("--published does not accept a draft ID")}
		}
		return callDefinition(ctx, c, out, http.MethodGet, []string{"definitions"}, nil, nil)
	}
	id := ""
	if len(named) == 1 {
		id = named[0]
	} else if id, err = onlyDraft(ctx, c); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, draftPath(id), nil, nil)
}

func saveDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	file := p.flags.String("file", "", "JSON or YAML draft file; - reads standard input")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *file == "" {
		return &mistyped{err: fmt.Errorf("--file is required")}
	}
	body, err := readDraftFile(*file)
	if err != nil {
		return err
	}
	var draft definitionsDraft
	if err := json.Unmarshal(body, &draft); err != nil {
		return fmt.Errorf("read draft: %w", err)
	}
	if draft.ID != "" && draft.ID != named[0] {
		return fmt.Errorf("draft file ID %q does not match %q", draft.ID, named[0])
	}
	draft.ID = named[0]
	return putDefinitionsDraft(ctx, c, out, draft)
}

func readDraftFile(name string) (json.RawMessage, error) {
	input := io.Reader(os.Stdin)
	if name != "-" {
		file, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		input = file
	}
	content, err := readAtMost(input, name, maxDefinitionsDraftBytes)
	if err != nil {
		return nil, err
	}
	return documents.ToJSON(content, maxDefinitionsDraftBytes)
}

func checkDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return checkDraft(ctx, c, out, named[0])
}

// checkDraft validates a draft and shows what publishing it changes in the
// roles of workflows and jobs.
func checkDraft(ctx context.Context, c *client, out io.Writer, id string) error {
	path := draftPath(id)
	path[len(path)-1] += ":validate"
	var check api.DraftCheck
	if err := c.call(ctx, http.MethodPost, path, nil, nil, &check); err != nil {
		return err
	}
	return writeRoleChanges(out, check.RoleChanges)
}

func publishDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	metadata := metadataFlag{}
	p.flags.Var(metadata, "meta", "`key=value` recorded with the published version; repeat for several keys")
	rebase := p.flags.Bool("rebase", false, "first bring a draft that started from an earlier version up to the current one")
	asIs := p.flags.Bool("as-is", false, "publish a draft that started from an earlier version as it is, replacing the current version's contents")
	versionName := versionNameFlag(p)
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *rebase && *asIs {
		return &mistyped{err: errors.New("--rebase and --as-is exclude each other; give one")}
	}
	if err := metadata.validate(); err != nil {
		return err
	}
	if err := checkVersionName(*versionName); err != nil {
		return err
	}
	draft, err := getDefinitionsDraft(ctx, c, named[0])
	if err != nil {
		return err
	}
	if *rebase {
		updated, err := rebaseDraft(ctx, c, out, draft.ID, draft.ETag, "")
		if err != nil {
			return err
		}
		draft.ETag = updated.ETag
	}
	version, err := publishDraft(ctx, c, draft.ID, draft.ETag, *versionName, metadata, *asIs)
	if behind := behindOf(err); behind != nil {
		return fmt.Errorf("draft %s started from version %s and the current version is %s: publish with --rebase to bring it up to date first, or with --as-is to replace the current version's contents", draft.ID, behind.Args["baseVersion"], behind.Args["currentVersion"])
	}
	if err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("draft %s published as version %d", draft.ID, version.Version))
}

// publishDraft publishes the revision identified by etag.
func publishDraft(ctx context.Context, c *client, id, etag, name string, metadata metadataFlag, asIs bool) (api.DefinitionsVersionSummary, error) {
	var version api.DefinitionsVersionSummary
	publication := api.DraftPublication{Name: name, Metadata: metadata, AsIs: asIs}
	if len(metadata) == 0 {
		publication.Metadata = nil
	}
	path := draftPath(id)
	path[len(path)-1] += ":publish"
	err := c.call(ctx, http.MethodPost, path, url.Values{"etag": {etag}}, publication, &version)
	return version, err
}

// behindOf returns the refusal to publish a draft that started from another
// version than the current one, nil for any other error.
func behindOf(err error) *api.Failure {
	var failure *api.Failure
	if errors.As(err, &failure) && failure.ErrorCode == api.Conflict && failure.Args["baseVersion"] != "" {
		return failure
	}
	return nil
}

func deleteDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to delete any other revision of the draft than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	query := url.Values{}
	if etag != "" {
		query.Set("etag", etag)
	}
	return c.call(ctx, http.MethodDelete, draftPath(named[0]), query, nil, nil)
}

func draftPath(id string) []string { return []string{"definitions", "drafts", id} }

func getDefinitionsDraft(ctx context.Context, c *client, id string) (definitionsDraft, error) {
	var draft definitionsDraft
	if err := c.call(ctx, http.MethodGet, draftPath(id), nil, nil, &draft); err != nil {
		return draft, err
	}
	if draft.ID != id || draft.Definitions == nil {
		return draft, fmt.Errorf("server returned an invalid draft for %q", id)
	}
	return draft, nil
}

func putDefinitionsDraft(ctx context.Context, c *client, out io.Writer, draft definitionsDraft) error {
	if draft.Definitions == nil {
		return fmt.Errorf("draft requires a definitions object")
	}
	body := struct {
		ETag        string                     `json:"etag"`
		Definitions map[string]json.RawMessage `json:"definitions"`
	}{draft.ETag, draft.Definitions}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if len(encoded) > maxDefinitionsDraftBytes {
		return fmt.Errorf("draft exceeds the %d-byte API request limit", maxDefinitionsDraftBytes)
	}
	return callDefinition(ctx, c, out, http.MethodPut, draftPath(draft.ID), nil, json.RawMessage(encoded))
}

func draftCollection(draft definitionsDraft, collection string) (map[string]json.RawMessage, error) {
	definitions := map[string]json.RawMessage{}
	if raw := draft.Definitions[collection]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &definitions); err != nil || definitions == nil {
			return nil, fmt.Errorf("draft collection %q must be an object", collection)
		}
	}
	return definitions, nil
}

func editDraftDefinition(ctx context.Context, c *client, out io.Writer, p *parser, collection, operation string) error {
	draftID := p.flags.String("draft", "", "draft to edit; changes are not published")
	file := ""
	if operation != "delete" {
		p.flags.StringVar(&file, "file", "", "JSON or YAML definition file; - reads standard input")
	}
	count := 1
	if operation == "create" {
		count = 0
	}
	named, err := p.read(count)
	if err != nil {
		return err
	}
	if *draftID == "" {
		return &mistyped{err: fmt.Errorf("--draft is required; definitions are edited in a draft (ordos definitions list)")}
	}
	if operation != "delete" && file == "" {
		return &mistyped{err: fmt.Errorf("--file is required")}
	}
	kind := strings.TrimSuffix(collection, "s")
	var id string
	var body json.RawMessage
	if operation != "delete" {
		if id, body, err = readDefinitionObject(file, kind); err != nil {
			return err
		}
	}
	if operation != "create" {
		if id != "" && id != named[0] {
			return fmt.Errorf("%s: the file declares %s %q, not %q", file, kind, id, named[0])
		}
		id = named[0]
	}
	draft, err := getDefinitionsDraft(ctx, c, *draftID)
	if err != nil {
		return err
	}
	definitions, err := draftCollection(draft, collection)
	if err != nil {
		return err
	}
	_, exists := definitions[id]
	if operation == "create" && exists {
		return fmt.Errorf("%s %q already exists in draft %s", kind, id, *draftID)
	}
	if operation != "create" && !exists {
		return fmt.Errorf("%s %q does not exist in draft %s", kind, id, *draftID)
	}
	if operation == "delete" {
		delete(definitions, id)
	} else {
		definitions[id] = body
	}
	draft.Definitions[collection], err = json.Marshal(definitions)
	if err != nil {
		return err
	}
	return putDefinitionsDraft(ctx, c, out, draft)
}

// readDefinitionObject reads a file whose documents declare one workflow or one
// trigger, and nothing else.
func readDefinitionObject(file, kind string) (string, json.RawMessage, error) {
	project, err := readProject(file, os.Stdin)
	if err != nil {
		return "", nil, err
	}
	declared, err := project.definitions(false)
	if err != nil {
		return "", nil, err
	}
	for at, object := range declared {
		if id, matches := strings.CutPrefix(at, kind+"s/"); matches && len(declared) == 1 && !project.hasConfiguration() {
			return id, object.Value, nil
		}
	}
	return "", nil, fmt.Errorf("%s: the file must declare one %s and nothing else", file, kind)
}
