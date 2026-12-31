package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

type definitionsPort struct{ server *server }

func (p *definitionsPort) CreateDraft(ctx context.Context, author string, start definitions.DraftStart) (api.DefinitionsDraft, error) {
	draft, err := p.server.definitionsStore.CreateDraftFrom(ctx, definitions.DraftEdit{Author: author, At: time.Now()}, start)
	return draftRepresentation(draft, err)
}

// ListDrafts describes every draft with the number of definitions it
// changes compared with the version it started from.
func (p *definitionsPort) ListDrafts(ctx context.Context) (api.DefinitionsDraftList, error) {
	drafts, err := p.server.definitionsStore.ListDrafts(ctx)
	if err != nil {
		return api.DefinitionsDraftList{}, err
	}
	bases := map[int64]api.Definitions{0: {}}
	list := api.DefinitionsDraftList{Items: make([]api.DefinitionsDraftSummary, 0, len(drafts))}
	for _, draft := range drafts {
		base, known := bases[draft.BaseVersion]
		if !known {
			version, err := p.server.definitionsStore.GetVersion(ctx, draft.BaseVersion)
			if err != nil {
				return api.DefinitionsDraftList{}, err
			}
			if base, err = definitionsRepresentation(version.Definitions); err != nil {
				return api.DefinitionsDraftList{}, err
			}
			bases[draft.BaseVersion] = base
		}
		// Declarations are compared: a project prompt changes the jobs
		// resolved from them, not the workflows written. A draft that cannot
		// be shown is listed without a count.
		summary := draftSummary(draft)
		shown, err := definitionsRepresentation(draft.Definitions)
		if err != nil {
			list.Items = append(list.Items, summary)
			continue
		}
		changes := changedDefinitions(base.Workflows, shown.Workflows) + changedDefinitions(base.Triggers, shown.Triggers) + changedDefinitions(base.Variables, shown.Variables) + changedDefinitions(base.Experiments, shown.Experiments) + changedDefinitions(base.Prompts, shown.Prompts) + changedDefinitions(base.Elements, shown.Elements)
		before, _ := json.Marshal(base.Context)
		after, _ := json.Marshal(shown.Context)
		if string(before) != string(after) {
			changes++
		}
		summary.Changes = &changes
		list.Items = append(list.Items, summary)
	}
	return list, nil
}

// changedDefinitions counts the identifiers added, changed or removed from
// before to after.
func changedDefinitions[T any](before, after map[string]T) int {
	count := 0
	for id, value := range after {
		previous, exists := before[id]
		if !exists {
			count++
			continue
		}
		left, _ := json.Marshal(previous)
		right, _ := json.Marshal(value)
		if string(left) != string(right) {
			count++
		}
	}
	for id := range before {
		if _, exists := after[id]; !exists {
			count++
		}
	}
	return count
}
func (p *definitionsPort) GetDraft(ctx context.Context, id string) (api.DefinitionsDraft, error) {
	return draftRepresentation(p.server.definitionsStore.GetDraftWithAssets(ctx, id))
}
func (p *definitionsPort) SaveDraft(ctx context.Context, id string, defs api.Definitions, etag, author string) (api.DefinitionsDraft, error) {
	converted, err := draftDefinitions(ctx, defs)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	revision, err := strconv.ParseInt(etag, 10, 64)
	if err != nil || revision < 1 {
		return api.DefinitionsDraft{}, api.Refuse(api.InvalidArgument, "provide the etag read with this draft")
	}
	draft, err := p.server.definitionsStore.SaveDraft(ctx, id, converted, revision, draftEdit(ctx, author))
	return draftRepresentation(draft, err)
}

// draftDefinitions converts definitions a caller writes into a draft, after
// the checks a save applies.
func draftDefinitions(ctx context.Context, defs api.Definitions) (definitions.Definitions, error) {
	if err := checkExpandedDefinitionsSize(defs); err != nil {
		return definitions.Definitions{}, err
	}
	converted := definitions.Definitions{Workflows: make(map[string]workflow.Spec[definitions.Job]), Endpoints: defs.Triggers, Context: defs.Context}
	if len(defs.Elements) > 0 {
		converted.Elements = defs.Elements
	}
	if len(defs.Variables) > 0 {
		converted.Variables = defs.Variables
	}
	if len(defs.Experiments) > 0 {
		converted.Experiments = defs.Experiments
	}
	if len(defs.Prompts) > 0 {
		converted.Prompts = defs.Prompts
	}
	for _, id := range slices.Sorted(maps.Keys(defs.Workflows)) {
		converted.Workflows[id] = workflowSpec(defs.Workflows[id], defs)
	}
	if err := checkDefinitionsSecretUse(ctx, converted); err != nil {
		return definitions.Definitions{}, err
	}
	if err := checkDefinitionsParameterUse(ctx, converted); err != nil {
		return definitions.Definitions{}, err
	}
	return converted, nil
}

