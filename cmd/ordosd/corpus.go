package main

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
)

// corpusPort gives the API access to memories and knowledge.
type corpusPort struct{ server *server }

func (p *corpusPort) Entries(caller access.Caller) *corpusstore.Store {
	recorded, guard := p.server.standardCall(caller, nil)
	return p.server.corpus.For(caller.ID, recorded, guard)
}

func (p *corpusPort) JobEntries(ctx context.Context, job access.Job) (*corpusstore.Store, corpus.JobContext, error) {
	s := p.server
	attempt, err := s.runningJob(ctx, job)
	if err != nil {
		return nil, corpus.JobContext{}, err
	}
	captured, err := (&jobsPort{server: s}).jobContext(ctx, attempt)
	if err != nil {
		return nil, corpus.JobContext{}, err
	}
	// The job of a trial is told another element than the one that keeps its
	// memory.
	captured.Element = attempt.Spec.Element.String()
	return s.corpus.For(attempt.ID, s.contextCaller(attempt), s.jobLifetimeGuard(attempt.ID)), captured, nil
}

func (p *corpusPort) MaxEntryBytes(collection corpus.Collection) int {
	return p.server.corpusLimits().EntryBytes[collection]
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
		EntryBytes: map[corpus.Collection]int{corpus.Memory: settings.Lifecycle.Limits.Memory.EntryKiB << 10, corpus.Knowledge: settings.Lifecycle.Limits.Knowledge.EntryKiB << 10},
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
