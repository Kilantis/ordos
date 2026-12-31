package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	conversationstore "code.kilantis.com/ordos/internal/conversations/store"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/outputs"
	"code.kilantis.com/ordos/internal/workflow"
)

// openContext opens the stores of memory, knowledge, files and conversations.
// The workflow and element stores must be open.
func (s *server) openContext(files *blobstore.Files) {
	s.activity = activity.New(s.database)
	s.objects = objectstore.New(s.database, files, s.activity)
	s.workflows.SetRunFinalizer(s.endTrialTx)
	s.outputs = outputs.New(s.database, s.objects, s.activity)
	s.workflows.SetJobFinalizer(func(ctx context.Context, tx *sql.Tx, attempt string, state workflow.JobRunState) error {
		return s.outputs.Finish(ctx, tx, attempt, state == workflow.JobRunSucceeded)
	})
	s.conversations = conversationstore.New(s.database, s.objects)
	s.corpus = corpusstore.New(corpusstore.Options{Database: s.database, Activity: s.activity, Limits: s.corpusLimits, ElementState: s.elementRecords.StatusCondition,
		RemoveFiles: func(ctx context.Context, tx *sql.Tx, key string) error {
			return s.objects.Remove(ctx, tx, objects.Attachments(key))
		}})
	s.layers = layers.New(s.database, s.elementRecords.StatusCondition)
	s.items = lifecycle.NewItems(s.database, workflowTablePrefix, executionTablePrefix)
}

// payloadNamespace holds the body of a received event, under payloadKey. Equal
// bodies share it.
func payloadNamespace(body []byte) string {
	digest := sha256.Sum256(body)
	return "input/" + hex.EncodeToString(digest[:])
}

const payloadKey = "payload"

// filesPort opens the sets of files for the API.
type filesPort struct{ server *server }

