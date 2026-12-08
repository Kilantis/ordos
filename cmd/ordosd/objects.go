package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

type objectsPort struct{ server *server }

// objectNamespace maps a scope to the namespace the catalogue stores objects
// under. Every string it returns is a persisted column value: existing rows
// carry them, so they are fixed regardless of what the routes are called.
func objectNamespace(scope objects.Scope, runID string, element workflow.Element) (string, error) {
	switch scope {
	case objects.Project:
		return "project", nil
	case objects.Element:
		if element.Type == "" || element.ID == "" {
			return "", api.Refuse(api.InvalidArgument, "element type and ID are required")
		}
		return "element/" + url.PathEscape(element.Type) + "/" + url.PathEscape(element.ID), nil
	case objects.Run:
		if runID == "" {
			return "", api.Refuse(api.InvalidArgument, "run ID is required")
		}
		return "run/" + url.PathEscape(runID) + "/storage", nil
	case objects.Assets:
		return "assets", nil
	}
	return "", api.Refuse(api.InvalidArgument, "unsupported object scope")
}

func (p *objectsPort) OpenObjects(ctx context.Context, caller access.Caller, job *access.Job, target api.ObjectTarget, writing bool) (api.ObjectSession, error) {
	s := p.server
	catalog := s.objects
	var namespace string
	// workflowAssets is the namespace of the assets a job finds under
	// workflow/assets/: those of its run's definitions version.
	var workflowAssets string
	if job != nil {
		if target.ElementType != "" || target.ElementID != "" || target.RunID != "" || target.JobRunID != "" || target.Draft != "" || target.Version != 0 || target.WorkflowID != "" {
			return api.ObjectSession{}, api.Refuse(api.Forbidden, "jobs use their own run, element and workflow")
		}
		attempt, err := s.workflows.GetJobRun(ctx, job.Execution)
		if err != nil {
			return api.ObjectSession{}, err
		}
		if attempt.Status.State.IsTerminal() {
			return api.ObjectSession{}, api.Refuse(api.Forbidden, "the job has ended")
		}
		definition, err := s.engine.GetRunWorkflow(ctx, attempt.Spec.RunID)
		if err != nil {
			return api.ObjectSession{}, err
		}
		producer := jobSetsOutput(definition.Spec, attempt.Spec.StepName, attempt.Spec.JobName)
		allowed := attempt.Spec.Job.Access.ObjectsRead()
		if writing {
			allowed = attempt.Spec.Job.Access.ObjectsWrite(producer)
		}
		if !slices.Contains(allowed, target.Scope) {
			return api.ObjectSession{}, api.Refuse(api.Forbidden, "this job cannot access the requested object scope")
		}
		if (target.Scope == objects.Input || target.Scope == objects.Output) && !target.Dedicated {
			return api.ObjectSession{}, api.Refuse(api.InvalidArgument, "use the dedicated input or output command")
		}
		switch target.Scope {
		case objects.Input:
			if writing {
				return api.ObjectSession{}, api.Refuse(api.Forbidden, "input is read-only")
			}
			if target.InputID == "" {
				namespace = "run/" + attempt.Spec.RunID + "/input"
			} else {
				namespace, err = inputNamespace(attempt.Spec.Events, target.InputID, attempt.Spec.RunID)
			}
		case objects.Output:
			if !writing || !producer {
				return api.ObjectSession{}, api.Refuse(api.Forbidden, "output is write-only for the step producer")
			}
			namespace = "output/" + attempt.ID
		case objects.Workflow:
			namespace = workflowStorageNamespace(attempt.Spec.WorkflowID)
			var run workflow.Run
			if run, err = s.engine.GetRun(ctx, attempt.Spec.RunID); err == nil && run.Spec.DefinitionsVersion > 0 {
				workflowAssets = versionAssetsNamespace(run.Spec.DefinitionsVersion)
			}
		default:
			namespace, err = objectNamespace(target.Scope, attempt.Spec.RunID, attempt.Spec.Element)
		}
		if err != nil {
			return api.ObjectSession{}, err
		}
		group := objects.TransferGroup{ID: target.GroupID, Operation: target.GroupOperation, Root: target.GroupRoot}
		if !group.Valid() {
			return api.ObjectSession{}, api.Refuse(api.InvalidArgument, "invalid transfer group")
		}
		if group.ID != "" {
			id := sha256.Sum256([]byte(attempt.ID + ":" + group.ID))
			group.ID = hex.EncodeToString(id[:])
		}
		// The group is descriptive; run and job attribution come from the token.
		catalog = catalog.WithActor(attempt.Spec.RunID, attempt.ID).WithGroup(group).WithGuard(func(ctx context.Context, tx *sql.Tx) error {
			current, err := s.workflows.GetJobRunTx(ctx, tx, attempt.ID)
			if err != nil {
				return err
			}
			if current.Status.State.IsTerminal() {
				return api.Refuse(api.Forbidden, "the job has ended")
			}
			return nil
		})
	} else if target.Draft != "" || target.Version != 0 {
		return p.definitionsAssets(ctx, target, writing)
	} else {
		if target.Scope == objects.Input || target.Scope == objects.Output {
			if writing {
				return api.ObjectSession{}, api.Refuse(api.Forbidden, "input and output are read-only for operators")
			}
			if target.Scope == objects.Input {
				run, err := s.engine.GetRun(ctx, target.RunID)
				if err != nil {
					return api.ObjectSession{}, err
				}
				namespace = "run/" + run.ID + "/input"
				if target.InputID != "" {
					namespace, err = inputNamespace(run.Spec.Events, target.InputID, run.ID)
					if err != nil {
						return api.ObjectSession{}, err
					}
				}
			} else {
				attempt, err := s.workflows.GetJobRun(ctx, target.JobRunID)
				if err != nil {
					return api.ObjectSession{}, err
				}
				if target.RunID != "" && target.RunID != attempt.Spec.RunID {
					return api.ObjectSession{}, api.Refuse(api.InvalidArgument, "job does not belong to the selected run")
				}
				namespace = attempt.Status.Result.OutputKey
				if namespace == "" {
					namespace = "empty/output/" + attempt.ID
				}
			}
			return api.ObjectSession{Objects: catalog, Namespace: namespace}, nil
		}
		if target.Scope == objects.Run {
			if _, err := s.engine.GetRun(ctx, target.RunID); err != nil {
				return api.ObjectSession{}, err
			}
		}
		if target.Scope == objects.Workflow {
			if err := checkWorkflowID(target.WorkflowID); err != nil {
				return api.ObjectSession{}, err
			}
			namespace = workflowStorageNamespace(target.WorkflowID)
		} else {
			var err error
			namespace, err = objectNamespace(target.Scope, target.RunID, workflow.Element{Type: target.ElementType, ID: target.ElementID})
			if err != nil {
				return api.ObjectSession{}, err
			}
		}
	}
	if target.Scope == objects.Workflow {
		return api.ObjectSession{Objects: workflowObjects{ObjectCatalog: catalog, storage: namespace, assets: workflowAssets}, Namespace: namespace}, nil
	}
	return api.ObjectSession{Objects: catalog, Namespace: namespace}, nil
}

