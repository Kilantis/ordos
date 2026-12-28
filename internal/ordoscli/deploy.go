package ordoscli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// deployFolder writes a definitions folder into a new draft: the draft copies a
// published version, takes the folder's definitions, receives the assets
// whose content differs from its own, and is checked, then published when
// asked. It never replaces another draft.
func deployFolder(ctx context.Context, c *client, out io.Writer, p *parser) error {
	replace := p.flags.Bool("replace", false, "also remove the definitions and assets absent from the folder")
	from := p.flags.Int64("from", 0, "start from published `VERSION` instead of the current version")
	publish := p.flags.Bool("publish", false, "publish the draft once checked")
	name := p.flags.String("name", "", "name of the new draft; the folder's name by default")
	rebase := p.flags.Bool("rebase", false, "with --publish, first bring the draft up to the current version when it started from an earlier one")
	asIs := p.flags.Bool("as-is", false, "with --publish, publish a draft that started from an earlier version as it is")
	dryRun := p.flags.Bool("dry-run", false, "show what the deployment would change, changing nothing")
	output := p.flags.String("output", "", "with --dry-run, assemble locally into the empty or new `DIRECTORY` and contact no server")
	metadata := metadataFlag{}
	p.flags.Var(metadata, "meta", "`key=value` recorded with the published version; repeat for several keys")
	versionName := versionNameFlag(p)
	named, err := p.read(1)
	if err != nil {
		return err
	}
	switch {
	case !*dryRun && *output != "":
		return &mistyped{err: errors.New("--output applies only to --dry-run")}
	case *output != "" && (*replace || *from != 0):
		return &mistyped{err: errors.New("--dry-run --output contacts no server; --replace and --from do not apply")}
	case *dryRun && *publish:
		return &mistyped{err: errors.New("--dry-run changes nothing; --publish does not apply")}
	case *from < 0:
		return &mistyped{err: errors.New("--from takes a version number from 1")}
	case (len(metadata) > 0 || *versionName != "") && !*publish:
		return &mistyped{err: errors.New("--meta and --version-name describe a publication; they require --publish")}
	case (*rebase || *asIs) && !*publish:
		return &mistyped{err: errors.New("--rebase and --as-is choose how to publish; they require --publish")}
	case *rebase && *asIs:
		return &mistyped{err: errors.New("--rebase and --as-is exclude each other; give one")}
	}
	if err := metadata.validate(); err != nil {
		return err
	}
	if err := checkVersionName(*versionName); err != nil {
		return err
	}
	local, err := readDefinitionsFolder(named[0])
	if err != nil {
		return err
	}
	if *output != "" {
		definitions, err := folder.Assemble(local.fragments, local.read)
		if err != nil {
			return err
		}
		variables, err := folder.Variables(local.fragments)
		if err != nil {
			return err
		}
		project, err := folder.ReadProject(local.fragments, local.read)
		if err != nil {
			return err
		}
		return writeAssembly(out, *output, definitions, variables, project, local.assets)
	}
	incoming, err := decodeFolder(local)
	if err != nil {
		return err
	}
	if *dryRun {
		return planDeployment(ctx, c, out, incoming, local.assets, *from, *replace)
	}

	if *name == "" {
		*name = folderName(named[0])
	}
	draft, err := deployDraft(ctx, c, out, *name, *from)
	if err != nil {
		return err
	}
	workflows, workflowChanges := api.ApplyImport(draft.Definitions.Workflows, incoming.Workflows, *replace)
	triggers, triggerChanges := api.ApplyImport(draft.Definitions.Triggers, incoming.Triggers, *replace)
	variables, variableChanges := api.ApplyImport(draft.Definitions.Variables, incoming.Variables, *replace)
	experiments, experimentChanges := api.ApplyImport(draft.Definitions.Experiments, incoming.Experiments, *replace)
	prompts, promptChanges := api.ApplyImport(draft.Definitions.Prompts, incoming.Prompts, *replace)
	projectContext, contextChanged := api.ApplyContext(draft.Definitions.Context, incoming.Context, *replace)
	declared, elementChanges := api.ApplyImport(draft.Definitions.Elements, incoming.Elements, *replace)
	if changed(workflowChanges) || changed(triggerChanges) || changed(variableChanges) || changed(experimentChanges) || changed(promptChanges) || contextChanged || changed(elementChanges) {
		contents := struct {
			ETag        string          `json:"etag"`
			Definitions api.Definitions `json:"definitions"`
		}{draft.ETag, api.Definitions{Workflows: workflows, Triggers: triggers, Variables: variables, Experiments: experiments, Prompts: prompts, Context: projectContext, Elements: declared}}
		if err := c.call(ctx, http.MethodPut, draftPath(draft.ID), nil, contents, &draft); err != nil {
			return err
		}
	}
	assetPath := draftAssetsPath(draft.ID)
	remote, err := deploymentAssets(ctx, c, assetPath)
	if err != nil {
		return err
	}
	plan, err := planAssets(local.assets, remote, *replace)
	if err != nil {
		return err
	}
	for _, key := range plan.sent {
		if err := sendAsset(ctx, c, assetPath, key, local.assets[key]); err != nil {
			return fmt.Errorf("send asset %s: %w", key, err)
		}
	}
	for _, key := range plan.removed {
		response, err := c.stream(ctx, http.MethodDelete, append(slices.Clone(assetPath), base64.RawURLEncoding.EncodeToString([]byte(key))), nil, http.Header{"If-Match": {"*"}}, nil, 0)
		if err != nil {
			return fmt.Errorf("remove asset %s: %w", key, err)
		}
		response.Body.Close()
	}
	if err := writeChanges(out, definitionChanges{workflowChanges, triggerChanges, variableChanges, experimentChanges, promptChanges, elementChanges, contextChange(projectContext, contextChanged)}, plan); err != nil {
		return err
	}
	// A rebase may change the roles the draft declares.
	if *rebase {
		draft, err = rebaseDraft(ctx, c, out, draft.ID, draft.ETag, "")
		if err != nil {
			return err
		}
	}
	if err := checkDraft(ctx, c, out, draft.ID); err != nil {
		return err
	}
	if !*publish {
		return writeLine(out, fmt.Sprintf("draft %s revision %d checked, not published", draft.ID, draft.Revision))
	}
	version, err := publishDraft(ctx, c, draft.ID, draft.ETag, *versionName, metadata, *asIs)
	if err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("draft %s revision %d checked and published as version %d", draft.ID, draft.Revision, version.Version))
}

