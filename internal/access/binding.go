package access

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrNoBinding = errors.New("IAM binding does not exist")

// ServicePrincipalPrefix begins a service-account principal, e.g. "sa:ci-bot".
const ServicePrincipalPrefix = "sa:"

// WorkflowPrincipalPrefix begins the principals of jobs: "wf:build" holds the
// roles of every job of the workflow build, "wf:build:test" those of one job.
const WorkflowPrincipalPrefix = "wf:"

// TrialPrincipalPrefix begins the principals of the jobs of a trial whose draft
// declares other roles than the published ones: "trial:<run>:<job>". They last
// as long as the trial.
const TrialPrincipalPrefix = "trial:"

// Binding lists the roles assigned to a principal.
type Binding struct {
	ETag      string
	Principal string
	Kind      string
	Roles     []Assignment
}

// Binding kinds, derived from the principal's prefix for display grouping.
const (
	BindingUser       = "user"
	BindingService    = "service"
	BindingFederation = "federation"
	BindingWorkflow   = "workflow"
	BindingTrial      = "trial"
)

// AccountPrincipal names a local account of the kind.
func AccountPrincipal(kind, id string) string {
	if kind == BindingService {
		return ServicePrincipalPrefix + id
	}
	return id
}

// Principal names the caller as a role assignment does.
func (c Caller) Principal() string {
	if c.Proof == ByServiceToken {
		return AccountPrincipal(BindingService, c.ID)
	}
	return c.ID
}

// KindOfPrincipal derives a binding's display kind from its principal prefix.
func KindOfPrincipal(principal string) string {
	switch {
	case strings.HasPrefix(principal, FederationPrincipalPrefix):
		return BindingFederation
	case strings.HasPrefix(principal, ServicePrincipalPrefix):
		return BindingService
	case strings.HasPrefix(principal, WorkflowPrincipalPrefix):
		return BindingWorkflow
	case strings.HasPrefix(principal, TrialPrincipalPrefix):
		return BindingTrial
	default:
		return BindingUser
	}
}

// WorkflowPrincipal names the jobs of a workflow, or one of them.
func WorkflowPrincipal(workflow, job string) string {
	if job == "" {
		return WorkflowPrincipalPrefix + workflow
	}
	return WorkflowPrincipalPrefix + workflow + ":" + job
}

// ParseWorkflowPrincipal reads what WorkflowPrincipal writes; job is empty for
// a whole workflow.
func ParseWorkflowPrincipal(principal string) (workflow, job string, err error) {
	rest, found := strings.CutPrefix(principal, WorkflowPrincipalPrefix)
	workflow, job, oneJob := strings.Cut(rest, ":")
	if !found || workflow == "" || oneJob && (job == "" || strings.Contains(job, ":")) || len(principal) > maxPrincipal || !utf8.ValidString(principal) || strings.ContainsFunc(principal, unicode.IsControl) {
		return "", "", fmt.Errorf("%w: want wf:<workflow> or wf:<workflow>:<job>", ErrInvalidPrincipal)
	}
	return workflow, job, nil
}

// TrialPrincipal names a job of a trial. An empty job gives the beginning of
// the principals of all its jobs.
func TrialPrincipal(run, job string) string { return TrialPrincipalPrefix + run + ":" + job }

// TrialRoles are the roles a draft declares for the jobs of a trial, each with
// those of its workflow.
type TrialRoles struct {
	Run, Workflow string
	Jobs          map[string][]Assignment
	// Own is set when they differ from the roles the published jobs hold.
	Own bool
}

const maxPrincipal = 2048

// RoleChange is what a publication changes in the roles of one workflow or job.
type RoleChange struct {
	Principal string       `json:"principal"`
	Workflow  string       `json:"workflow"`
	Job       string       `json:"job,omitempty" doc:"Omitted for the roles every job of the workflow has."`
	Add       []Assignment `json:"add"`
	Remove    []Assignment `json:"remove"`
	// Refused says why the caller may not make the change.
	Refused string `json:"refused,omitempty" doc:"Why the caller may not make this change. Publication would refuse it for the same reason."`
}
