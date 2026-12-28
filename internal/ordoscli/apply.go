package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/objects"
)

// pruneFlag is --prune, or --prune=PREFIX to limit it to some paths.
type pruneFlag struct{ selection *documents.Selection }

func (f pruneFlag) String() string {
	if f.selection == nil || !f.selection.Prune {
		return ""
	}
	return f.selection.Prefix
}

func (f pruneFlag) Set(value string) error {
	if value == "" {
		return errors.New("empty prune prefix")
	}
	f.selection.Prefix = ""
	f.selection.Prune = value != "false"
	if value != "true" && value != "false" {
		f.selection.Prefix = value
	}
	return nil
}

// IsBoolFlag lets the flag stand without a value.
func (pruneFlag) IsBoolFlag() bool { return true }

func declarePrune(p *parser, selection *documents.Selection) {
	p.flags.Var(pruneFlag{selection}, "prune", "also delete the objects no document declares; --prune=`PREFIX` limits it to the paths starting with PREFIX, such as workflows/team/")
}

func declareIgnore(p *parser, selection *documents.Selection) {
	p.flags.Func("ignore", "leave the object at `PATH`, or every object of a kind, unchanged; repeat for several", func(path string) error {
		selection.Ignore = append(selection.Ignore, path)
		return nil
	})
}

// application is what a command does with the documents of a folder.
type application struct {
	*client
	out    io.Writer
	folder projectFolder
	how    api.DocumentsChange
	// configuration is the request changing the configuration, nil when the
	// command does not concern it.
	configuration *api.ConfigurationApply
}

func applyDocuments(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return changeProject(ctx, c, out, p, api.DocumentsChange{})
}

func patchDocuments(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return changeProject(ctx, c, out, p, api.DocumentsChange{Patch: true})
}

func deleteDocuments(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return changeProject(ctx, c, out, p, api.DocumentsChange{Delete: true})
}

// changeProject brings the project to what documents declare. It compares and
// checks everything first. The configuration changes before the definitions,
// which use its parameters and secrets, and loses entries after them.
func changeProject(ctx context.Context, c *client, out io.Writer, p *parser, how api.DocumentsChange) error {
	if !how.Patch && !how.Delete {
		declarePrune(p, &how.Selection)
	}
	declareIgnore(p, &how.Selection)
	envFile := new(string)
	if !how.Delete {
		envFile = p.flags.String("env-file", "", "read NAME=value lines from this `file`, before the environment")
	}
	dryRun := p.flags.Bool("dry-run", false, "show the changes, changing nothing")
	draft := p.flags.Bool("draft", false, "save the definitions in a new draft instead of publishing them")
	name := p.flags.String("name", "", "with --draft, name of the draft; the folder's name by default")
	metadata := metadataFlag{}
	p.flags.Var(metadata, "meta", "`key=value` recorded with the published version; repeat for several keys")
	versionName := versionNameFlag(p)
	named, err := p.read(1)
	if err != nil {
		return err
	}
	switch {
	case *name != "" && !*draft:
		return &mistyped{err: errors.New("--name names a draft; it requires --draft")}
	case *draft && (len(metadata) > 0 || *versionName != ""):
		return &mistyped{err: errors.New("--meta and --version-name describe a published version; they do not apply to --draft")}
	}
	if err := how.Check(); err != nil {
		return &mistyped{err: err}
	}
	if err := definitions.CheckDraftName(*name); err != nil {
		return &mistyped{err: err}
	}
	if err := metadata.validate(); err != nil {
		return err
	}
	if err := checkVersionName(*versionName); err != nil {
		return err
	}
	change := application{client: c, how: how}
	if change.folder, err = readProject(named[0], os.Stdin); err != nil {
		return err
	}
	planned, err := change.plan(ctx, *envFile)
	if err != nil {
		return err
	}
	if err := planned.write(out); err != nil {
		return err
	}
	if len(planned.missing) > 0 {
		return fmt.Errorf("nothing changed; these entries need a value: %s", strings.Join(planned.missing, "; "))
	}
	if refused := planned.refused(); len(refused) > 0 && !*draft {
		return fmt.Errorf("nothing changed; --draft saves the definitions for someone who may publish these changes: %s", strings.Join(refused, "; "))
	}
	if *dryRun {
		return writeLine(out, "dry run: nothing was changed")
	}
	if !planned.changes() {
		return nil
	}
	// A broken output pipe must not interrupt deletion after publication.
	var report strings.Builder
	change.out = &report
	err = change.run(ctx, planned, publicationOptions{draft: *draft, name: folderName(*name, named[0]), version: *versionName, metadata: metadata})
	_, writeErr := io.WriteString(out, report.String())
	return errors.Join(err, writeErr)
}