// Open serves the standard API. The permission of the route decided what the
// caller may do.
func (p *filesPort) Open(ctx context.Context, caller access.Caller, set api.FileSet, group *activity.Group) (api.FileSession, error) {
	s := p.server
	recorded, running := s.standardCall(caller, group)
	binding := objectstore.Binding{Caller: recorded, Resource: activity.Files, Guard: running}
	session := api.FileSession{Files: s.objects}
	switch set.Kind {
	case api.SharedFiles:
		session.Files, session.Namespace = s.objects.Bind(binding), objects.Files
	case api.ContextFiles:
		session.Files, session.Namespace = s.objects.Bind(binding), objects.Layer(set.Element)
		return session, corpus.CheckElement(set.Element)
	case api.KnowledgeFiles:
		exists := s.entryGuard(corpusstore.View{Collection: corpus.Knowledge}, set.Entry)
		binding.Resource, binding.KeyPrefix, binding.Guard = activity.Attachments, set.Entry+"/", allGuards(running, exists)
		session.Files, session.Namespace = s.objects.Bind(binding), objects.Attachments(set.Entry)
		return session, s.database.Read(ctx, func(tx *sql.Tx) error { return exists(ctx, tx) })
	case api.DraftFiles:
		draft, err := s.definitionsStore.GetDraft(ctx, set.Draft)
		if err != nil {
			return session, err
		}
		// Publishing or discarding the draft removes its files in the
		// transaction that removes it.
		bound := s.objects.Bind(objectstore.Binding{Guard: allGuards(running, func(ctx context.Context, tx *sql.Tx) error {
			return s.definitionsStore.CheckDraftRevisionTx(ctx, tx, set.Draft, draft.Revision)
		})})
		session.Files = bound
		session.Namespace = draftAssetsNamespace(set.Draft)
		allow := allowPaths(caller, access.DefinitionsDraftsUpdate)
		if set.Import != nil {
			if set.Import.ETag != strconv.FormatInt(draft.Revision, 10) {
				return session, draft.Changed()
			}
			after, err := draftDefinitions(ctx, set.Import.Definitions)
			if err != nil {
				return session, err
			}
			session.CommitImport = func(tag string, changes []objectstore.FileChange) (api.DefinitionsDraft, error) {
				apply, release, err := bound.StageChanges(ctx, draftAssetsNamespace(set.Draft), changes)
				if err != nil {
					return api.DefinitionsDraft{}, err
				}
				defer release()
				return draftRepresentation(s.definitionsStore.SaveDraftWithAssets(ctx, set.Draft, after, draft.Revision, draftEdit(ctx, caller.ID), tag, apply))
			}
			if allow != nil {
				session.AllowResources = func(keys ...string) error {
					paths, err := (definitions.Change{Before: draft.Definitions, After: after, Resources: keys}).Paths()
					if err != nil {
						return err
					}
					return allow(paths)
				}
			}
		} else if allow != nil {
			session.AllowResources = func(keys ...string) error {
				return allow(definitions.ResourcePaths(draft.Definitions, keys))
			}
		}
	case api.VersionFiles:
		session.Namespace = versionAssetsNamespace(set.Version)
		_, err := s.definitionsStore.GetVersionSummary(ctx, set.Version)
		return session, err
	case api.InputFiles:
		run, err := s.engine.GetRun(ctx, set.Run)
		if err != nil {
			return session, err
		}
		items, err := s.runInputs(ctx, run)
		if err != nil {
			return session, err
		}
		session.Namespace, err = filesOf(items, set.Item)
		return session, err
	case api.OutputFiles:
		items, err := s.outputs.List(ctx, set.Run)
		if err != nil {
			return session, err
		}
		at := slices.IndexFunc(items, func(item outputs.Item) bool { return item.ID == set.Item })
		if at < 0 || items[at].Outcome != activity.Retained {
			return session, objects.ErrNotFound
		}
		session.Namespace = outputs.Namespace(items[at].JobRunID, items[at].ID)
	case api.ScratchFiles:
		session.Namespace = objects.Scratch(set.Run)
		_, err := s.engine.GetRun(ctx, set.Run)
		return session, err
	default:
		return session, errors.New("the standard API does not serve the files of kind " + string(set.Kind))
	}
	return session, nil
}

// OpenForJob serves a job through its context: its run, its element and its
// declared access.
func (p *filesPort) OpenForJob(ctx context.Context, job access.Job, set api.FileSet, group *activity.Group) (api.FileSession, error) {
	s := p.server
	attempt, err := s.runningJob(ctx, job)
	if err != nil {
		return api.FileSession{}, err
	}
	granted := attempt.Spec.Job.Access
	caller := s.contextCaller(attempt)
	caller.Group = group
	binding := objectstore.Binding{Caller: caller, Guard: s.jobLifetimeGuard(attempt.ID)}
	var session api.FileSession
	switch set.Kind {
	case api.SharedFiles:
		binding.Resource, binding.Over = activity.Files, true
		session.Namespace = objects.Layer(attempt.Spec.Element.Type + "/" + attempt.Spec.Element.ID)
		session.Reads, session.Writes = granted.ReadsFiles(), granted.Write.Files
	case api.ScratchFiles:
		binding.Resource, session.Namespace = activity.Scratch, objects.Scratch(attempt.Spec.RunID)
		binding.MaxTotal = s.operational().MaxScratchBytes()
		session.Reads, session.Writes = granted.ReadsScratch(), granted.Write.Scratch
	case api.KnowledgeFiles:
		binding.Resource, binding.KeyPrefix, session.Namespace = activity.Attachments, set.Entry+"/", objects.Attachments(set.Entry)
		session.Reads = corpusstore.View{Prefixes: granted.KnowledgeRead()}.Covers(set.Entry)
		session.Writes = corpusstore.View{Prefixes: granted.KnowledgeWrite()}.Covers(set.Entry)
		// Refused reads and unretained writes must not probe the entry.
		if set.Writing && session.Writes || !set.Writing && session.Reads {
			exists := s.entryGuard(corpusstore.View{Collection: corpus.Knowledge, Overlay: true}, set.Entry)
			binding.Guard = allGuards(binding.Guard, exists)
		}
	case api.ResourceFiles:
		if session.Namespace, err = s.resourcesOf(ctx, attempt); err != nil {
			return session, err
		}
		binding.Resource, session.Reads = activity.Definitions, true
	case api.InputFiles:
		binding.Resource, session.Reads = activity.Input, granted.ReadsInput()
		if set.Item == "" {
			break
		}
		binding.KeyPrefix = set.Item + "/"
		if !session.Reads {
			break
		}
		items, err := s.jobInputs(ctx, attempt)
		if err != nil {
			return session, err
		}
		if session.Namespace, err = filesOf(items, set.Item); err != nil {
			return session, err
		}
	case api.OutputFiles:
		if err := outputs.CheckID(set.Item); err != nil {
			return session, outputError(err)
		}
		session.Outcome, session.Writes = outputOutcome(granted), true
		binding.Resource, binding.KeyPrefix, binding.Outcome = activity.Output, set.Item+"/", session.Outcome
		session.Namespace = outputs.Namespace(attempt.ID, set.Item)
	default:
		return session, errors.New("jobs do not reach the files of kind " + string(set.Kind))
	}
	session.Files = s.objects.Bind(binding)
	return session, nil
}