// RebaseDraft merges published changes into the draft and advances its base
// version. Unresolved conflicts leave the draft and its assets unchanged.
func (p *definitionsPort) RebaseDraft(ctx context.Context, id, etag, author string, resolutions []api.MergeResolution) (api.DefinitionsDraft, error) {
	revision, err := strconv.ParseInt(etag, 10, 64)
	if err != nil || revision < 1 {
		return api.DefinitionsDraft{}, api.Refuse(api.InvalidArgument, "provide the etag read with this draft")
	}
	store := p.server.definitionsStore
	draft, err := store.GetDraftWithAssets(ctx, id)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	if draft.Revision != revision {
		return api.DefinitionsDraft{}, draft.Changed()
	}
	current, err := store.CurrentVersion(ctx)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	if current == draft.BaseVersion {
		return draftRepresentation(draft, nil)
	}
	var base definitions.Definitions
	baseAssets := map[string]assetState{}
	if draft.BaseVersion > 0 {
		version, err := store.GetVersion(ctx, draft.BaseVersion)
		if err != nil {
			return api.DefinitionsDraft{}, err
		}
		base = version.Definitions
		if baseAssets, err = p.server.assetStates(ctx, versionAssetsNamespace(draft.BaseVersion)); err != nil {
			return api.DefinitionsDraft{}, err
		}
	}
	latest, err := store.GetVersion(ctx, current)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	baseDefinitions, err := definitionsRepresentation(base)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	draftDeclaration, err := definitionsRepresentation(draft.Definitions)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	publishedDefinitions, err := definitionsRepresentation(latest.Definitions)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	merged, conflicts, err := api.MergeDefinitions(baseDefinitions, draftDeclaration, publishedDefinitions)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	mineAssets, err := p.server.assetStates(ctx, draftAssetsNamespace(id))
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	theirAssets, err := p.server.assetStates(ctx, versionAssetsNamespace(current))
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	takes, assetConflicts := mergeAssets(baseAssets, mineAssets, theirAssets)
	settled := make(map[string]string, len(resolutions))
	for _, resolution := range resolutions {
		settled[api.PathKey(resolution.Path)] = resolution.Take
	}
	var unresolved []api.MergeConflict
	for _, conflict := range append(conflicts, assetConflicts...) {
		take, ok := settled[api.PathKey(conflict.Path)]
		switch {
		case !ok:
			unresolved = append(unresolved, conflict)
		case take != "theirs":
		case len(conflict.Path) == 2 && conflict.Path[0] == "assets":
			key, _ := conflict.Path[1].(string)
			mine := mineAssets[key]
			takes = append(takes, definitionsstore.AssetTake{Key: key, Expect: mine.ETag, Mode: mine.Mode, Replaces: true})
		default:
			if merged, err = api.TakeTheirs(merged, publishedDefinitions, conflict); err != nil {
				return api.DefinitionsDraft{}, err
			}
		}
	}
	if len(unresolved) > 0 {
		return api.DefinitionsDraft{}, &api.MergeConflictsError{Conflicts: unresolved}
	}
	converted, err := draftDefinitions(ctx, merged)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	updated, err := store.UpdateDraft(ctx, id, converted, revision, current, draft.AssetsETag, takes, draftEdit(ctx, author))
	if errors.Is(err, objects.ErrConflict) {
		return api.DefinitionsDraft{}, api.Refuse(api.Conflict, "the draft's assets changed during the update; update it again")
	}
	return draftRepresentation(updated, err)
}

