package knowledge

import (
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

// ResolveAccess binds a job's declared knowledge entry scopes to the server-owned element identity.
func ResolveAccess(access objects.Access, element corpus.Scope) (read, write corpus.Filter, err error) {
	resolve, err := corpus.ScopeResolver(element)
	if err != nil {
		return nil, nil, err
	}
	read, err = resolve(objects.ReadScopes(access.Read.Knowledge, objects.KnowledgeReadScopes()))
	if err != nil {
		return nil, nil, err
	}
	write, err = resolve(access.Write.Knowledge)
	if err != nil {
		return nil, nil, err
	}
	return read, write, nil
}
