package corpus

import "code.kilantis.com/ordos/internal/objects"

// ScopeResolver turns a job's declared scope kinds into selectors bound to the
// run, element and workflow the server captured for that job. A job never
// supplies those identities itself.
func ScopeResolver(runID string, element, workflow Scope) (func([]objects.Scope) (Filter, error), error) {
	run := Scope{Kind: RunScope, ID: runID}
	if err := run.Validate(); err != nil {
		return nil, err
	}
	if element.Kind != ElementScope {
		return nil, &ValidationError{Field: "element", Problem: "must be an element scope"}
	}
	if err := element.Validate(); err != nil {
		return nil, err
	}
	if workflow.Kind != WorkflowScope {
		return nil, &ValidationError{Field: "workflow", Problem: "must be a workflow scope"}
	}
	if err := workflow.Validate(); err != nil {
		return nil, err
	}
	return func(scopes []objects.Scope) (Filter, error) {
		var filter Filter
		for _, kind := range scopes {
			var scope Scope
			switch kind {
			case objects.Project:
				scope = Scope{Kind: ProjectScope}
			case objects.Element:
				scope = element
			case objects.Run:
				scope = run
			case objects.Workflow:
				scope = workflow
			default:
				return nil, &ValidationError{Field: "access", Problem: "scope must be project, element, run or workflow"}
			}
			filter = append(filter, Selector{Scope: scope})
		}
		return filter, nil
	}, nil
}
