package memories

import (
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

// ResolveAccess binds a job's declared memory scopes to the server-owned run identity.
func ResolveAccess(access objects.Access, runID string, element, workflow corpus.Scope) (read, write corpus.Filter, err error) {
	resolve, err := corpus.ScopeResolver(runID, element, workflow)
	if err != nil {
		return nil, nil, err
	}
	read, err = resolve(objects.ReadScopes(access.Read.Memory, objects.KnowledgeScopes()))
	if err != nil {
		return nil, nil, err
	}
	write, err = resolve(access.Write.Memory)
	if err != nil {
		return nil, nil, err
	}
	return read, write, nil
}
