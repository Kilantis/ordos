package access

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
)

// ErrInvalidCondition rejects a condition no resource could satisfy.
var ErrInvalidCondition = errors.New("invalid condition")

// maxConditionPrefix covers the longest path of a file.
const maxConditionPrefix = 1024

// Condition narrows a role assignment to some resources. An empty field sets no
// limit, and several fields all apply. A request describes what it reaches the
// same way: reading one key reaches that key, listing reaches its prefix.
type Condition struct {
	Prefix      string `json:"prefix,omitempty" doc:"Beginning of the parameter names, keys, file paths or definition paths the role applies to."`
	ElementType string `json:"elementType,omitempty" doc:"Type of the elements the role applies to."`
}

// ConditionField names a field of Condition.
type ConditionField string

const (
	ByPrefix      ConditionField = "prefix"
	ByElementType ConditionField = "elementType"
)

// Covers reports whether everything other reaches satisfies the condition.
func (c Condition) Covers(other Condition) bool {
	return strings.HasPrefix(other.Prefix, c.Prefix) &&
		(c.ElementType == "" || c.ElementType == other.ElementType)
}

// Check refuses values no key, path or element type can have.
func (c Condition) Check() error {
	if len(c.Prefix) > maxConditionPrefix || !utf8.ValidString(c.Prefix) || strings.ContainsFunc(c.Prefix, unicode.IsControl) {
		return fmt.Errorf("%w: prefix must contain at most %d UTF-8 bytes without control characters", ErrInvalidCondition, maxConditionPrefix)
	}
	if c.ElementType != "" && (len(c.ElementType) > 20 || !entrykey.Slug(c.ElementType)) {
		return fmt.Errorf("%w: elementType must be a lowercase slug of at most 20 characters", ErrInvalidCondition)
	}
	return nil
}

func (c Condition) String() string {
	var parts []string
	if c.Prefix != "" {
		parts = append(parts, "prefix "+c.Prefix)
	}
	if c.ElementType != "" {
		parts = append(parts, "element type "+c.ElementType)
	}
	return strings.Join(parts, " and ")
}

// ConditionFields lists the fields supported by this permission.
func (p Permission) ConditionFields() []ConditionField {
	switch p {
	case MemoriesList, MemoriesGet, MemoriesUpdate, MemoriesDelete,
		KnowledgeList, KnowledgeGet, KnowledgeUpdate, KnowledgeDelete,
		FilesList, FilesGet, FilesUpdate, FilesDelete,
		DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsDelete, DefinitionsDraftsPublish,
		TrialsCreate,
		ParametersList, ParametersGet, ParametersUpdate, ParametersDelete:
		return []ConditionField{ByPrefix}
	case ContextsList, ContextsGet, ContextsUpdate, ContextsDelete:
		return []ConditionField{ByPrefix, ByElementType}
	case ConversationsList, ConversationsGet, ConversationsCreate:
		return []ConditionField{ByElementType}
	}
	return []ConditionField{}
}

// LimitedBy lists the fields that can limit an assignment of the permissions
// and still leave it one of them.
func LimitedBy(permissions []Permission) []ConditionField {
	fields := []ConditionField{}
	for _, field := range []ConditionField{ByPrefix, ByElementType} {
		if slices.ContainsFunc(permissions, func(p Permission) bool { return slices.Contains(p.ConditionFields(), field) }) {
			fields = append(fields, field)
		}
	}
	return fields
}

// accepts reports whether an assignment under the condition grants the
// permission on some resource.
func (p Permission) accepts(c Condition) bool {
	if c == (Condition{}) {
		return true
	}
	fields := p.ConditionFields()
	if c.ElementType != "" && !slices.Contains(fields, ByElementType) {
		return false
	}
	if c.Prefix == "" {
		return true
	}
	// Knowledge files follow the entry key. Contexts also cover file
	// paths, which can contain characters that entry keys cannot.
	switch p {
	case MemoriesList, MemoriesGet, MemoriesUpdate, MemoriesDelete,
		KnowledgeList, KnowledgeGet, KnowledgeUpdate, KnowledgeDelete:
		return entrykey.Prefix(c.Prefix)
	case DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsDelete, DefinitionsDraftsPublish:
		return reachesDefinitions(c.Prefix, definitionPaths...)
	case TrialsCreate:
		return reachesDefinitions(c.Prefix, workflowPaths)
	}
	return slices.Contains(fields, ByPrefix)
}

// reachesDefinitions reports whether a prefix covers some definition under one
// of the paths.
func reachesDefinitions(prefix string, paths ...string) bool {
	return slices.ContainsFunc(paths, func(path string) bool {
		return strings.HasPrefix(path, prefix) || strings.HasSuffix(path, "/") && strings.HasPrefix(prefix, path)
	})
}

const workflowPaths = "workflows/"

// definitionPaths begin the paths of the parts of the definitions.
var definitionPaths = []string{workflowPaths, "variables/", "experiments/", "prompts/", "context", "triggers/", "elements/", "resources/"}
