package objects

import (
	"fmt"
	"slices"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
)

// Everything is the knowledge prefix that covers every entry.
const Everything = "*"

// ReadAccess declares what a job reads. A field that is a pointer grants its
// resource unless it is false.
type ReadAccess struct {
	Files      *bool    `json:"files,omitzero" doc:"Read global files with the current element's changes applied. Enabled by default."`
	Input      *bool    `json:"input,omitzero" doc:"Read the events that started the run and outputs from earlier phases and steps. Enabled by default."`
	Scratch    *bool    `json:"scratch,omitzero" doc:"Read scratch files shared by jobs in this run. Enabled by default."`
	Memory     *bool    `json:"memory,omitzero" doc:"Read global memory with the current element's changes applied. Enabled by default."`
	Knowledge  []string `json:"knowledge,omitzero" doc:"Prefixes of the knowledge keys to read, or * for all of them. Omission grants all."`
	Secrets    []string `json:"secrets,omitzero"`
	Variables  []string `json:"variables,omitzero" doc:"Variables the job can read on demand from the run's definitions."`
	Parameters []string `json:"parameters,omitzero" doc:"Parameters the job reads on demand."`
	// Cache grants access to shared job archives, without scope restrictions.
	Cache bool `json:"cache,omitzero"`
	// Entries grants reading the entries of the run's element.
	Entries bool `json:"entries,omitzero" doc:"Read the entries of the run's element."`
}

type WriteAccess struct {
	Files     bool     `json:"files,omitzero" doc:"Change files for the run's element. Global files stay as they are."`
	Output    bool     `json:"output,omitzero" doc:"Add outputs. The job responsible for the step's action can also set it."`
	Scratch   bool     `json:"scratch,omitzero" doc:"Change scratch files shared by jobs in this run."`
	Memory    bool     `json:"memory,omitzero" doc:"Change memory for the run's element. Global memory stays as it is."`
	Knowledge []string `json:"knowledge,omitzero" doc:"Prefixes of the knowledge keys to change, or * for all of them."`
	Cache     bool     `json:"cache,omitzero"`
	// Entries also grants the read needed to edit an entry.
	Entries bool `json:"entries,omitzero" doc:"Read, write and delete the entries of the run's element."`
	// Element grants setting the title and link of the run's element, and
	// closing or reopening it.
	Element bool `json:"element,omitzero" doc:"Set the title and link of the run's element, close and reopen it."`
}

type Access struct {
	Read  ReadAccess  `json:"read,omitzero"`
	Write WriteAccess `json:"write,omitzero"`
}

func granted(declared *bool) bool { return declared == nil || *declared }

func (a Access) ReadsFiles() bool   { return granted(a.Read.Files) }
func (a Access) ReadsInput() bool   { return granted(a.Read.Input) }
func (a Access) ReadsScratch() bool { return granted(a.Read.Scratch) }
func (a Access) ReadsEntries() bool { return a.Read.Entries || a.Write.Entries }
func (a Access) ReadsMemory() bool  { return granted(a.Read.Memory) }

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

func (a Access) Validate() error {
	for _, named := range []struct {
		field string
		names []string
	}{{"read.secrets", a.Read.Secrets}, {"read.variables", a.Read.Variables}, {"read.parameters", a.Read.Parameters}, {"read.knowledge", a.Read.Knowledge}, {"write.knowledge", a.Write.Knowledge}} {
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