// definitionsAssets opens the assets of a draft, which an operator may
// change while the draft exists, or of a published version, read-only.
func (p *objectsPort) definitionsAssets(ctx context.Context, target api.ObjectTarget, writing bool) (api.ObjectSession, error) {
	s := p.server
	if target.Scope != objects.Assets || (target.Draft != "" && target.Version != 0) {
		return api.ObjectSession{}, api.Refuse(api.InvalidArgument, "a draft or a version selects assets only, one at a time")
	}
	if target.Version != 0 {
		if writing {
			return api.ObjectSession{}, api.Refuse(api.Forbidden, "the assets of a published version are read-only; change those of the draft")
		}
		if _, err := s.definitionsStore.GetVersionSummary(ctx, target.Version); err != nil {
			return api.ObjectSession{}, err
		}
		return api.ObjectSession{Objects: s.objects, Namespace: versionAssetsNamespace(target.Version)}, nil
	}
	if _, err := s.definitionsStore.GetDraft(ctx, target.Draft); err != nil {
		return api.ObjectSession{}, err
	}
	// A write lands only while the draft exists: publishing or discarding it
	// removes its assets in the same transaction that removes it.
	catalog := s.objects.WithGuard(func(ctx context.Context, tx *sql.Tx) error {
		return s.definitionsStore.DraftExistsTx(ctx, tx, target.Draft)
	})
	return api.ObjectSession{Objects: catalog, Namespace: draftAssetsNamespace(target.Draft)}, nil
}

func inputNamespace(events []workflow.Event, id, runID string) (string, error) {
	number, err := strconv.Atoi(id)
	if err != nil || number < 1 || number > len(events) || strconv.Itoa(number) != id {
		return "", api.Refuse(api.NotFound, "input not found")
	}
	event := events[number-1]
	if event.Key == "" {
		return "run/" + runID + "/input/" + id, nil
	}
	if !strings.HasPrefix(event.Key, "input/") {
		return "", fmt.Errorf("invalid input reference")
	}
	return event.Key, nil
}

