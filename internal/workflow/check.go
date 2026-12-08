package workflow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// CheckWorkflow validates a definition without writing it. AddWorkflow and
// UpdateWorkflow use the same validation. Callers can validate a batch before
// saving any definitions; all faults are returned together with field names.
func (e *Engine[J]) CheckWorkflow(ctx context.Context, id string, spec Spec[J]) error {
	return e.check(ctx, id, spec)
}

// check validates internal consistency, project limits, and references to
// stored workflows. Validation errors are *Refusal; other errors indicate
// failed store access rather than an invalid definition.
func (e *Engine[J]) check(ctx context.Context, id string, spec Spec[J]) error {
	if err := checkWorkflow(ctx, id, spec, e.config().Limits, e.store.GetWorkflow); err != nil {
		return err
	}
	query := WorkflowQuery{Limit: maxPage}
	for {
		page, err := e.store.ListWorkflows(ctx, query)
		if err != nil {
			return fmt.Errorf("reading workflow concurrency limits: %w", err)
		}
		for _, other := range page.Items {
			if other.ID != id && other.Spec.Group(other.ID) == spec.Group(id) && other.Spec.MaxConcurrentGroupRuns != spec.MaxConcurrentGroupRuns {
				var refusal Refusal
				refusal.refuse("max-concurrent-group-runs", fmt.Sprintf("%d, matching workflow %q in concurrency group %q", other.Spec.MaxConcurrentGroupRuns, other.ID, spec.Group(id)), fmt.Sprint(spec.MaxConcurrentGroupRuns))
				return refusal.err()
			}
		}
		if page.Next == "" {
			return nil
		}
		query.Cursor = page.Next
	}
}

// CheckConcurrencyLimits validates run limits and their agreement within each
// effective concurrency group. Stores can call it inside a write transaction.
func CheckConcurrencyLimits[J any](definitions map[string]Spec[J]) error {
	var refusal Refusal
	groups := make(map[string]string)
	for _, id := range slices.Sorted(maps.Keys(definitions)) {
		spec := definitions[id]
		where := "workflows." + id + "."
		checkRunLimits(&refusal, where, spec.MaxConcurrentRuns, spec.MaxConcurrentGroupRuns)
		group := spec.Group(id)
		if previous, exists := groups[group]; exists {
			limit := definitions[previous].MaxConcurrentGroupRuns
			if spec.MaxConcurrentGroupRuns != limit {
				refusal.refuse(where+"max-concurrent-group-runs", fmt.Sprintf("%d, matching workflow %q in concurrency group %q", limit, previous, group), fmt.Sprint(spec.MaxConcurrentGroupRuns))
			}
		} else {
			groups[group] = id
		}
	}
	return refusal.err()
}

func checkRunLimits(refusal *Refusal, where string, workflowLimit, groupLimit int) {
	if workflowLimit < 0 {
		refusal.refuse(where+"max-concurrent-runs", "a nonnegative run limit", fmt.Sprint(workflowLimit))
	}
	if groupLimit < 0 {
		refusal.refuse(where+"max-concurrent-group-runs", "a nonnegative run limit", fmt.Sprint(groupLimit))
	}
}

// CheckDefinitions validates definitions against each other, including mutually
// dependent workflows that are not yet published. It performs no storage I/O.
func CheckDefinitions[J any](definitions map[string]Spec[J], limits Limits) error {
	lookup := func(_ context.Context, id string) (Workflow[J], error) {
		spec, ok := definitions[id]
		if !ok {
			return Workflow[J]{}, ErrNoWorkflow
		}
		return Workflow[J]{ID: id, Spec: spec}, nil
	}
	var combined Refusal
	for _, id := range slices.Sorted(maps.Keys(definitions)) {
		err := checkWorkflow(context.Background(), id, definitions[id], limits, lookup)
		var refusal *Refusal
		if errors.As(err, &refusal) {
			for _, fault := range refusal.Faults {
				fault.Field = "workflows." + id + "." + fault.Field
				combined.Faults = append(combined.Faults, fault)
			}
		} else if err != nil {
			return err
		}
	}
	if err := CheckConcurrencyLimits(definitions); err != nil {
		var refusal *Refusal
		if errors.As(err, &refusal) {
			for _, fault := range refusal.Faults {
				if !slices.Contains(combined.Faults, fault) {
					combined.Faults = append(combined.Faults, fault)
				}
			}
		}
	}
	return combined.err()
}