// RestoreVersion replaces the draft's definitions and assets with those of a
// version. The definitions pass the checks a save applies.
func (p *definitionsPort) RestoreVersion(ctx context.Context, id string, number int64, etag, author string) (api.DefinitionsDraft, error) {
	version, err := p.server.definitionsStore.GetVersion(ctx, number)
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	if err := checkDefinitionsSecretUse(ctx, version.Definitions); err != nil {
		return api.DefinitionsDraft{}, err
	}
	if err := checkDefinitionsParameterUse(ctx, version.Definitions); err != nil {
		return api.DefinitionsDraft{}, err
	}
	revision, err := strconv.ParseInt(etag, 10, 64)
	if err != nil || revision < 1 {
		return api.DefinitionsDraft{}, api.Refuse(api.InvalidArgument, "provide the etag read with this draft")
	}
	draft, err := p.server.definitionsStore.RestoreVersion(ctx, id, number, revision, draftEdit(ctx, author))
	return draftRepresentation(draft, err)
}

// draftEdit limits the author to the definition paths its roles cover.
func draftEdit(ctx context.Context, author string) definitions.DraftEdit {
	caller, _ := api.CallerOf(ctx)
	return definitions.DraftEdit{Author: author, At: time.Now(), Allow: allowPaths(caller, access.DefinitionsDraftsUpdate)}
}

// allowPaths returns nil for a caller whose permission has no condition.
func allowPaths(caller access.Caller, want access.Permission) definitions.AllowPaths {
	if caller.Allow(want, access.Condition{}) == nil {
		return nil
	}
	return func(paths []string) error {
		var refused []string
		var reason error
		for _, path := range paths {
			if err := caller.Allow(want, access.Condition{Prefix: path}); err != nil {
				refused, reason = append(refused, path), err
			}
		}
		if reason == nil {
			return nil
		}
		return fmt.Errorf("the change affects %s: %w", shortList(refused), reason)
	}
}

// shortList names the first paths and counts the others.
func shortList(paths []string) string {
	const shown = 5
	if len(paths) <= shown {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:shown], ", "), len(paths)-shown)
}

func (p *definitionsPort) CheckDraft(ctx context.Context, id string, caller access.Caller) (api.DraftCheck, error) {
	check, checks := p.publicationCheck(caller)
	err := p.server.definitionsStore.CheckDraft(ctx, id, checks)
	return *check, err
}

func (p *definitionsPort) CheckDefinitions(ctx context.Context, sent api.DefinitionsCandidate, caller access.Caller) (api.DraftCheck, error) {
	defs, err := draftDefinitions(ctx, sent.Definitions)
	if err != nil {
		return api.DraftCheck{}, err
	}
	check, checks := p.publicationCheck(caller)
	ctx = context.WithValue(ctx, expectedCredentialsKey{}, expectedCredentials{secrets: sent.Secrets, parameters: sent.Parameters})
	// Nil resources would not be checked.
	candidate := definitions.Candidate{Definitions: defs, Resources: append([]string{}, sent.Resources...), Changed: sent.ChangedResources}
	err = p.server.definitionsStore.CheckDefinitions(ctx, candidate, checks)
	return *check, err
}

// publicationCheck returns the checks of a publication by the caller, and the
// description they fill.
func (p *definitionsPort) publicationCheck(caller access.Caller) (*api.DraftCheck, definitions.PublicationChecks) {
	check := &api.DraftCheck{Affected: []api.AffectedPath{}}
	return check, definitions.PublicationChecks{
		Allow: func(paths []string) error {
			for _, path := range paths {
				refused := caller.Allow(access.DefinitionsDraftsPublish, access.Condition{Prefix: path}) != nil
				check.Affected = append(check.Affected, api.AffectedPath{Path: path, Refused: refused})
			}
			return nil
		},
		Roles: func(ctx context.Context, tx *sql.Tx, defs definitions.Definitions) (err error) {
			uses := usesOf(defs)
			check.Secrets, check.Parameters = configuredNames(uses.secrets), configuredNames(uses.parameters)
			check.RoleChanges, err = p.server.identities.WorkflowRoleChangesTx(ctx, tx, definitions.DeclaredRoles(defs.Workflows), caller)
			return refuseDeclaredRoles(err)
		},
	}
}

// refuseDeclaredRoles reports a role that does not exist, or that grants
// nothing under its condition, as a fault of the definitions.
func refuseDeclaredRoles(err error) error {
	if errors.Is(err, access.ErrNoRole) || errors.Is(err, access.ErrInvalidRole) || errors.Is(err, access.ErrInvalidCondition) || errors.Is(err, access.ErrInvalidPrincipal) {
		return api.Refuse(api.InvalidArgument, err.Error())
	}
	return err
}

