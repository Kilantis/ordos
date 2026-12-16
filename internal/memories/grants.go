package memories

import (
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
)

// ResolveAccess binds a job's declared memory scopes to the server-owned element identity.
func ResolveAccess(access objects.Access, element corpus.Scope) (read, write corpus.Filter, err error) {
	resolve, err := corpus.ScopeResolver(element)
	if err != nil {
		return nil, nil, err
	}
	read, err = resolve(objects.ReadScopes(access.Read.Memory, objects.MemoryReadScopes()))
	if err != nil {
		return nil, nil, err
	}
	write, err = resolve(objects.ReadScopes(access.Write.Memory, objects.MemoryWriteScopes()))
	if err != nil {
		return nil, nil, err
	}
	return read, write, nil
}