// deployDraft creates the draft a deployment writes to: a copy of version
// from, or of the current version when from is zero.
func deployDraft(ctx context.Context, c *client, out io.Writer, name string, from int64) (api.DefinitionsDraft, error) {
	var draft api.DefinitionsDraft
	if err := c.call(ctx, http.MethodPost, []string{"definitions", "drafts"}, nil, api.DraftCreation{Name: name, From: from}, &draft); err != nil {
		return draft, err
	}
	return draft, writeLine(out, fmt.Sprintf("draft %s %q created from version %d", draft.ID, draft.Name, draft.BaseVersion))
}

// folderName names a draft after the deployed folder, within the draft name
// limit.
func folderName(path string) string {
	name := strings.TrimSpace(filepath.Base(filepath.Clean(path)))
	if name == "." || name == string(filepath.Separator) {
		return ""
	}
	if runes := []rune(name); len(runes) > definitions.MaxDraftNameChars {
		name = strings.TrimSpace(string(runes[:definitions.MaxDraftNameChars]))
	}
	return name
}

func changed(changes api.ImportChanges) bool {
	return len(changes.Created)+len(changes.Updated)+len(changes.Removed) > 0
}

// latestVersion returns the number of the current published version, or zero
// before the first publication.
func latestVersion(ctx context.Context, c *client) (int64, error) {
	var page api.DefinitionsVersionPage
	if err := c.call(ctx, http.MethodGet, []string{"definitions", "versions"}, url.Values{"limit": {"1"}}, nil, &page); err != nil {
		return 0, err
	}
	if len(page.Items) == 0 {
		return 0, nil
	}
	return page.Items[0].Version, nil
}

