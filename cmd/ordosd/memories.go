package main

import (
	"context"
	"database/sql"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/memories"
)

func (p *corpusPort) OpenMemories(ctx context.Context, caller access.Caller, job *access.Job) (api.MemorySession, error) {
	s := p.server
	settings := s.runtimeSettings.current.Load().Clone()
	authority := memories.Access{Actor: caller.ID, Languages: settings.Languages}
	var guard func(context.Context, *sql.Tx) error
	if job == nil {
		has := caller.Holds
		// Routes check individual scoped permissions before opening this
		// service; these flags are the coarser, scope-agnostic rights the
		// memories package itself authorizes against.
		canRead := has(access.MemoriesGet) || has(access.MemoriesRevisionsGet) || has(access.ProjectMemoriesGet) || has(access.ElementsMemoriesGet) ||
			has(access.ProjectMemoriesIndexGet) || has(access.ElementsMemoriesIndexGet) ||
			has(access.ProjectMemoriesPassagesGet) || has(access.ElementsMemoriesPassagesGet) ||
			has(access.ProjectMemoriesRevisionsGet) || has(access.ElementsMemoriesRevisionsGet) ||
			has(access.MemoriesLookup) || has(access.MemoriesSearch) ||
			has(access.RunsActivityGet)
		canWrite := has(access.ProjectMemoriesUpdate) || has(access.ElementsMemoriesUpdate) || has(access.RunsMemoriesUpdate) || has(access.WorkflowsMemoriesUpdate)
		canList := has(access.ProjectMemoriesList) || has(access.ElementsMemoriesList) || has(access.RunsMemoriesList) || has(access.WorkflowsMemoriesList) ||
			has(access.IndexesMemoriesGet)
		canDelete := has(access.ProjectMemoriesDelete) || has(access.ElementsMemoriesDelete)
		canExclude := has(access.ProjectMemoriesExclude) || has(access.ElementsMemoriesExclude) ||
			has(access.ProjectMemoriesInclude) || has(access.ElementsMemoriesInclude)
		authority.Operator = &memories.OperatorRights{
			List: canList, Read: canRead, Write: canWrite,
			Delete: canDelete, Exclude: canExclude,
			Audit: has(access.AuditsMemoriesGet), Reindex: has(access.MemoriesReindex),
		}
	} else {
		captured, attempt, err := s.jobCorpusContext(ctx, job)
		if err != nil {
			return api.MemorySession{}, err
		}
		authority = memories.Access{Actor: attempt, Job: attempt, RunID: captured.RunID, Element: captured.Element, Languages: captured.Languages,
			ElementTypes: captured.Access.Read.MemoryElements}
		authority.Read, authority.Write, err = memories.ResolveAccess(captured.Access, captured.Element)
		if err != nil {
			return api.MemorySession{}, err
		}
		guard = s.jobLifetimeGuard(attempt)
	}
	store, err := s.memories.ForRequest(settings.MemoryLimits.StorageLimits(), guard)
	if err != nil {
		return api.MemorySession{}, err
	}
	store = store.WithActor(authority.RunID, authority.Job)
	return api.MemorySession{Service: memories.NewService(store, authority, s.memoryEngine), Limits: settings.MemoryLimits}, nil
}
