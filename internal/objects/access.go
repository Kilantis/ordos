package objects

import (
	"fmt"
	"slices"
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

type ReadAccess struct {
	Objects   []Scope `json:"objects,omitzero"`
	Memory    []Scope `json:"memory,omitzero"`
	Knowledge []Scope `json:"knowledge,omitzero"`
	// MemoryElements names element types whose memories the job reads in
	// every element of that type, not only in its run's element. It grants no
	// write.
	MemoryElements []string `json:"memoryElements,omitzero" doc:"Element types whose memories the job reads in every element of that type."`
	Secrets        []string `json:"secrets,omitzero"`
	Variables      []string `json:"variables,omitzero"`
	// Cache grants access to shared job archives, without scope restrictions.
	Cache bool `json:"cache,omitzero"`
	// Entries grants reading the entries of the run's element.
	Entries bool `json:"entries,omitzero" doc:"Read the entries of the run's element."`
}

type WriteAccess struct {
	Objects   []Scope `json:"objects,omitzero"`
	Memory    []Scope `json:"memory,omitzero"`
	Knowledge []Scope `json:"knowledge,omitzero"`
	Cache     bool    `json:"cache,omitzero"`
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

// MemoryReadScopes, MemoryWriteScopes and KnowledgeReadScopes are the scopes a
// job gets when it declares none; a job declaring none gets no knowledge
// write. CorpusScopes are the memory and knowledge scopes a job may declare.
func MemoryReadScopes() []Scope { return []Scope{Project, Element} }

func MemoryWriteScopes() []Scope { return []Scope{Element} }

func KnowledgeReadScopes() []Scope { return []Scope{Project} }

func CorpusScopes() []Scope { return []Scope{Project, Element} }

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
	for _, resource := range []struct {
		name                                 string
		readScopes, writeScopes, read, write []Scope
	}{
		{"objects", a.Read.Objects, a.Write.Objects, []Scope{Project, Element, Run, Input, Assets, Workflow}, writes},
		{"memory", a.Read.Memory, a.Write.Memory, CorpusScopes(), CorpusScopes()},
		{"knowledge", a.Read.Knowledge, a.Write.Knowledge, CorpusScopes(), CorpusScopes()},
	} {
		for _, operation := range []struct {
			name            string
			scopes, allowed []Scope
		}{
			{"read", resource.readScopes, resource.read}, {"write", resource.writeScopes, resource.write},
		} {
			seen := make(map[Scope]bool)
			for _, scope := range operation.scopes {
				if !slices.Contains(operation.allowed, scope) {
					if resource.name != "objects" && (scope == Run || scope == Workflow) {
						return fmt.Errorf("access.%s.%s: scope %q is not allowed; run and workflow notes belong to element", operation.name, resource.name, scope)
					}
					return fmt.Errorf("access.%s.%s: scope %q is not allowed", operation.name, resource.name, scope)
				}
				if seen[scope] {
					return fmt.Errorf("access.%s.%s: duplicate scope %q", operation.name, resource.name, scope)
				}
				seen[scope] = true
			}
		}
	}
	seen := make(map[string]bool)
	for _, elementType := range a.Read.MemoryElements {
		if !elementTypeSlug(elementType) {
			return fmt.Errorf("access.read.memoryElements: %q is not an element type: use up to 20 lowercase letters and digits, with single hyphens between them", elementType)
		}
		if seen[elementType] {
			return fmt.Errorf("access.read.memoryElements: duplicate element type %q", elementType)
		}
		seen[elementType] = true
	}
	for _, named := range []struct {
		field string
		names []string
	}{{"secrets", a.Read.Secrets}, {"variables", a.Read.Variables}} {
		seen := make(map[string]bool)
		for _, name := range named.names {
			if name == "" {
				return fmt.Errorf("access.read.%s: empty name", named.field)
			}
			if seen[name] {
				return fmt.Errorf("access.read.%s: duplicate name %q", named.field, name)
			}
			seen[name] = true
		}
	}
	return nil
}

// elementTypeSlug reports whether a value follows the element type rule:
// lowercase letters and digits with single hyphens between them, at most 20
// bytes.
func elementTypeSlug(value string) bool {
	if value == "" || len(value) > 20 || value[0] == '-' || value[len(value)-1] == '-' {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && value[i-1] != '-':
		default:
			return false
		}
	}
	return true
}