// planDeployment shows what a deployment from version from, or from the
// current version, would change, reading from the server only.
func planDeployment(ctx context.Context, c *client, out io.Writer, incoming api.Definitions, assets map[string]string, from int64, replace bool) error {
	base := from
	if base == 0 {
		current, err := latestVersion(ctx, c)
		if err != nil {
			return err
		}
		base = current
	}
	start := api.Definitions{Workflows: map[string]api.WorkflowSpec{}, Triggers: map[string]definitions.EndpointDeclaration{}}
	remote := map[string]objects.Object{}
	if base > 0 {
		var version api.DefinitionsVersion
		if err := c.call(ctx, http.MethodGet, versionPath(base), nil, nil, &version); err != nil {
			return err
		}
		start = version.Definitions
		var err error
		if remote, err = deploymentAssets(ctx, c, append(versionPath(base), "assets", "objects")); err != nil {
			return err
		}
	}
	_, workflowChanges := api.ApplyImport(start.Workflows, incoming.Workflows, replace)
	_, triggerChanges := api.ApplyImport(start.Triggers, incoming.Triggers, replace)
	_, variableChanges := api.ApplyImport(start.Variables, incoming.Variables, replace)
	_, experimentChanges := api.ApplyImport(start.Experiments, incoming.Experiments, replace)
	_, promptChanges := api.ApplyImport(start.Prompts, incoming.Prompts, replace)
	projectContext, contextChanged := api.ApplyContext(start.Context, incoming.Context, replace)
	_, elementChanges := api.ApplyImport(start.Elements, incoming.Elements, replace)
	plan, err := planAssets(assets, remote, replace)
	if err != nil {
		return err
	}
	if err := writeChanges(out, definitionChanges{workflowChanges, triggerChanges, variableChanges, experimentChanges, promptChanges, elementChanges, contextChange(projectContext, contextChanged)}, plan); err != nil {
		return err
	}
	if base == 0 {
		return writeLine(out, "dry run from no published version: nothing was changed")
	}
	return writeLine(out, fmt.Sprintf("dry run from version %d: nothing was changed", base))
}

// assetPlan sorts asset keys by what a deployment does with them.
type assetPlan struct {
	sent, unchanged, removed []string
}

// planAssets compares content and executable permissions. With replace,
// assets absent from the folder are removed.
func planAssets(local map[string]string, remote map[string]objects.Object, replace bool) (assetPlan, error) {
	var plan assetPlan
	for _, key := range slices.Sorted(maps.Keys(local)) {
		file, err := os.Open(local[key])
		if err != nil {
			return plan, err
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return plan, err
		}
		etag, err := objects.ContentETag(file)
		file.Close()
		if err != nil {
			return plan, fmt.Errorf("read %s: %w", local[key], err)
		}
		if stored, exists := remote[key]; exists && stored.ETag == etag && stored.Mode&0o111 == uint32(info.Mode().Perm())&0o111 {
			plan.unchanged = append(plan.unchanged, key)
		} else {
			plan.sent = append(plan.sent, key)
		}
	}
	if replace {
		for _, key := range slices.Sorted(maps.Keys(remote)) {
			if _, kept := local[key]; !kept {
				plan.removed = append(plan.removed, key)
			}
		}
	}
	return plan, nil
}