func checkWorkflow[J any](ctx context.Context, id string, spec Spec[J], limits Limits, lookup func(context.Context, string) (Workflow[J], error)) error {
	var refusal Refusal
	if !isIdentifier(id) {
		refusal.refuse("id", "an identifier of letters, digits and hyphens beginning with a letter", quote(id))
	}
	if spec.ConcurrencyGroup != "" && !isIdentifier(spec.ConcurrencyGroup) {
		refusal.refuse("concurrency-group", "an identifier of letters, digits and hyphens beginning with a letter", quote(spec.ConcurrencyGroup))
	}
	checkRunLimits(&refusal, "", spec.MaxConcurrentRuns, spec.MaxConcurrentGroupRuns)
	if len(spec.Steps) == 0 {
		refusal.refuse("steps", "at least one step", "none")
	}
	// Timeouts must fit inside their enclosing limits: job, step, workflow,
	// then project run limit. Reject impossible declarations before execution
	// rather than silently stopping them earlier than requested. Skip unset
	// levels. The job ceiling is separate and does not constrain whole steps.
	project := limit{limits.Run, "project run limit"}
	ceiling := limit{limits.MaxJobDuration, "project job ceiling"}
	checkBound(&refusal, "timeout", spec.Timeout, project)

	for _, name := range slices.Sorted(maps.Keys(spec.Jobs)) {
		job := spec.Jobs[name]
		field := "jobs." + name
		if !isIdentifier(name) {
			refusal.refuse(field, "a job identifier of letters, digits and hyphens beginning with a letter", quote(name))
		}
		checkBound(&refusal, field+".timeout", job.Timeout, shorterLimit(limit{spec.Timeout, "workflow timeout"}, ceiling))
	}
	seenStep := make(map[string]bool, len(spec.Steps))
	for index, step := range spec.Steps {
		where := fmt.Sprintf("steps[%d]", index)
		if step.Name != "" {
			where = "steps." + step.Name
		}
		switch {
		case !isIdentifier(step.Name):
			refusal.refuse(where+".name", "an identifier of letters, digits and hyphens beginning with a letter", quote(step.Name))
		case seenStep[step.Name]:
			refusal.refuse(where+".name", "a unique step name within the workflow", quote(step.Name))
		}
		seenStep[step.Name] = true

		stepLimit := firstLimit(limit{spec.Timeout, "workflow timeout"}, project)
		checkBound(&refusal, where+".timeout", step.Timeout, stepLimit)

		seenJob := make(map[string]bool, len(step.Jobs))
		outputs := 0
		for jobAt, job := range step.jobs() {
			jobWhere := fmt.Sprintf("%s.jobs[%d]", where, jobAt)
			if step.Prepare != nil && jobAt == len(step.Jobs) {
				jobWhere = where + ".before"
			} else if step.WrapUpJob != nil && jobAt >= len(step.Jobs) {
				jobWhere = where + ".after"
			} else if job.Name != "" {
				jobWhere = where + ".jobs." + job.Name
			}
			switch {
			case !isIdentifier(job.Name):
				refusal.refuse(jobWhere+".name", "an identifier of letters, digits and hyphens beginning with a letter", quote(job.Name))
			case seenJob[job.Name]:
				refusal.refuse(jobWhere+".name", "a unique job name within the step", quote(job.Name))
			}
			if spec.Jobs != nil {
				if _, exists := spec.Jobs[job.Name]; !exists {
					refusal.refuse(jobWhere, "a job declared in this workflow", quote(job.Name))
				}
			}
			seenJob[job.Name] = true
			if job.SetsOutput {
				outputs++
			}
			jobLimit := firstLimit(limit{step.Timeout, "step timeout"}, stepLimit)
			checkBound(&refusal, jobWhere+".timeout", job.Timeout, shorterLimit(jobLimit, ceiling))
		}
		if outputs > 1 {
			// Multiple output jobs would make transition selection ambiguous.
			// The wrap-up job participates in the same uniqueness check.
			refusal.refuse(where+".jobs", "at most one job setting the step output", fmt.Sprint(outputs))
		}

		seenAction := make(map[string]bool, len(step.Transitions))
		for transitionAt, transition := range step.Transitions {
			transitionWhere := fmt.Sprintf("%s.transitions[%d]", where, transitionAt)
			if !isIdentifier(transition.On) {
				refusal.refuse(transitionWhere+".on", "an identifier of letters, digits and hyphens beginning with a letter", quote(transition.On))
			}
			if seenAction[transition.On] {
				refusal.refuse(transitionWhere+".on", "at most one transition for action "+quote(transition.On), "a duplicate")
			}
			seenAction[transition.On] = true
			if transition.LoopLimit < 0 {
				// Zero permits the initial traversal but no repetitions.
				refusal.refuse(transitionWhere+".loop-limit", "a nonnegative repetition limit", fmt.Sprint(transition.LoopLimit))
			}
			if err := checkDestination(ctx, &refusal, transitionWhere, id, spec, transition, lookup); err != nil {
				return err
			}
			if !transition.End {
				checkEmits(&refusal, transitionWhere, id, transition)
			}
			if !transition.End && transition.Continue && (transition.Workflow == "" || transition.Workflow == id) {
				refusal.refuse(transitionWhere+".continue", "a transition to another workflow", "a local transition")
			}
		}
	}
	return refusal.err()
}

