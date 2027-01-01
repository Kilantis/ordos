package definitions

import (
	"fmt"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/workflow"
)

// DeclaredRoles collects workflow and job assignments for comparison with IAM.
func DeclaredRoles(workflows map[string]workflow.Spec[Job]) []access.Binding {
	bindings := []access.Binding{}
	declare := func(workflow, job string, roles []access.Assignment) {
		if len(roles) > 0 {
			bindings = append(bindings, access.Binding{Principal: access.WorkflowPrincipal(workflow, job), Kind: access.BindingWorkflow, Roles: roles})
		}
	}
	for id, spec := range workflows {
		declare(id, "", spec.Defaults.Roles)
		for name, job := range spec.Jobs {
			declare(id, name, job.Spec.Roles)
		}
	}
	return bindings
}

// checkRoles checks what a declaration alone can tell; publication also checks
// that the roles exist.
func checkRoles(refusal *Refusal, field string, roles []access.Assignment) {
	seen := make(map[access.Assignment]bool, len(roles))
	for i, assignment := range roles {
		where := fmt.Sprintf("%s[%d]", field, i)
		if assignment.Role == "" {
			refusal.refuse(where+".role", "the name of a role", "nothing")
		}
		if err := assignment.Condition.Check(); err != nil {
			refusal.refuse(where+".condition", "a prefix or an element type", err.Error())
		}
		if seen[assignment] {
			refusal.refuse(where, "each role once per condition", assignment.String())
		}
		seen[assignment] = true
	}
}