func (p *definitionsPort) PublishDraft(ctx context.Context, id, etag string, caller access.Caller, published api.DraftPublication) (api.DefinitionsVersionSummary, error) {
	revision, err := strconv.ParseInt(etag, 10, 64)
	if err != nil || revision < 1 {
		return api.DefinitionsVersionSummary{}, api.Refuse(api.InvalidArgument, "provide the etag read with this draft")
	}
	publication := definitions.Publication{Author: caller.ID, Name: published.Name, Metadata: published.Metadata, At: time.Now().UTC(), AsIs: published.AsIs,
		AssetsETag: published.AssetsETag,
		PublicationChecks: definitions.PublicationChecks{
			Allow: allowPaths(caller, access.DefinitionsDraftsPublish),
			Roles: func(ctx context.Context, tx *sql.Tx, defs definitions.Definitions) error {
				return refuseDeclaredRoles(p.server.identities.PublishWorkflowRolesTx(ctx, tx, definitions.DeclaredRoles(defs.Workflows), caller))
			},
		}}
	number, err := p.server.definitionsStore.PublishDraft(ctx, id, revision, publication)
	if err != nil {
		return api.DefinitionsVersionSummary{}, err
	}
	p.server.wake()
	return api.VersionSummary(definitions.Version{Number: number, PublishedAt: publication.At, Author: caller.ID, Name: published.Name, Metadata: published.Metadata}), nil
}
func (p *definitionsPort) DeleteDraft(ctx context.Context, id, etag string) error {
	var revision int64
	if etag != "" {
		var err error
		revision, err = strconv.ParseInt(etag, 10, 64)
		if err != nil || revision < 1 {
			return api.Refuse(api.InvalidArgument, "provide the etag read with this draft")
		}
	}
	caller, _ := api.CallerOf(ctx)
	return p.server.definitionsStore.DeleteDraft(ctx, id, revision, allowPaths(caller, access.DefinitionsDraftsDelete))
}
func (p *definitionsPort) GetPublishedDefinitions(ctx context.Context) (api.Definitions, error) {
	snapshot, err := p.server.definitionsStore.Snapshot(ctx)
	if err != nil {
		return api.Definitions{}, err
	}
	defs := snapshot.Definitions()
	return definitionsRepresentation(defs)
}

func (p *definitionsPort) ListVersions(ctx context.Context, query definitions.VersionQuery) (api.DefinitionsVersionPage, error) {
	page, err := p.server.definitionsStore.ListVersions(ctx, query)
	if err != nil {
		return api.DefinitionsVersionPage{}, err
	}
	shown := api.DefinitionsVersionPage{Items: make([]api.DefinitionsVersionSummary, 0, len(page.Items)), Next: page.Next}
	for _, version := range page.Items {
		shown.Items = append(shown.Items, api.VersionSummary(version))
	}
	return shown, nil
}

func (p *definitionsPort) GetVersion(ctx context.Context, number int64) (api.DefinitionsVersion, error) {
	version, err := p.server.definitionsStore.GetVersion(ctx, number)
	if err != nil {
		return api.DefinitionsVersion{}, err
	}
	defs, err := definitionsRepresentation(version.Definitions)
	if err != nil {
		return api.DefinitionsVersion{}, err
	}
	return api.DefinitionsVersion{DefinitionsVersionSummary: api.VersionSummary(version), Definitions: defs}, nil
}

func draftRepresentation(draft definitions.Draft, err error) (api.DefinitionsDraft, error) {
	if err != nil {
		return api.DefinitionsDraft{}, err
	}
	defs, err := definitionsRepresentation(draft.Definitions)
	if err != nil {
		return api.DefinitionsDraft{}, api.Refusef(api.Conflict, "draft %s: %v; replace or discard this draft", draft.ID, err)
	}
	return api.DefinitionsDraft{DefinitionsDraftSummary: draftSummary(draft), AssetsETag: draft.AssetsETag, Definitions: defs}, nil
}

func draftSummary(draft definitions.Draft) api.DefinitionsDraftSummary {
	return api.DefinitionsDraftSummary{ID: draft.ID, Name: draft.Name, BaseVersion: draft.BaseVersion, CreatedBy: draft.CreatedBy, Revision: draft.Revision, ETag: strconv.FormatInt(draft.Revision, 10), Author: draft.Author, SavedAt: draft.SavedAt}
}

