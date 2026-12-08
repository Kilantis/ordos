package main

import (
	"context"
	"database/sql"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

// corpusPort opens knowledge and memory sessions for the API. They share job
// context and lifecycle checks, with separate stores, indexes and permissions.
type corpusPort struct{ server *server }

func (p *corpusPort) OpenKnowledge(ctx context.Context, caller access.Caller, job *access.Job) (api.KnowledgeSession, error) {
	s := p.server
	settings := s.runtimeSettings.current.Load().Clone()
	authority := knowledge.Access{Actor: caller.ID, Languages: settings.Languages}
	var guard func(context.Context, *sql.Tx) error
	if job == nil {
		has := caller.Holds
		// Routes check permissions for the requested scope first.
		// The service then checks which operations the caller may perform.
		canRead := has(access.KnowledgeGet) || has(access.KnowledgeRevisionsGet) || has(access.ProjectKnowledgeGet) || has(access.ElementsKnowledgeGet) || has(access.RunsKnowledgeGet) || has(access.WorkflowsKnowledgeGet) ||
			has(access.ProjectKnowledgeIndexGet) || has(access.ElementsKnowledgeIndexGet) || has(access.RunsKnowledgeIndexGet) || has(access.WorkflowsKnowledgeIndexGet) ||
			has(access.ProjectKnowledgePassagesGet) || has(access.ElementsKnowledgePassagesGet) || has(access.RunsKnowledgePassagesGet) || has(access.WorkflowsKnowledgePassagesGet) ||
			has(access.ProjectKnowledgeRevisionsGet) || has(access.ElementsKnowledgeRevisionsGet) || has(access.RunsKnowledgeRevisionsGet) || has(access.WorkflowsKnowledgeRevisionsGet) ||
			has(access.KnowledgeLookup) || has(access.KnowledgeSearch) ||
			has(access.RunsActivityList) || has(access.RunsActivityKnowledgeGet)
		canList := has(access.ProjectKnowledgeList) || has(access.ElementsKnowledgeList) || has(access.RunsKnowledgeList) || has(access.WorkflowsKnowledgeList) ||
			has(access.IndexesKnowledgeGet)
		canDelete := has(access.ProjectKnowledgeDelete) || has(access.ElementsKnowledgeDelete) || has(access.RunsKnowledgeDelete) || has(access.WorkflowsKnowledgeDelete)
		canExclude := has(access.ProjectKnowledgeExclude) || has(access.ElementsKnowledgeExclude) || has(access.RunsKnowledgeExclude) || has(access.WorkflowsKnowledgeExclude) ||
			has(access.ProjectKnowledgeInclude) || has(access.ElementsKnowledgeInclude) || has(access.RunsKnowledgeInclude) || has(access.WorkflowsKnowledgeInclude)
		authority.Operator = &knowledge.OperatorRights{
			List: canList, Read: canRead,
			Delete: canDelete, Exclude: canExclude,
			Audit: has(access.AuditsKnowledgeGet), Reindex: has(access.KnowledgeReindex),
		}
	} else {
		captured, attempt, err := s.jobCorpusContext(ctx, job)
		if err != nil {
			return api.KnowledgeSession{}, err
		}
		authority = knowledge.Access{Actor: attempt, Job: attempt, RunID: captured.RunID, Element: captured.Element, Workflow: captured.Workflow, Languages: captured.Languages}
		authority.Read, authority.Write, err = knowledge.ResolveAccess(captured.Access, captured.RunID, captured.Element, captured.Workflow)
		if err != nil {
			return api.KnowledgeSession{}, err
		}
		guard = s.jobLifetimeGuard(attempt)
	}
	store, err := s.knowledge.ForRequest(settings.KnowledgeLimits.StorageLimits(), guard)
	if err != nil {
		return api.KnowledgeSession{}, err
	}
	store = store.WithActor(authority.RunID, authority.Job)
	return api.KnowledgeSession{Service: knowledge.NewService(store, authority, s.knowledgeEngine), Limits: settings.KnowledgeLimits}, nil
}

// jobCorpusContext returns the run context captured for a job and the
// attempt that identifies it, refusing a job that has already ended.
func (s *server) jobCorpusContext(ctx context.Context, job *access.Job) (corpus.JobContext, string, error) {
	attempt, err := s.workflows.GetJobRun(ctx, job.Execution)
	if err != nil {
		return corpus.JobContext{}, "", err
	}
	if attempt.Status.State.IsTerminal() {
		return corpus.JobContext{}, "", api.Refuse(api.Forbidden, "the job has ended")
	}
	captured, err := (&jobsPort{server: s}).knowledgeContext(ctx, attempt)
	if err != nil {
		return corpus.JobContext{}, "", err
	}
	return captured, attempt.ID, nil
}

// jobLifetimeGuard refuses a write once the attempt has ended. The attempt's
// job and identity are immutable; its lifecycle is not.
func (s *server) jobLifetimeGuard(attempt string) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.workflows.GetJobRunTx(ctx, tx, attempt)
		if err != nil {
			return err
		}
		if current.Status.State.IsTerminal() {
			return api.Refuse(api.Forbidden, "the job has ended")
		}
		return nil
	}
}

func (p *corpusPort) CheckKnowledgeRun(ctx context.Context, id string) error {
	_, err := p.server.engine.GetRun(ctx, id)
	return err
}

// ForgetRunActivity removes a run's knowledge entry and memory reads and activity.
func (p *corpusPort) ForgetRunActivity(ctx context.Context, runID string) error {
	s := p.server
	if err := s.knowledge.ForgetReads(ctx, runID); err != nil {
		return err
	}
	if err := s.knowledge.ForgetActivity(ctx, runID); err != nil {
		return err
	}
	if err := s.memories.ForgetReads(ctx, runID); err != nil {
		return err
	}
	return s.memories.ForgetActivity(ctx, runID)
}