// folderName is the name given to a draft or, without one, that of the folder
// within the limit of draft names.
func folderName(given, path string) string {
	if given != "" {
		return given
	}
	name := strings.TrimSpace(filepath.Base(filepath.Clean(path)))
	if name == "." || name == "-" || name == string(filepath.Separator) {
		return ""
	}
	if runes := []rune(name); len(runes) > definitions.MaxDraftNameChars {
		name = strings.TrimSpace(string(runes[:definitions.MaxDraftNameChars]))
	}
	return name
}

type publicationOptions struct {
	draft         bool
	name, version string
	metadata      metadataFlag
}

// projectPlan is what the documents change, compared with the project.
type projectPlan struct {
	configuration api.ConfigurationResult
	definitions   *definitionsPlan
	check         api.DraftCheck
	missing       []string
	// deletions are the configuration entries deleted once the definitions no
	// longer use them, as subject/name.
	deletions []string
	kept      map[string][]string
}

// definitionsPlan is a change of the definitions of a version or of a draft.
type definitionsPlan struct {
	// base is the version compared with, zero before the first one.
	base      int64
	next      api.Definitions
	changes   []api.DefinitionChange
	resources []api.DefinitionChange
	// keys are the files the change leaves in the resources.
	keys   []string
	stored map[string]objects.Object
}

func (p *definitionsPlan) changed() bool {
	return p != nil && (api.Changed(p.changes) || api.Changed(p.resources))
}

func (a *application) plan(ctx context.Context, envFile string) (*projectPlan, error) {
	planned := &projectPlan{kept: map[string][]string{}}
	read := documents.Reader(a.folder.prompt)
	if a.how.Delete {
		read = nil
	}
	declared, err := folder.Read(a.folder.documents, read, a.how.Patch || a.how.Delete)
	if err != nil {
		return nil, err
	}
	pruned, _, _ := strings.Cut(a.how.Prefix, "/")
	if a.folder.hasConfiguration() || slices.Contains(documents.Configuration, pruned) {
		request, err := a.folder.configuration(envFile, a.how)
		if err != nil {
			return nil, err
		}
		request.Patch, request.Delete = a.how.Patch, a.how.Delete
		request.Prune, request.Prefix, request.Ignore = a.how.Prune, a.how.Prefix, a.how.Ignore
		a.configuration = &request
		preview := request
		preview.DryRun = true
		if planned.configuration, err = a.configure(ctx, preview); err != nil {
			return nil, err
		}
		for _, one := range planned.configuration.Missing {
			planned.missing = append(planned.missing, one.Subject+"/"+one.Name+": "+one.Problem)
		}
	}
	hasDefinitions := slices.ContainsFunc(a.folder.documents, func(doc documents.Document) bool { return !doc.Configuration() })
	if hasDefinitions || len(a.folder.assets) > 0 || a.how.Prune && a.how.Prefix != "" && !slices.Contains(documents.Configuration, pruned) {
		if planned.definitions, err = a.planVersion(ctx, declared); err != nil {
			return nil, err
		}
	}
	if planned.definitions.changed() && len(planned.missing) == 0 {
		if planned.check, err = a.validate(ctx, planned); err != nil {
			return nil, err
		}
	}
	planned.settleDeletions()
	return planned, nil
}

func (a *application) configure(ctx context.Context, request api.ConfigurationApply) (api.ConfigurationResult, error) {
	var result api.ConfigurationResult
	err := a.call(ctx, http.MethodPost, []string{"configuration:apply"}, nil, request, &result)
	if err == nil && !request.DryRun && !result.Applied {
		err = errors.New("configuration was not applied; check missing values and run the command again")
	}
	return result, err
}

// validate runs the checks of a publication on the planned definitions, as if
// the planned secrets and parameters existed.
func (a *application) validate(ctx context.Context, planned *projectPlan) (api.DraftCheck, error) {
	candidate := api.DefinitionsCandidate{Definitions: planned.definitions.next, Resources: planned.definitions.keys}
	for _, change := range planned.definitions.resources {
		if change.Change != api.ObjectUnchanged {
			candidate.ChangedResources = append(candidate.ChangedResources, strings.TrimPrefix(change.Path, "resources/"))
		}
	}
	for _, change := range planned.configuration.Changes {
		switch {
		case change.Change != configfiles.Created:
		case change.Subject == configfiles.SecretsKind:
			candidate.Secrets = append(candidate.Secrets, change.Name)
		case change.Subject == configfiles.ParametersKind:
			candidate.Parameters = append(candidate.Parameters, change.Name)
		}
	}
	var check api.DraftCheck
	err := a.call(ctx, http.MethodPost, []string{"definitions:validate"}, nil, candidate, &check)
	return check, err
}

