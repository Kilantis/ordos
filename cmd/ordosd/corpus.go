package main

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
)

// corpusPort gives the API access to memories and knowledge.
type corpusPort struct{ server *server }

func (p *corpusPort) Entries(caller access.Caller) *corpusstore.Store {
	return p.server.corpus.For(caller.ID, activity.Caller{}, nil)
}

func (p *corpusPort) JobEntries(ctx context.Context, job access.Job) (*corpusstore.Store, corpus.JobContext, error) {
	s := p.server
	attempt, err := s.workflows.GetJobRun(ctx, job.Execution)
	if err != nil {
		return nil, corpus.JobContext{}, err
	}
	if attempt.Status.State.IsTerminal() {
		return nil, corpus.JobContext{}, errJobEnded
	}
	captured, err := (&jobsPort{server: s}).jobContext(ctx, attempt)
	if err != nil {
		return nil, corpus.JobContext{}, err
	}
	caller := activity.Caller{RunID: captured.RunID, JobRunID: attempt.ID, API: activity.Context}
	return s.corpus.For(attempt.ID, caller, s.jobLifetimeGuard(attempt.ID)), captured, nil
}

func (p *corpusPort) MaxEntryBytes(collection corpus.Collection) int {
	return p.server.corpusLimits().EntryBytes[collection]
}

func (p *corpusPort) Activity(ctx context.Context, filter activity.Filter) (activity.Page, error) {
	return p.server.activity.List(ctx, filter)
}

func (p *corpusPort) ForgetActivity(ctx context.Context, runID string) error {
	return p.server.activity.Forget(ctx, runID)
}

var errJobEnded = api.Refuse(api.Forbidden, "the job has ended")

// jobLifetimeGuard refuses a call once the attempt has ended. The attempt's
// job and identity are immutable; its lifecycle is not.
func (s *server) jobLifetimeGuard(attempt string) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.workflows.GetJobRunTx(ctx, tx, attempt)
		if err != nil {
			return err
		}
		if current.Status.State.IsTerminal() {
			return errJobEnded
		}
		return nil
	}
}

func (s *server) corpusLimits() corpusstore.Limits {
	settings := s.runtimeSettings.current.Load()
	return corpusstore.Limits{
		EntryBytes: map[corpus.Collection]int{corpus.Memory: settings.MemoryEntryKiB << 10, corpus.Knowledge: settings.KnowledgeEntryKiB << 10},
		Language:   settings.Languages.Documentation,
	}
}

// startSearchEngine starts the engine that embeds the entries, in a build with
// an embedding model.
func (s *server) startSearchEngine(ctx context.Context) error {
	options, available := s.embeddingModel()
	if !available {
		return nil
	}
	options.Log = s.log
	options.Concurrency = func() int { return s.runtimeSettings.current.Load().IndexConcurrency }
	engine, err := corpus.NewEngine(ctx, s.corpus.Index(), options)
	if err != nil {
		return fmt.Errorf("starting the search engine: %w", err)
	}
	s.searchEngine = engine
	s.corpus.UseEngine(engine)
	return nil
}