// deploymentAssets reads the content and permissions used to compare assets.
func deploymentAssets(ctx context.Context, c *client, assetPath []string) (map[string]objects.Object, error) {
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

// sendAsset streams one file into a draft's assets, creating or replacing it.
func sendAsset(ctx context.Context, c *client, assetPath []string, key, name string) error {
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
	header := http.Header{"If-Match": {"*"}, "Content-Type": {"application/octet-stream"}}
	response, err := c.stream(ctx, http.MethodPut, address, query, header, file, info.Size())
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func draftAssetsPath(id string) []string {
	return append(draftPath(id), "assets", "objects")
}

// decodeFolder assembles and decodes the folder's definitions as the server
// does, reporting local problems before anything is sent.
func decodeFolder(local definitionsFolder) (api.Definitions, error) {
	definitions, err := api.DecodeFolder(local.fragments, local.read)
	var refused *api.Failure
	if errors.As(err, &refused) {
		return definitions, errors.New(correctionOf(refused))
	}
	return definitions, err
}

// definitionsFolder holds a folder's definition fragments, by slash-separated
// path, and its asset files, by asset key.
type definitionsFolder struct {
	root      string
	fragments map[string][]byte
	assets    map[string]string
}

// read returns a prompt file without allowing symlinks to escape the folder.
// Individual definition commands also use this reader without a folder walk.
func (f definitionsFolder) read(name string) ([]byte, error) {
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
	if info.Size() > folder.MaxFileBytes {
		return nil, fmt.Errorf("%s holds more than %d bytes", file, folder.MaxFileBytes)
	}
	opened, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	content, err := io.ReadAll(io.LimitReader(opened, folder.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > folder.MaxFileBytes {
		return nil, fmt.Errorf("%s holds more than %d bytes", file, folder.MaxFileBytes)
	}
	return content, nil
}

// readDefinitionsFolder reads the fragments of a folder and finds its assets.
// Dot-files, dot-directories and other files are skipped; symbolic links are
// refused.
func readDefinitionsFolder(root string) (definitionsFolder, error) {
	found := definitionsFolder{fragments: map[string][]byte{}, assets: map[string]string{}}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return found, err
	}
	found.root = root
	info, err := os.Stat(root)
	if err != nil {
		return found, err
	}
	if !info.IsDir() {
		return found, fmt.Errorf("%s: deploy requires a directory", root)
	}
	err = filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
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
			return fmt.Errorf("%s: a definitions folder holds regular files and directories, not links or devices", name)
		}
		path := filepath.ToSlash(relative)
		if key, ok := strings.CutPrefix(path, folder.AssetsDirectory+"/"); ok {
			found.assets[key] = name
			return nil
		}
		if !folder.Fragment(path) {
			return nil
		}
		if info, err := entry.Info(); err != nil {
			return err
		} else if info.Size() > folder.MaxFileBytes {
			return fmt.Errorf("%s: a definition file holds at most %d bytes", name, folder.MaxFileBytes)
		}
		found.fragments[path], err = os.ReadFile(name)
		return err
	})
	return found, err
}

// definitionChanges are the changes a deployment makes to the definitions;
// context is updated, removed, or empty when unchanged.
type definitionChanges struct {
	workflows, triggers, variables, experiments, prompts, elements api.ImportChanges
	context                                                        string
}

func contextChange(context definitions.Prompt, changed bool) string {
	switch {
	case !changed:
		return ""
	case context == nil:
		return "removed"
	}
	return "updated"
}

// writeChanges lists what a deployment changes, definitions then assets.
func writeChanges(out io.Writer, changes definitionChanges, assets assetPlan) error {
	var rows [][]string
	for _, collection := range []struct {
		kind    string
		changes api.ImportChanges
	}{{"workflow", changes.workflows}, {"trigger", changes.triggers}, {"variable", changes.variables}, {"experiment", changes.experiments}, {"prompt", changes.prompts}, {"elements", changes.elements}} {
		for _, change := range []struct {
			name string
			ids  []string
		}{{"created", collection.changes.Created}, {"updated", collection.changes.Updated}, {"unchanged", collection.changes.Unchanged}, {"removed", collection.changes.Removed}} {
			for _, id := range change.ids {
				rows = append(rows, []string{collection.kind, id, change.name})
			}
		}
	}
	if changes.context != "" {
		rows = append(rows, []string{"context", "-", changes.context})
	}
	for _, change := range []struct {
		name string
		keys []string
	}{{"sent", assets.sent}, {"unchanged", assets.unchanged}, {"removed", assets.removed}} {
		for _, key := range change.keys {
			rows = append(rows, []string{"asset", key, change.name})
		}
	}
	return writeList(out, []string{"TYPE", "ID", "CHANGE"}, rows)
}