// settleDeletions tells which entries can be deleted once the definitions are
// published: those that neither they nor an unfinished run uses.
func (p *projectPlan) settleDeletions() {
	for _, change := range p.configuration.Changes {
		if change.Change != configfiles.Removed && len(change.UsedBy) == 0 {
			continue
		}
		at := change.Subject + "/" + change.Name
		users := change.UsedBy
		if p.definitions.changed() {
			users = slices.DeleteFunc(slices.Clone(users), func(user string) bool { return !strings.HasPrefix(user, "runs/") })
			if change.Subject == configfiles.SecretsKind && slices.Contains(p.check.Secrets, change.Name) ||
				change.Subject == configfiles.ParametersKind && slices.Contains(p.check.Parameters, change.Name) {
				users = append([]string{"the definitions"}, users...)
			}
		}
		if len(users) > 0 {
			p.kept[at] = users
		} else {
			p.deletions = append(p.deletions, at)
		}
	}
}

func (p *projectPlan) changes() bool {
	return p.definitions.changed() || len(p.deletions) > 0 || slices.ContainsFunc(p.configuration.Changes, writes)
}

// writes reports whether a change sets an entry or a setting.
func writes(change api.ConfigurationChange) bool {
	return change.Change == configfiles.Created || change.Change == configfiles.Updated || change.Change == configfiles.Sent
}

// refused lists the changes of the definitions the caller may not publish.
func (p *projectPlan) refused() []string {
	var refused []string
	for _, affected := range p.check.Affected {
		if affected.Refused {
			refused = append(refused, affected.Path)
		}
	}
	for _, change := range p.check.RoleChanges {
		if change.Refused != "" {
			refused = append(refused, "roles of "+change.Principal+": "+change.Refused)
		}
	}
	return refused
}

// write lists the objects that change, then the roles that workflows and jobs
// gain or lose. Unchanged objects are counted.
func (p *projectPlan) write(out io.Writer) error {
	var rows [][]string
	unchanged := 0
	for _, change := range p.configuration.Changes {
		at := change.Subject + "/" + change.Name
		written := change.Change
		switch users := p.kept[at]; {
		case len(users) > 0:
			written = "kept, used by " + strings.Join(users, ", ")
		case slices.Contains(p.deletions, at):
			written = configfiles.Removed
		case !writes(change):
			unchanged++
			continue
		case change.Before != "" || change.After != "":
			written = change.Before + " → " + change.After
		}
		rows = append(rows, []string{at, written})
	}
	if p.definitions != nil {
		added, same := definitionRows(p.definitions)
		rows, unchanged = append(rows, added...), unchanged+same
	}
	if len(rows) > 0 {
		if err := writeList(out, []string{"OBJECT", "CHANGE"}, rows); err != nil {
			return err
		}
	}
	if err := writeRoleChanges(out, p.check.RoleChanges); err != nil {
		return err
	}
	return writeUnchanged(out, len(rows), unchanged)
}

// definitionRows lists the changed objects of definitions and counts the
// others.
func definitionRows(planned *definitionsPlan) (rows [][]string, unchanged int) {
	for _, change := range slices.Concat(planned.changes, planned.resources) {
		if change.Change == api.ObjectUnchanged {
			unchanged++
			continue
		}
		rows = append(rows, []string{change.Path, change.Change})
	}
	return rows, unchanged
}

func writeUnchanged(out io.Writer, changed, unchanged int) error {
	switch {
	case unchanged == 0 && changed == 0:
		return writeLine(out, "nothing to change")
	case unchanged == 0:
		return nil
	case unchanged == 1:
		return writeLine(out, "1 object unchanged")
	}
	return writeLine(out, fmt.Sprintf("%d objects unchanged", unchanged))
}

