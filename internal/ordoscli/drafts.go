package ordoscli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions/folder"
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
	body, err := readDefinitionInput(*file, os.Stdin, maxDefinitionsDraftBytes)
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
	for _, change := range check.RoleChanges {
		var roles []string
		for _, added := range change.Add {
			roles = append(roles, "+"+added.String())
		}
		for _, removed := range change.Remove {
			roles = append(roles, "-"+removed.String())
		}
		line := fmt.Sprintf("roles of %s: %s", change.Principal, strings.Join(roles, ", "))
		if change.Refused != "" {
			line += "; you may not publish this change: " + change.Refused
		}
		if err := writeLine(out, line); err != nil {
			return err
		}
	}
	return nil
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
	var failure *api.Failure
	if errors.As(err, &failure) && failure.ErrorCode == api.Conflict && failure.Args["baseVersion"] != "" {
		return version, fmt.Errorf("draft %s started from version %s and the current version is %s: publish with --rebase to bring it up to date first, or with --as-is to replace the current version's contents", id, failure.Args["baseVersion"], failure.Args["currentVersion"])
	}
	return version, err
}

func deleteDefinitionsDraft(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, draftPath(named[0]), nil, nil, nil)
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
	var definition folder.Document
	if operation != "delete" {
		body, err := readDefinitionFile(file, os.Stdin)
		if err != nil {
			return err
		}
		definition, err = folder.Decode(body)
		if err != nil {
			return fmt.Errorf("read definition: %w", err)
		}
		read := directoryReader(filepath.Dir(file))
		if file == "-" {
			read = func(string) ([]byte, error) {
				return nil, errors.New("a prompt read from a file needs a definition file, not standard input")
			}
		}
		if err := definition.ReadPromptFiles(filepath.Base(file), read); err != nil {
			return fmt.Errorf("read definition: %w", err)
		}
		if definition.Type != "" && definition.Type != kind {
			if _, err := folder.Collection(definition.Type); err != nil {
				return err
			}
			return fmt.Errorf("definition type %q does not match this command", definition.Type)
		}
	}
	if operation != "create" {
		if definition.ID != "" && definition.ID != named[0] {
			return fmt.Errorf("definition ID %q does not match %q", definition.ID, named[0])
		}
		definition.ID = named[0]
	}
	if definition.ID == "" {
		return errors.New("definition requires an id")
	}
	var body json.RawMessage
	if operation != "delete" {
		if body, err = definition.Body(kind); err != nil {
			return fmt.Errorf("read definition: %w", err)
		}
	}
	draft, err := getDefinitionsDraft(ctx, c, *draftID)
	if err != nil {
		return err
	}
	definitions, err := draftCollection(draft, collection)
	if err != nil {
		return err
	}
	_, exists := definitions[definition.ID]
	if operation == "create" && exists {
		return fmt.Errorf("definition %q already exists in draft %q", definition.ID, draft.ID)
	}
	if operation != "create" && !exists {
		return fmt.Errorf("definition %q does not exist in draft %q", definition.ID, draft.ID)
	}
	if operation == "delete" {
		delete(definitions, definition.ID)
	} else {
		definitions[definition.ID] = body
	}
	draft.Definitions[collection], err = json.Marshal(definitions)
	if err != nil {
		return err
	}
	return putDefinitionsDraft(ctx, c, out, draft)
}

func syncDefinitions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	replace := p.flags.Bool("replace", false, "replace all draft definitions instead of merging by ID")
	named, err := p.read(2)
	if err != nil {
		return err
	}
	draft, err := getDefinitionsDraft(ctx, c, named[0])
	if err != nil {
		return err
	}
	if *replace {
		draft.Definitions = map[string]json.RawMessage{}
	}
	collections := make(map[string]map[string]json.RawMessage)
	for _, name := range []string{"workflows", "triggers", "variables", "experiments", "prompts", "elements"} {
		collections[name], err = draftCollection(draft, name)
		if err != nil {
			return err
		}
	}
	context, err := readDefinitionsDirectory(named[1], collections)
	if err != nil {
		return err
	}
	if context != nil {
		draft.Definitions["context"] = context
	}
	for name, definitions := range collections {
		draft.Definitions[name], err = json.Marshal(definitions)
		if err != nil {
			return err
		}
	}
	return putDefinitionsDraft(ctx, c, out, draft)
}

// readVariablesFile adds the variables and experiments of a variables file to
// their collections; a name already read from another file is refused.
func readVariablesFile(path, name string, body []byte, collections map[string]map[string]json.RawMessage, seen map[string]string) error {
	declared, err := folder.Variables(map[string][]byte{name: body})
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := addDeclared(path, "variable", declared.Variables, collections["variables"], seen); err != nil {
		return err
	}
	return addDeclared(path, "experiment", declared.Experiments, collections["experiments"], seen)
}