// writeAssembly writes each assembled definition as a complete definition
// file, then lists the definitions and the assets a deployment would upload.
func writeAssembly(out io.Writer, directory string, declarations []folder.Definition, variables folder.VariableSet, project folder.Project, assets map[string]string) error {
	if err := emptyDirectory(directory); err != nil {
		return err
	}
	// Validate every output before writing any files.
	outputs := make(map[string][]byte, len(declarations))
	rows := make([][]string, 0, len(declarations))
	for _, definition := range declarations {
		if definition.Type == "workflow" && !workflow.IsID(definition.ID) || definition.Type == "trigger" && !definitions.IsTriggerID(definition.ID) {
			return fmt.Errorf("%s %q: the ID cannot name an output file", definition.Type, definition.ID)
		}
		var encoded bytes.Buffer
		encoder := json.NewEncoder(&encoded)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(definition.Document); err != nil {
			return err
		}
		if encoded.Len() > folder.MaxFileBytes {
			return fmt.Errorf("%s %q: assembled output exceeds the %d-byte definition file limit; deploy the source folder directly or reduce the definition size", definition.Type, definition.ID, folder.MaxFileBytes)
		}
		written := filepath.Join(directory, definition.Type+"."+strings.ReplaceAll(definition.ID, "/", ".")+".json")
		outputs[written] = encoded.Bytes()
		rows = append(rows, []string{definition.Type, definition.ID, strings.Join(definition.Files, ", "), written})
	}
	if len(variables.Variables)+len(variables.Experiments) > 0 {
		encoded, err := json.MarshalIndent(struct {
			Type        string                            `json:"type"`
			Experiments map[string]definitions.Experiment `json:"experiments,omitempty"`
			Variables   map[string]definitions.Variable   `json:"variables,omitempty"`
		}{folder.VariablesKind, variables.Experiments, variables.Variables}, "", "  ")
		if err != nil {
			return err
		}
		written := filepath.Join(directory, "variables.json")
		outputs[written] = append(encoded, '\n')
		rows = append(rows, []string{folder.VariablesKind, "-", "", written})
	}
	if len(project.Prompts) > 0 || project.Context != nil || len(project.Elements) > 0 {
		documents, err := folder.ProjectDocuments(nil, nil, project.Elements)
		if err != nil {
			return err
		}
		// The YAML document keeps the counters and sections in order; so does
		// its conversion to JSON.
		var elements json.RawMessage
		if declared := documents[folder.ProjectFile]; declared != nil {
			converted, err := folder.ToJSON(declared, folder.MaxFileBytes)
			if err != nil {
				return err
			}
			var parsed struct {
				Elements json.RawMessage `json:"elements"`
			}
			if err := json.Unmarshal(converted, &parsed); err != nil {
				return err
			}
			elements = parsed.Elements
		}
		encoded, err := json.MarshalIndent(struct {
			Type     string            `json:"type"`
			Context  json.RawMessage   `json:"context,omitempty"`
			Prompts  map[string]string `json:"prompts,omitempty"`
			Elements json.RawMessage   `json:"elements,omitempty"`
		}{folder.ProjectKind, project.Context, project.Prompts, elements}, "", "  ")
		if err != nil {
			return err
		}
		written := filepath.Join(directory, "project.json")
		outputs[written] = append(encoded, '\n')
		rows = append(rows, []string{folder.ProjectKind, "-", "", written})
	}
	for name, data := range outputs {
		if len(data) > folder.MaxFileBytes {
			return fmt.Errorf("%s: assembled output exceeds the %d-byte definition file limit", name, folder.MaxFileBytes)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		if err := os.WriteFile(name, outputs[name], 0o644); err != nil {
			return err
		}
	}
	if err := writeList(out, []string{"TYPE", "ID", "FRAGMENTS", "OUTPUT"}, rows); err != nil {
		return err
	}
	if len(assets) == 0 {
		return nil
	}
	rows = rows[:0]
	for _, key := range slices.Sorted(maps.Keys(assets)) {
		info, err := os.Stat(assets[key])
		if err != nil {
			return err
		}
		rows = append(rows, []string{key, strconv.FormatInt(info.Size(), 10)})
	}
	if err := writeLine(out, ""); err != nil {
		return err
	}
	return writeList(out, []string{"ASSET", "BYTES"}, rows)
}

// writeList writes aligned rows like writeTable without shortening values:
// they name files and keys that must be read in full.
func writeList(out io.Writer, header []string, rows [][]string) error {
	to := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, row := range append([][]string{header}, rows...) {
		cells := make([]string, len(row))
		for index, value := range row {
			cells[index] = oneLine(value)
		}
		if _, err := fmt.Fprintln(to, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return to.Flush()
}