func definitionsRepresentation(defs definitions.Definitions) (api.Definitions, error) {
	result := api.Definitions{Workflows: make(map[string]api.WorkflowSpec), Triggers: defs.Endpoints, Variables: defs.Variables, Experiments: defs.Experiments, Prompts: defs.Prompts, Context: defs.Context, Elements: defs.Elements}
	if result.Triggers == nil {
		result.Triggers = make(map[string]definitions.EndpointDeclaration)
	}
	for _, id := range slices.Sorted(maps.Keys(defs.Workflows)) {
		spec := defs.Workflows[id]
		representation, err := workflowRepresentation(workflow.Workflow[definitions.Job]{ID: id, Spec: spec})
		if err != nil {
			return api.Definitions{}, err
		}
		result.Workflows[id] = representation.Definition
	}
	return result, nil
}

func (s *server) validateDefinitions(ctx context.Context, tx *sql.Tx, snapshot definitionsstore.Snapshot) error {
	defs := snapshot.Definitions()
	if err := checkDefinitionsSecretUse(ctx, defs); err != nil {
		return err
	}
	if err := checkDefinitionsParameterUse(ctx, defs); err != nil {
		return err
	}
	values, err := s.resolveSecretsTx(ctx, tx)
	if err != nil {
		return err
	}
	parameters, err := s.parameterNamesTx(ctx, tx)
	if err != nil {
		return err
	}
	var faults definitions.Refusal
	var invalidVariables *definitions.Refusal
	if errors.As(definitions.CheckVersionVariables(defs), &invalidVariables) {
		faults.Faults = append(faults.Faults, invalidVariables.Faults...)
	}
	var invalidPrompts *definitions.Refusal
	if errors.As(definitions.CheckProjectPrompts(defs), &invalidPrompts) {
		faults.Faults = append(faults.Faults, invalidPrompts.Faults...)
	}
	if err := workflow.CheckDefinitions(snapshot.Workflows, s.operational().Limits); err != nil {
		var refusal *workflow.Refusal
		if !errors.As(err, &refusal) {
			return err
		}
		for _, fault := range refusal.Faults {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: fault.Field, Want: fault.Want, Got: fault.Got})
		}
	}
	validator := workflowDefinitionsPort{server: s}
	for _, id := range slices.Sorted(maps.Keys(snapshot.Workflows)) {
		if err := validator.validate(snapshot.Workflows[id], values, parameters, snapshot); err != nil {
			var refusal *definitions.Refusal
			if !errors.As(err, &refusal) {
				return err
			}
			for _, fault := range refusal.Faults {
				fault.Field = "workflows." + id + "." + fault.Field
				faults.Faults = append(faults.Faults, fault)
			}
		}
	}
	endpointsByID := make(map[string]definitions.HookEndpoint, len(snapshot.Endpoints))
	for _, endpoint := range snapshot.Endpoints {
		endpointsByID[endpoint.ID] = endpoint
		var refusal *definitions.Refusal
		if errors.As(definitions.CheckEndpointName(endpoint.ID, endpoint.Definition), &refusal) {
			faults.Faults = append(faults.Faults, refusal.Faults...)
		}
	}
	checkTriggerSubscriptions(&faults, snapshot.Workflows, endpointsByID)
	var invalidElements *definitions.Refusal
	if errors.As(definitions.CheckElementDeclarations(snapshot.Elements), &invalidElements) {
		faults.Faults = append(faults.Faults, invalidElements.Faults...)
	}
	checkEntriesTriggers(&faults, snapshot.Endpoints, snapshot.Elements)
	if _, err := compileHookEndpoints(snapshot, values); err != nil {
		var refusal *definitions.Refusal
		if !errors.As(err, &refusal) {
			return err
		}
		faults.Faults = append(faults.Faults, refusal.Faults...)
	}
	if len(faults.Faults) > 0 {
		return &faults
	}
	return nil
}

