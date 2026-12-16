package corpus

import "code.kilantis.com/ordos/internal/objects"

// ScopeResolver turns a job's declared scope kinds into selectors bound to the
// element the server captured for that job. A job never supplies that identity
// itself. Run and workflow declarations recorded before those scopes were
// merged into the element resolve to the element.
func ScopeResolver(element Scope) (func([]objects.Scope) (Filter, error), error) {
	if element.Kind != ElementScope {
		return nil, &ValidationError{Field: "element", Problem: "must be an element scope"}
	}
	if err := element.Validate(); err != nil {
		return nil, err
	}
	return func(scopes []objects.Scope) (Filter, error) {
		var filter Filter
		seen := make(map[Scope]bool)
		for _, kind := range scopes {
			var scope Scope
			switch kind {
			case objects.Project:
				scope = Scope{Kind: ProjectScope}
			case objects.Element, objects.Run, objects.Workflow:
				scope = element
			default:
				return nil, &ValidationError{Field: "access", Problem: "scope must be project or element"}
			}
			if seen[scope] {
				continue
			}
			seen[scope] = true
			filter = append(filter, Selector{Scope: scope})
		}
		return filter, nil
	}, nil
}
