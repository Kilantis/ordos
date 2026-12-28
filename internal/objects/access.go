package objects

import (
	"fmt"
	"slices"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
)

type Scope string

const (
	Project Scope = "project"
	Element Scope = "element"
	Run     Scope = "run"
	Input   Scope = "input"
	Output  Scope = "output"
	Assets  Scope = "assets"
	// Workflow is the storage of the run's workflow, shared by all its runs
	// and versions. For objects, its assets/ folder holds the assets of the
	// run's definitions version, read-only.
	Workflow Scope = "workflow"
)

// Everything is the knowledge prefix that covers every entry.
const Everything = "*"

type ReadAccess struct {
	Objects []Scope `json:"objects,omitzero"`
	// Memory is granted unless it is false.
	Memory    *bool    `json:"memory,omitzero" doc:"Read memory: the global entries with the changes of the run's element. Omission grants it."`
	Knowledge []string `json:"knowledge,omitzero" doc:"Prefixes of the knowledge keys to read, or * for all of them. Omission grants all."`
	Secrets   []string `json:"secrets,omitzero"`
	Variables []string `json:"variables,omitzero"`
	// Cache grants access to shared job archives, without scope restrictions.
	Cache bool `json:"cache,omitzero"`
	// Entries grants reading the entries of the run's element.
	Entries bool `json:"entries,omitzero" doc:"Read the entries of the run's element."`
}

type WriteAccess struct {
	Objects   []Scope  `json:"objects,omitzero"`
	Memory    bool     `json:"memory,omitzero" doc:"Change memory for the run's element. Global memory stays as it is."`
	Knowledge []string `json:"knowledge,omitzero" doc:"Prefixes of the knowledge keys to change, or * for all of them."`
	Cache     bool     `json:"cache,omitzero"`
	// Entries grants writing and deleting the entries of the run's element.
	Entries bool `json:"entries,omitzero" doc:"Write and delete the entries of the run's element."`
	// Element grants setting the title and link of the run's element, and
	// closing or reopening it.
	Element bool `json:"element,omitzero" doc:"Set the title and link of the run's element, close and reopen it."`
}

type Access struct {
	Read  ReadAccess  `json:"read,omitzero"`
	Write WriteAccess `json:"write,omitzero"`
}

func ReadScopes(scopes, defaults []Scope) []Scope {
	if scopes != nil {
		return slices.Clone(scopes)
	}
	return slices.Clone(defaults)
}

func (a Access) ReadsMemory() bool { return a.Read.Memory == nil || *a.Read.Memory }

// KnowledgeRead returns the prefixes a job reads, nil when it reads everything.
func (a Access) KnowledgeRead() []string {
	if a.Read.Knowledge == nil {
		return nil
	}
	return prefixes(a.Read.Knowledge)
}

// KnowledgeWrite returns the prefixes a job writes, nil when it writes
// everything.
func (a Access) KnowledgeWrite() []string { return prefixes(a.Write.Knowledge) }

func prefixes(declared []string) []string {
	if slices.Contains(declared, Everything) {
		return nil
	}
	return append([]string{}, declared...)
}

func (a Access) ObjectsRead() []Scope {
	return ReadScopes(a.Read.Objects, []Scope{Project, Element, Run, Input, Assets})
}

func (a Access) ObjectsWrite(producer bool) []Scope {
	scopes := slices.Clone(a.Write.Objects)
	if !producer {
		scopes = slices.DeleteFunc(scopes, func(scope Scope) bool { return scope == Output })
	}
	return scopes
}

func (a Access) Validate(producer bool) error {
	writes := []Scope{Project, Element, Run, Workflow}
	if producer {
		writes = append(writes, Output)
	}
	for _, operation := range []struct {
		name            string
		scopes, allowed []Scope
	}{
		{"read", a.Read.Objects, []Scope{Project, Element, Run, Input, Assets, Workflow}}, {"write", a.Write.Objects, writes},
	} {
		seen := make(map[Scope]bool)
		for _, scope := range operation.scopes {
			if !slices.Contains(operation.allowed, scope) {
				return fmt.Errorf("access.%s.objects: scope %q is not allowed", operation.name, scope)
			}
			if seen[scope] {
				return fmt.Errorf("access.%s.objects: duplicate scope %q", operation.name, scope)
			}
			seen[scope] = true
		}
	}
	for _, named := range []struct {
		field string
		names []string
	}{{"read.secrets", a.Read.Secrets}, {"read.variables", a.Read.Variables}, {"read.knowledge", a.Read.Knowledge}, {"write.knowledge", a.Write.Knowledge}} {
		seen := make(map[string]bool)
		for _, name := range named.names {
			if name == "" {
				return fmt.Errorf("access.%s: empty name", named.field)
			}
			if seen[name] {
				return fmt.Errorf("access.%s: duplicate name %q", named.field, name)
			}
			seen[name] = true
		}
	}
	if len(a.Read.Knowledge) > entrykey.MaxPrefixes || len(a.Write.Knowledge) > entrykey.MaxPrefixes {
		return fmt.Errorf("access: knowledge grants must contain at most %d prefixes each", entrykey.MaxPrefixes)
	}
	for _, prefix := range slices.Concat(a.Read.Knowledge, a.Write.Knowledge) {
		if prefix != Everything && !entrykey.Prefix(prefix) {
			return fmt.Errorf("access: knowledge prefix %q must be the beginning of a key, or %s", prefix, Everything)
		}
	}
	return nil
}