func checkTriggerSubscriptions(faults *definitions.Refusal, workflows map[string]workflow.Spec[definitions.Job], endpoints map[string]definitions.HookEndpoint) {
	for _, id := range slices.Sorted(maps.Keys(workflows)) {
		spec := workflows[id]
		seen := make(map[[2]string]bool, len(spec.Triggers))
		for index, subscription := range spec.Triggers {
			where := fmt.Sprintf("workflows.%s.triggers[%d]", id, index)
			key := [2]string{subscription.Endpoint, subscription.Trigger}
			if seen[key] {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: where, Want: "at most one subscription per endpoint and trigger", Got: "a duplicate"})
			}
			seen[key] = true
			endpoint, exists := endpoints[subscription.Endpoint]
			if !exists {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".endpoint", Want: "an existing trigger definition", Got: subscription.Endpoint})
				continue
			}
			trigger, exists := endpoint.Definition.Triggers[subscription.Trigger]
			if !exists {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".trigger", Want: fmt.Sprintf("a trigger the endpoint %q declares", subscription.Endpoint), Got: subscription.Trigger})
				continue
			}
			if subscription.Step == "" {
				continue
			}
			found := false
			for _, step := range spec.Steps {
				if step.Name == subscription.Step {
					found = true
					break
				}
			}
			if !found {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".step", Want: "an existing step in this workflow", Got: subscription.Step})
			}
			if trigger.Event != "" && spec.Aggregate {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".step", Want: "no starting step when this workflow aggregates events", Got: subscription.Step + " with event " + trigger.Event})
			}
		}
	}
}

// References must not expand a small request into an unbounded stored
// snapshot: each resolved job counts its declaration, its defaults and the
// text its named prompts and contexts add.
func checkExpandedDefinitionsSize(defs api.Definitions) error {
	const limit = 16 << 20
	remaining := limit
	for _, spec := range defs.Workflows {
		prompts := definitions.WorkflowPrompts(defs.Prompts, spec.Prompts)
		encodedTextSize := func(text string) int {
			encoded, _ := json.Marshal(text)
			return len(encoded) - 2 // Exclude the surrounding quotes.
		}
		promptSizes := make(map[string]int)
		promptSize := func(name string) int {
			length, known := promptSizes[name]
			if !known {
				length = encodedTextSize(prompts[name])
				promptSizes[name] = length
			}
			return length
		}
		variableSizes := make(map[string]int)
		size := func(prompt definitions.Prompt) int {
			total := 0
			for _, part := range prompt {
				switch {
				case part.Variable != "":
					length, known := variableSizes[part.Variable]
					if !known {
						variable := defs.Variables[part.Variable]
						length = promptSize(variable.Value)
						for _, choice := range variable.Arms {
							length = max(length, promptSize(choice))
						}
						variableSizes[part.Variable] = length
					}
					total += length
				case part.Name != "":
					total += promptSize(part.Name)
				default:
					total += encodedTextSize(part.Text)
				}
			}
			// Resolved pieces are joined with two newlines. Count their JSON
			// escapes as well as escaped text in the persisted declaration.
			return total + 4*max(0, len(prompt)-1)
		}
		// expansion is the text a layer's context and prompt files add to
		// each job, its agents receiving the context once each.
		expansion := func(context definitions.Prompt, files map[string]api.WorkflowFile) (int, int) {
			added := 0
			for _, file := range files {
				added += size(file.Prompt)
			}
			return size(context), added
		}
		workflowContext, workflowFiles := expansion(spec.Context, spec.Files)
		projectContext := size(defs.Context)
		encodedDefaults, err := json.Marshal(workflowDefaults(spec.WorkflowDefaults))
		if err != nil {
			return err
		}
		sizes := make(map[string]int, len(spec.Jobs))
		agents := make(map[string]int, len(spec.Jobs))
		jobContext := make(map[string]int, len(spec.Jobs))
		for name, job := range spec.Jobs {
			encoded, err := json.Marshal(workflowJob(name, job))
			if err != nil {
				return err
			}
			context, files := expansion(job.Context, job.Files)
			sizes[name] = len(encoded) + files
			jobContext[name] = context
			for _, command := range job.Commands {
				if command.Agent != nil {
					agents[name]++
					sizes[name] += size(command.Prompt)
				}
			}
		}
		for _, step := range spec.Steps {
			stepDefaults, err := json.Marshal(workflowDefaults(step.WorkflowDefaults))
			if err != nil {
				return err
			}
			stepContext, stepFiles := expansion(step.Context, step.Files)
			names := slices.Clone(step.Jobs)
			if step.Before != "" {
				names = append(names, step.Before)
			}
			if step.After != "" {
				names = append(names, step.After)
			}
			for _, name := range names {
				context := projectContext + workflowContext + stepContext + jobContext[name]
				remaining -= sizes[name] + len(encodedDefaults) + len(stepDefaults) + workflowFiles + stepFiles + agents[name]*context
				if remaining < 0 {
					return api.Refuse(api.InvalidArgument, "resolved job declarations exceed the 16 MiB draft limit")
				}
			}
		}
	}
	return nil
}