// checkDestination validates local targets against the supplied definition,
// allowing validation before it is stored. Other targets use stored workflows.
func checkDestination[J any](ctx context.Context, refusal *Refusal, where, id string, spec Spec[J], transition Transition, lookup func(context.Context, string) (Workflow[J], error)) error {
	if transition.End {
		if transition.Step != "" || transition.Workflow != "" {
			refusal.refuse(where+".end", "end without a destination step or workflow", "end with a destination")
		}
		if transition.Continue {
			refusal.refuse(where+".continue", "no continuation for an end transition", "true")
		}
		if transition.Emits != "" {
			refusal.refuse(where+".emits", "no event for an end transition", quote(transition.Emits))
		}
		if transition.LoopLimit > 0 {
			refusal.refuse(where+".loop-limit", "no repetition limit for an end transition", fmt.Sprint(transition.LoopLimit))
		}
		return nil
	}
	if transition.Workflow == "" && transition.Step == "" {
		// A transition must name a destination.
		refusal.refuse(where, "a destination step, workflow or end: true", "none")
		return nil
	}
	if transition.Workflow == "" || transition.Workflow == id {
		if transition.Step == "" {
			// Local transitions require a step. Only a handover to another
			// workflow may omit it to select that workflow's first step.
			refusal.refuse(where+".step", "a destination step in this workflow", "none")
			return nil
		}
		if _, exists := spec.step(transition.Step); !exists {
			refusal.refuse(where+".step", "a step this workflow declares", quote(transition.Step))
		}
		return nil
	}
	destination, err := lookup(ctx, transition.Workflow)
	if errors.Is(err, ErrNoWorkflow) {
		refusal.refuse(where+".workflow", "a workflow that is declared", quote(transition.Workflow))
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading transition destination workflow %s: %w", transition.Workflow, err)
	}
	if transition.Step != "" {
		if _, exists := destination.Spec.step(transition.Step); !exists {
			refusal.refuse(where+".step", "a step the workflow "+quote(transition.Workflow)+" declares", quote(transition.Step))
		}
	}
	return nil
}

// checkEmits validates emitted events for both programmatic and file-based
// definitions; configuration parsing alone cannot enforce this contract.
func checkEmits(refusal *Refusal, where, id string, transition Transition) {
	if transition.Emits == "" {
		return
	}
	if transition.Workflow == "" || transition.Workflow == id {
		// Local transitions create no run to receive an event.
		refusal.refuse(where+".emits", "no event for a local transition, which creates no destination run", quote(transition.Emits))
		return
	}
	if !isIdentifier(transition.Emits) {
		// Emitted names follow project identifier syntax, not external IDs.
		refusal.refuse(where+".emits", "an identifier of letters, digits and hyphens beginning with a letter", quote(transition.Emits))
	}
}

// checkRetry validates attempt counts and backoff limits.
func checkRetry(refusal *Refusal, where string, retry RetryPolicy) {
	if retry.Attempts < 1 {
		refusal.refuse(where+".attempts", "at least one attempt", fmt.Sprint(retry.Attempts))
	}
	if retry.Delay < 0 {
		refusal.refuse(where+".delay", "a nonnegative delay", retry.Delay.String())
	}
	if retry.MaximumDelay != nil && *retry.MaximumDelay < 0 {
		refusal.refuse(where+".maximumDelay", "a nonnegative delay", retry.MaximumDelay.String())
	}
	if retry.MaximumDelay == nil && retry.Delay.AsDuration() > defaultMaximumDelay {
		// Reject a delay the implicit maximum would silently truncate.
		refusal.refuse(where+".delay", fmt.Sprintf("a delay of at most %s when maximumDelay is unset", Duration(defaultMaximumDelay)), retry.Delay.String())
	}
}

// limit pairs a duration with the source description used in validation errors,
// for example "at most 2h0m0s (project run limit)".
type limit struct {
	length Duration
	source string
}

// checkBound validates a timeout against its enclosing limit. Zero leaves the
// timeout unset and is always valid.
func checkBound(refusal *Refusal, where string, timeout Duration, enclosing limit) {
	if timeout < 0 {
		refusal.refuse(where, "a nonnegative timeout", timeout.String())
		return
	}
	if enclosing.length <= 0 || timeout <= enclosing.length {
		return
	}
	refusal.refuse(where, fmt.Sprintf("at most %s (%s)", enclosing.length, enclosing.source), timeout.String())
}

// firstLimit returns the first positive limit, or an unset limit if none exists.
func firstLimit(limits ...limit) limit {
	for _, candidate := range limits {
		if candidate.length > 0 {
			return candidate
		}
	}
	return limit{}
}

// shorterLimit returns the shorter positive limit, treating zero as unbounded.
func shorterLimit(first, second limit) limit {
	switch {
	case second.length <= 0:
		return first
	case first.length <= 0 || second.length < first.length:
		return second
	default:
		return first
	}
}

// quote formats a value for validation errors, spelling out an empty value.
func quote(value string) string {
	if value == "" {
		return "nothing"
	}
	return fmt.Sprintf("%q", value)
}

// Check validates attempt counts and backoff limits.
func (p RetryPolicy) Check() error {
	refusal := Refusal{}
	checkRetry(&refusal, "technicalRetry", p)
	if len(refusal.Faults) > 0 {
		return &refusal
	}
	return nil
}