func writeRoleChanges(out io.Writer, changes []access.RoleChange) error {
	for _, change := range changes {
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

// run makes the planned changes.
func (a *application) run(ctx context.Context, planned *projectPlan, options publicationOptions) error {
	publishes := planned.definitions.changed()
	configures := slices.ContainsFunc(planned.configuration.Changes, writes) || len(planned.deletions) > 0 && !publishes
	revision := planned.configuration.Revision
	if configures {
		request := *a.configuration
		request.ExpectedRevision = planned.configuration.Revision
		request.DeferDeletes = publishes && (request.Prune || request.Delete)
		if !publishes {
			request.Ignore = slices.Concat(request.Ignore, slices.Sorted(maps.Keys(planned.kept)))
		}
		result, err := a.configure(ctx, request)
		if err != nil {
			return err
		}
		revision = result.Revision
		if err := writeLine(a.out, "configuration applied"); err != nil {
			return err
		}
	}
	if !publishes {
		return nil
	}
	if err := a.publish(ctx, planned.definitions, options); err != nil {
		if configures {
			err = fmt.Errorf("the configuration is applied, but the definitions are not: %w", err)
		}
		return err
	}
	switch {
	case len(planned.deletions) == 0:
		return nil
	case options.draft:
		return writeLine(a.out, "configuration entries are deleted only when the definitions are published")
	}
	request := *a.configuration
	// The values are written; sending them again would only repeat it.
	request.Environment, request.Attachments = nil, nil
	if revision == "" {
		return errors.New("definitions published, but no configuration revision was returned for deletion")
	}
	request.ExpectedRevision = revision
	request.Ignore = slices.Concat(request.Ignore, slices.Sorted(maps.Keys(planned.kept)))
	result, err := a.configure(ctx, request)
	if err != nil {
		return fmt.Errorf("the definitions are published, but configuration deletion did not finish: %w", err)
	}
	deleted := 0
	for _, change := range result.Changes {
		if change.Change == configfiles.Removed {
			deleted++
		}
	}
	return writeLine(a.out, fmt.Sprintf("configuration entries deleted: %d", deleted))
}

// planVersion compares the folder with the current version.
func (a *application) planVersion(ctx context.Context, declared map[string]folder.Object) (*definitionsPlan, error) {
	base, err := latestVersion(ctx, a.client)
	if err != nil {
		return nil, err
	}
	var version api.DefinitionsVersion
	assetPath := append(versionPath(base), "assets", "objects")
	if base == 0 {
		assetPath = nil
	} else if err := a.call(ctx, http.MethodGet, versionPath(base), nil, nil, &version); err != nil {
		return nil, err
	}
	planned, err := planDefinitions(ctx, a.client, version.Definitions, assetPath, a.folder, declared, a.how)
	if err == nil {
		planned.base = base
	}
	return planned, err
}

// publish writes the planned definitions to a new draft, then publishes it
// unless the options keep the draft. Cleanup after failure is conditional
// on the last known draft revision.
func (a *application) publish(ctx context.Context, planned *definitionsPlan, options publicationOptions) error {
	var draft api.DefinitionsDraft
	if err := a.call(ctx, http.MethodPost, []string{"definitions", "drafts"}, nil, api.DraftCreation{Name: options.name, From: planned.base}, &draft); err != nil {
		return err
	}
	err := a.fillDraft(ctx, &draft, planned)
	if err == nil && options.draft {
		return writeLine(a.out, fmt.Sprintf("draft %s %q saved from version %d; publish it with ordos definitions publish %s", draft.ID, draft.Name, planned.base, draft.ID))
	}
	var version api.DefinitionsVersionSummary
	if err == nil {
		version, err = publishDraft(ctx, a.client, draft.ID, draft.ETag, options.version, options.metadata, false)
	}
	if err != nil {
		if behindOf(err) != nil {
			err = errPublishedMeanwhile
		}
		var failure *api.Failure
		if draft.ETag == "" || errors.As(err, &failure) && failure.ErrorCode == api.RevisionConflict {
			return fmt.Errorf("%w; draft %s was left for review", err, draft.ID)
		}
		if left := a.call(context.WithoutCancel(ctx), http.MethodDelete, draftPath(draft.ID), url.Values{"etag": {draft.ETag}}, nil, nil); left != nil {
			err = fmt.Errorf("%w; draft %s was left: %w", err, draft.ID, left)
		}
		return err
	}
	return writeLine(a.out, fmt.Sprintf("definitions published as version %d", version.Version))
}

var errPublishedMeanwhile = errors.New("another version was published meanwhile; run the command again")

func (a *application) fillDraft(ctx context.Context, draft *api.DefinitionsDraft, planned *definitionsPlan) error {
	if draft.BaseVersion != planned.base {
		return errPublishedMeanwhile
	}
	return writeDraft(ctx, a.client, draft, planned, a.folder)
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