func addDeclared[T any](path, kind string, declared map[string]T, collection map[string]json.RawMessage, seen map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		identity := kind + "/" + name
		if previous, exists := seen[identity]; exists {
			return fmt.Errorf("%s: duplicate %s %q, also found in %s", path, kind, name, previous)
		}
		seen[identity] = path
		encoded, err := json.Marshal(declared[name])
		if err != nil {
			return err
		}
		collection[name] = encoded
	}
	return nil
}

// readProjectFile adds prompts and element declarations, and returns the
// declared project context. Duplicate prompt names and element types
// across files are rejected.
func readProjectFile(path, name string, body []byte, read folder.Reader, prompts, declared map[string]json.RawMessage, seen map[string]string) ([]json.RawMessage, error) {
	project, err := folder.ReadProject(map[string][]byte{name: body}, read)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, typ := range slices.Sorted(maps.Keys(project.Elements)) {
		identity := "elements/" + typ
		if previous, exists := seen[identity]; exists {
			return nil, fmt.Errorf("%s: duplicate element type %q, also found in %s", path, typ, previous)
		}
		seen[identity] = path
		if declared == nil {
			return nil, fmt.Errorf("%s: element declarations need a draft collection", path)
		}
		if declared[typ], err = json.Marshal(project.Elements[typ]); err != nil {
			return nil, err
		}
	}
	for _, prompt := range slices.Sorted(maps.Keys(project.Prompts)) {
		identity := "prompts/" + prompt
		if previous, exists := seen[identity]; exists {
			return nil, fmt.Errorf("%s: duplicate prompt %q, also found in %s", path, prompt, previous)
		}
		seen[identity] = path
		if prompts[prompt], err = json.Marshal(project.Prompts[prompt]); err != nil {
			return nil, err
		}
	}
	var parts []json.RawMessage
	if project.Context != nil {
		if err := json.Unmarshal(project.Context, &parts); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// directoryReader resolves prompt file paths relative to directory.
func directoryReader(directory string) folder.Reader {
	return definitionsFolder{root: directory}.read
}

// readDefinitionsDirectory merges the directory's definition files into
// collections and returns their project context, or nil when absent.
func readDefinitionsDirectory(directory string, collections map[string]map[string]json.RawMessage) (json.RawMessage, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	read := directoryReader(directory)
	var context []json.RawMessage
	seen := map[string]string{}
	encodedBytes := 0
	for _, definitions := range collections {
		for id, body := range definitions {
			encodedBytes += len(id) + len(body)
		}
	}
	for _, entry := range entries {
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if entry.IsDir() || (ext != ".json" && ext != ".yaml" && ext != ".yml") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("%s: sync requires a regular file, not a link or device", path)
		}
		body, err := readDefinitionFile(path, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if envelope.Type == folder.VariablesKind {
			if err := readVariablesFile(path, entry.Name(), body, collections, seen); err != nil {
				return nil, err
			}
			continue
		}
		if envelope.Type == folder.ProjectKind || envelope.Type == folder.PromptsKind {
			declared, err := readProjectFile(path, entry.Name(), body, read, collections["prompts"], collections["elements"], seen)
			if err != nil {
				return nil, err
			}
			if declared != nil {
				if context == nil {
					context = []json.RawMessage{}
				}
				context = append(context, declared...)
			}
			continue
		}
		definition, err := folder.Decode(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		collection, err := folder.Collection(definition.Type)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if definition.ID == "" {
			return nil, fmt.Errorf("%s: definition requires an id", path)
		}
		if err := definition.ReadPromptFiles(entry.Name(), read); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		value, err := definition.Body(definition.Type)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		identity := collection + "/" + definition.ID
		if previous, exists := seen[identity]; exists {
			return nil, fmt.Errorf("%s: duplicate %s definition %q, also found in %s", path, collection, definition.ID, previous)
		}
		seen[identity] = path
		if _, exists := collections[collection][definition.ID]; exists {
			encodedBytes -= len(definition.ID)
		}
		encodedBytes += len(definition.ID) + len(value) - len(collections[collection][definition.ID])
		if encodedBytes > maxDefinitionsDraftBytes {
			return nil, fmt.Errorf("draft exceeds the %d-byte API request limit", maxDefinitionsDraftBytes)
		}
		collections[collection][definition.ID] = value
	}
	if context == nil {
		return nil, nil
	}
	return json.Marshal(context)
}