func (p *objectsPort) InputManifest(ctx context.Context, caller access.Caller, job *access.Job, target api.ObjectTarget) (api.InputManifest, error) {
	target.Scope, target.Dedicated = objects.Input, true
	session, err := p.OpenObjects(ctx, caller, job, target, false)
	if err != nil {
		return api.InputManifest{}, err
	}
	var events []workflow.Event
	runID := target.RunID
	if job != nil {
		attempt, err := p.server.workflows.GetJobRun(ctx, job.Execution)
		if err != nil {
			return api.InputManifest{}, err
		}
		events, runID = attempt.Spec.Events, attempt.Spec.RunID
	} else {
		run, err := p.server.engine.GetRun(ctx, runID)
		if err != nil {
			return api.InputManifest{}, err
		}
		events = run.Spec.Events
	}
	manifest := api.InputManifest{Events: []api.InputEvent{}}
	for i, event := range events {
		id := strconv.Itoa(i + 1)
		namespace, err := inputNamespace(events, id, runID)
		if err != nil {
			return api.InputManifest{}, err
		}
		entry := api.InputEvent{ID: id, Event: event.Name, At: event.At, Source: api.EventSource{Kind: event.Source.Kind, ID: event.Source.ID, Path: event.Source.Path, Workflow: event.Source.WorkflowID, Run: event.Source.RunID, Step: event.Source.Step, StepEntry: event.Source.StepEntry, Endpoint: event.Source.Endpoint, Trigger: event.Source.Trigger}, Values: []string{}, Files: []objects.Object{}}
		if event.Content != "" {
			entry.Values = append(entry.Values, event.Content)
		}
		cursor := ""
		for {
			page, err := session.Objects.List(ctx, namespace, objects.ListOptions{Limit: 1000, Cursor: cursor})
			if err != nil {
				return api.InputManifest{}, err
			}
			entry.Files = append(entry.Files, page.Items...)
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
		manifest.Events = append(manifest.Events, entry)
		manifest.Latest = id
	}
	return manifest, nil
}

// ForgetRun deletes a run's recorded object activity: every operation row,
// without touching the catalog, blobs or the run's own execution record.
func (p *objectsPort) ForgetRun(ctx context.Context, runID string) error {
	return p.server.objects.ForgetActivity(ctx, runID)
}

func (p *objectsPort) prepareInput(ctx context.Context, body []byte) (string, error) {
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	source, destination := "input-staging/"+digest, "input/"+digest
	if _, err := p.server.objects.Head(ctx, objects.Address{Namespace: destination, Key: "payload"}); err == nil {
		return destination, nil
	} else if !errors.Is(err, objects.ErrNotFound) {
		return "", err
	}
	_, err := p.server.objects.Put(ctx, objects.Address{Namespace: source, Key: "payload"}, objects.Object{Kind: objects.File, Mode: 0o644}, bytes.NewReader(body), int64(len(body)), objects.Condition{})
	if err != nil && !errors.Is(err, objects.ErrConflict) {
		return "", err
	}
	err = p.server.database.Write(ctx, func(tx *sql.Tx) error {
		if err := p.server.objects.SnapshotTx(ctx, tx, source, destination); err != nil && !errors.Is(err, objects.ErrConflict) {
			return err
		}
		return p.server.objects.RemoveNamespaceTx(ctx, tx, source)
	})
	if err != nil {
		return "", err
	}
	return destination, nil
}

func (p *objectsPort) ObjectActivity(ctx context.Context, filter objects.ActivityFilter) (objects.ActivityPage, error) {
	return p.server.objects.Activity(ctx, filter)
}

func (p *objectsPort) GetByID(ctx context.Context, id string) (objects.Object, error) {
	return p.server.objects.GetByID(ctx, id)
}
func (p *objectsPort) Revision(ctx context.Context, id string, revision int64) (objects.Object, error) {
	return p.server.objects.Revision(ctx, id, revision)
}
func (p *objectsPort) OpenRevision(ctx context.Context, id string, revision int64, match string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	return p.server.objects.OpenRevision(ctx, id, revision, match, part)
}
func (p *objectsPort) SearchAcrossScopes(ctx context.Context, query objects.SearchQuery) (objects.SearchPage, error) {
	return p.server.objects.SearchAcrossScopes(ctx, query)
}
func (p *objectsPort) ActivityVersion(ctx context.Context, runID, id string, revision int64) (objects.Object, error) {
	return p.server.objects.ActivityVersion(ctx, runID, id, revision)
}
func (p *objectsPort) OpenActivityVersion(ctx context.Context, runID, id string, revision int64, match string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	return p.server.objects.OpenActivityVersion(ctx, runID, id, revision, match, part)
}