// runningJob returns the attempt a job's token names. It refuses one that has
// ended.
func (s *server) runningJob(ctx context.Context, job access.Job) (workflow.JobRun[definitions.Job], error) {
	attempt, err := s.workflows.GetJobRun(ctx, job.Execution)
	if err == nil && attempt.Status.State.IsTerminal() {
		err = errJobEnded
	}
	return attempt, err
}

func (s *server) contextCaller(attempt workflow.JobRun[definitions.Job]) activity.Caller {
	return activity.Caller{RunID: attempt.Spec.RunID, JobRunID: attempt.ID, API: activity.Context}
}

// standardCall returns who a request on the standard API is recorded for and
// what guards its changes: a job must still be running, anyone else leaves no
// record.
func (s *server) standardCall(caller access.Caller, group *activity.Group) (activity.Caller, func(context.Context, *sql.Tx) error) {
	if caller.Proof != access.ByJobToken {
		return activity.Caller{}, nil
	}
	return standardCaller(caller.Job, group), s.jobLifetimeGuard(caller.Job.Execution)
}

// allGuards runs the guards that are set, in order.
func allGuards(guards ...func(context.Context, *sql.Tx) error) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		for _, guard := range guards {
			if guard == nil {
				continue
			}
			if err := guard(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	}
}

// entryGuard requires that a view shows an entry.
func (s *server) entryGuard(view corpusstore.View, key string) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error { return s.corpus.CheckShown(ctx, tx, view, key) }
}

func (p *filesPort) OfKnowledge(ctx context.Context, key string) ([]objects.Object, error) {
	return p.server.listFiles(ctx, objects.Attachments(key), "")
}

// listFiles returns every file of a namespace under a prefix, without recording
// a call.
func (s *server) listFiles(ctx context.Context, namespace, prefix string) ([]objects.Object, error) {
	files := []objects.Object{}
	options := objects.ListOptions{Prefix: prefix, Limit: 1000}
	for {
		page, err := s.objects.List(ctx, namespace, options)
		if err != nil {
			return nil, err
		}
		files = append(files, page.Items...)
		if page.Next == "" {
			return files, nil
		}
		options.Cursor = page.Next
	}
}

func (p *filesPort) Recorded(ctx context.Context, runID string, version activity.Version) (objects.Object, error) {
	return p.server.objects.Recorded(ctx, runID, version)
}

func (p *filesPort) OpenRecorded(ctx context.Context, runID string, version activity.Version, etag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	return p.server.objects.OpenRecorded(ctx, runID, version, etag, part)
}
