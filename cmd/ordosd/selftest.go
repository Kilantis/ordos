package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/selftest"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// checker runs one installation check at a time and keeps its latest report.
type checker struct {
	server  *server
	reports *selfteststore.Store
	// archiveMu serializes archive publication with removal of check runs.
	archiveMu sync.Mutex
}

// checkPoll is the interval between run observations.
const checkPoll = time.Second

// checkDeadline bounds a whole check, including image pull and log archival.
// It is longer than the reserved workflow's own timeout so a run that the
// engine ends on time is still observed and reported, rather than abandoned.
const checkDeadline = 15 * time.Minute

// Start accepts one check. Latest reports its progress and final result.
func (c *checker) Start(ctx context.Context) (selftest.Report, error) {
	image := strings.TrimSpace(c.server.operational().SelftestImage)
	if image == "" {
		image = selftest.DefaultImage
	}
	report := selftest.NewReport(newCheckID(), image, time.Now().UTC())
	if err := c.reports.Begin(ctx, report); err != nil {
		return selftest.Report{}, err
	}
	// Once accepted, the check belongs to the server, even if the caller leaves.
	ctx = c.server.launcher.lifetime
	// Component probes answer even when no container can start, so a broken
	// database or storage is named directly instead of as a job failure.
	if !c.probeComponents(ctx, &report) {
		return c.settleNow(ctx, report)
	}
	if err := c.startRun(ctx, &report); err != nil {
		// A check that cannot be queued must still settle its report: a report
		// left running would block every later check until a restart. The cause
		// may name backends, so it is logged privately.
		c.server.log.Error("starting an installation check failed", "check", report.ID, "reason", err)
		report.Set(selftest.StageContainer, selftest.StageFailed, "the check could not be queued; see the server log")
		return c.settleNow(ctx, report)
	}
	if report.State.Terminal() {
		return c.settleNow(ctx, report)
	}
	if err := c.reports.Save(ctx, report); err != nil {
		c.server.log.Error("saving the started check failed", "check", report.ID, "reason", err)
	}
	// The watch outlives this request: the caller reads the report to follow it.
	go c.watch(c.server.launcher.lifetime, report)
	c.server.wake()
	return report, nil
}

// settleNow ends a check that never reached a run, so no removal is needed.
func (c *checker) settleNow(ctx context.Context, report selftest.Report) (selftest.Report, error) {
	if !report.State.Terminal() {
		report.Settle(time.Now().UTC())
	}
	report.Removed = true
	return report, c.reports.Save(ctx, report)
}

// Latest returns the most recent report, or selfteststore.ErrNoReport.
func (c *checker) Latest(ctx context.Context) (selftest.Report, error) { return c.reports.Get(ctx) }

// Recover interrupts a check left by the previous process and cleans up its run.
func (c *checker) Recover(ctx context.Context) error {
	report, err := c.reports.Interrupt(ctx, time.Now().UTC())
	if errors.Is(err, selfteststore.ErrNoReport) {
		return nil
	}
	if err != nil {
		return err
	}
	c.server.log.Warn("an installation check was interrupted by a restart", "check", report.ID, "run", report.RunID)
	if report.RunID == "" {
		return nil
	}
	// Its attempts may still hold a container. Cancelling ends the run, but not
	// before the runtime confirms; removal waits for that in the background so
	// startup is not delayed by a container that is still stopping.
	if err := c.server.engine.CancelRun(ctx, report.RunID); err != nil && !errors.Is(err, workflow.ErrNoRun) {
		c.server.log.Warn("cancelling an interrupted check run failed", "run", report.RunID, "reason", err)
	}
	go c.removeWhenEnded(c.server.launcher.lifetime, report)
	return nil
}

// sweepReservedRuns retries cleanup of finished runs left by a stopped server.
func (c *checker) sweepReservedRuns(ctx context.Context) {
	query := workflow.RunQuery{
		WorkflowID: selftest.WorkflowID, States: workflow.TerminalRunStates(), Limit: maxPage,
	}
	for {
		page, err := c.server.engine.ListRuns(ctx, query)
		if err != nil {
			c.server.log.Warn("listing leftover check runs failed", "reason", err)
			return
		}
		for _, run := range page.Items {
			leftover := selftest.Report{ID: "sweep", RunID: run.ID}
			c.remove(ctx, &leftover)
			if !leftover.Removed {
				c.server.log.Warn("a leftover check run could not be removed", "run", run.ID, "detail", leftover.RemovalDetail)
			}
		}
		if page.Next == "" {
			return
		}
		query.Cursor = page.Next
	}
}

// removeWhenEnded waits for a run to reach a terminal state before removing it.
// Cancellation is not immediate: the runtime confirms a container has stopped
// before the engine settles its attempt, and an unfinished run cannot be deleted.
func (c *checker) removeWhenEnded(ctx context.Context, report selftest.Report) {
	deadline := time.Now().Add(checkDeadline)
	ticker := time.NewTicker(checkPoll)
	defer ticker.Stop()
	for {
		run, err := c.server.engine.GetRun(ctx, report.RunID)
		if err != nil || run.Status.State.IsTerminal() || !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
	c.remove(ctx, &report)
	if err := c.reports.Save(ctx, report); err != nil {
		c.server.log.Error("saving an installation check report failed", "check", report.ID, "reason", err)
	}
}

// probeComponents records the server's own component probes and reports whether
// all of them answered.
func (c *checker) probeComponents(ctx context.Context, report *selftest.Report) bool {
	probes := []struct {
		stage string
		name  string
	}{
		{selftest.StageDatabase, "db"},
		{selftest.StageStorage, "storage"},
		{selftest.StageRuntime, c.server.settings.Driver.Name},
	}
	components := (&healthPort{server: c.server}).Components(ctx)
	healthy := true
	for _, probe := range probes {
		up := false
		for _, component := range components {
			if component.Name == probe.name {
				up = component.Up
			}
		}
		if up {
			report.Set(probe.stage, selftest.Succeeded, "")
			continue
		}
		// Probe diagnostics can name backends and credentials, so they are
		// logged privately and the report names the component only.
		report.Set(probe.stage, selftest.StageFailed, "the "+probe.name+" component did not answer; see the server log")
		healthy = false
	}
	return healthy
}

// startRun publishes the configured image and queues the check workflow.
func (c *checker) startRun(ctx context.Context, report *selftest.Report) error {
	if err := c.publishProbe(ctx); err != nil {
		return err
	}
	if err := c.server.workflows.PutReservedWorkflow(ctx, selftest.WorkflowID, selftest.Definition(report.Image)); err != nil {
		var refusal *workflow.Refusal
		if errors.As(err, &refusal) {
			report.Set(selftest.StageContainer, selftest.StageFailed, "the check workflow was refused: "+shorten(refusal.Error()))
			report.Settle(time.Now().UTC())
			return nil
		}
		return err
	}
	definition, err := c.server.engine.GetWorkflow(ctx, selftest.WorkflowID)
	if err != nil {
		return err
	}
	if definition.Status.Paused {
		report.Set(selftest.StageContainer, selftest.StageFailed,
			"the workflow "+selftest.WorkflowID+" is paused; resume it with: ordos workflow resume "+selftest.WorkflowID)
		report.Settle(time.Now().UTC())
		return nil
	}
	run, err := c.server.engine.CreateRun(ctx, workflow.RunRequest{
		WorkflowID: selftest.WorkflowID,
		// Each check has its own element, so two checks never serialize on
		// one concurrency key and no check shares element-scoped objects.
		Element: workflow.Element{Type: selftest.ElementType, ID: report.ID},
	})
	if err != nil {
		return err
	}
	report.RunID = run.ID
	return nil
}

// publishProbe writes the file the probe job reads into the project
// collection, where the check run reads it as an ordinary object. It is
// installation state rather than a trace of one run: writing it again before
// each check means an operator who edited or removed it does not fail the
// next one, and removing a finished run leaves it in place for the next.
func (c *checker) publishProbe(ctx context.Context) error {
	content := []byte(selftest.ProbeContent)
	_, err := c.server.objects.Put(ctx,
		objects.Address{Namespace: "project", Key: selftest.ProbeKey},
		objects.Object{Kind: objects.File, Mode: 0o644},
		bytes.NewReader(content), int64(len(content)), objects.Condition{Force: true})
	return err
}

// newCheckID identifies one check. It doubles as the run's element identifier,
// so it uses the element alphabet: lowercase letters, digits and hyphens.
func newCheckID() string { return strings.ToLower(rand.Text()) }

// watch publishes progress, then removes the run and saves the final result.
func (c *checker) watch(ctx context.Context, report selftest.Report) {
	deadline := report.StartedAt.Add(checkDeadline)
	ticker := time.NewTicker(checkPoll)
	defer ticker.Stop()
	var savedStages []selftest.Stage
	for {
		settled, err := c.observe(ctx, &report)
		if err != nil {
			// One failed observation must not abandon the check: the run is
			// still progressing and the next round can read it again.
			c.server.log.Warn("observing an installation check failed", "check", report.ID, "reason", err)
		}
		if !slices.Equal(savedStages, report.Stages) {
			if err := c.reports.Save(ctx, report); err != nil {
				c.server.log.Warn("saving check progress failed", "check", report.ID, "reason", err)
			} else {
				savedStages = slices.Clone(report.Stages)
			}
		}
		if settled {
			break
		}
		if !time.Now().Before(deadline) {
			c.expire(ctx, &report)
			break
		}
		select {
		case <-ctx.Done():
			// The server is stopping. Recovery settles this report and removes
			// its run on the next startup.
			return
		case <-ticker.C:
		}
	}
	report.Settle(time.Now().UTC())
	// The report is stored once the removal has been attempted: a settled report
	// means a finished check, so a reader never sees a verdict beside a cleanup
	// that is still under way. An expired check was just cancelled and may still
	// be stopping, which removal waits for.
	c.removeWhenEnded(ctx, report)
}

// observe updates the report from current engine and execution state, and
// reports whether every stage has settled.
func (c *checker) observe(ctx context.Context, report *selftest.Report) (bool, error) {
	run, err := c.server.engine.GetRun(ctx, report.RunID)
	if err != nil {
		return false, err
	}
	attempts, err := c.attempts(ctx, report.RunID)
	if err != nil {
		return false, err
	}
	if err := c.readAttempts(ctx, report, attempts); err != nil {
		return false, err
	}
	if !run.Status.State.IsTerminal() {
		return false, nil
	}
	if _, broken := report.Broken(); broken {
		// The stage that broke explains the check. A container that never
		// called back produces no logs either; judging them would report a
		// consequence as a second failure and hide the cause.
		return true, nil
	}
	// Logs and their archive can only be judged once every attempt has stopped
	// producing: archival waits for the run to end and its logs to close.
	if err := c.readLogs(ctx, report, attempts); err != nil {
		return false, err
	}
	if run.Status.State != workflow.RunSucceeded {
		// A failed run explains itself through the stage that broke. Waiting
		// for an archive that may never come would only delay the report.
		return true, nil
	}
	archived, _ := report.Stage(selftest.StageLogArchive)
	return archived.State != selftest.Pending, nil
}

// attempts returns the run's attempts in creation order.
func (c *checker) attempts(ctx context.Context, runID string) ([]workflow.JobRun[definitions.Job], error) {
	var all []workflow.JobRun[definitions.Job]
	cursor := ""
	for {
		page, err := c.server.engine.ListJobRuns(ctx, workflow.JobRunQuery{RunID: runID, Limit: maxPage, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.Next == "" {
			return all, nil
		}
		cursor = page.Next
	}
}

// readAttempts derives the container, worker and job stages from the attempts
// of each step. A check runs one attempt per job, so the last attempt of a step
// is its result.
func (c *checker) readAttempts(ctx context.Context, report *selftest.Report, attempts []workflow.JobRun[definitions.Job]) error {
	steps := map[string]workflow.JobRun[definitions.Job]{}
	for _, attempt := range attempts {
		steps[attempt.Spec.StepName] = attempt
	}
	probe, started := steps[selftest.ProbeStep]
	if !started {
		return nil
	}
	progress, err := c.server.executions.Log(probe.ID).Progress(ctx)
	if err != nil {
		return err
	}
	switch {
	case probe.Status.Result.Failure.Kind == workflow.FailureCreate || probe.Status.Result.Failure.Kind == workflow.FailureConfiguration:
		report.Set(selftest.StageContainer, selftest.StageFailed, "the runtime could not start the container: "+shorten(probe.Status.Result.Detail))
		return nil
	case probe.Status.State == workflow.JobRunQueued || probe.Status.State == workflow.JobRunCreating:
		return nil
	}
	report.Set(selftest.StageContainer, selftest.Succeeded, "")
	switch {
	case !progress.FirstContactAt.IsZero():
		report.Set(selftest.StageWorker, selftest.Succeeded, "")
	case probe.Status.State.IsTerminal():
		report.Set(selftest.StageWorker, selftest.StageFailed,
			"the container started but the worker never reached the server: "+attemptDiagnostic(probe))
		return nil
	default:
		return nil
	}
	if !c.readJobStage(report, selftest.StageProbeJob, probe) {
		return nil
	}
	if verify, reached := steps[selftest.VerifyStep]; reached {
		c.readJobStage(report, selftest.StageVerifyJob, verify)
	}
	return nil
}

// readJobStage records one job's verdict and reports whether it succeeded.
func (c *checker) readJobStage(report *selftest.Report, stage string, attempt workflow.JobRun[definitions.Job]) bool {
	switch {
	case attempt.Status.State == workflow.JobRunSucceeded:
		report.Set(stage, selftest.Succeeded, "")
		return true
	case attempt.Status.State.IsTerminal():
		report.Set(stage, selftest.StageFailed, attemptDiagnostic(attempt))
	}
	return false
}

// readLogs records whether each attempt's output is readable and archived.
func (c *checker) readLogs(ctx context.Context, report *selftest.Report, attempts []workflow.JobRun[definitions.Job]) error {
	if len(attempts) == 0 {
		return nil
	}
	archived := true
	for _, attempt := range attempts {
		page, err := c.server.records(ctx, attempt, api.LogQuery{Limit: 1})
		if err != nil {
			return err
		}
		if len(page.Records) == 0 {
			report.Set(selftest.StageLogs, selftest.StageFailed, "the attempt "+attempt.ID+" produced no readable log records")
			return nil
		}
		if !page.Archived {
			archived = false
		}
	}
	report.Set(selftest.StageLogs, selftest.Succeeded, "")
	if archived {
		report.Set(selftest.StageLogArchive, selftest.Succeeded, "")
	}
	return nil
}

// expire ends a check that ran out of time, naming the stage it was waiting on
// and cancelling the run so its containers stop.
func (c *checker) expire(ctx context.Context, report *selftest.Report) {
	for _, stage := range report.Stages {
		if stage.State == selftest.Pending {
			report.Set(stage.Name, selftest.StageFailed,
				"the check ran out of time after "+checkDeadline.String()+" waiting for this stage")
			break
		}
	}
	run, err := c.server.engine.GetRun(ctx, report.RunID)
	if err != nil || run.Status.State.IsTerminal() {
		return
	}
	if err := c.server.engine.CancelRun(ctx, report.RunID); err != nil && !errors.Is(err, workflow.ErrNoRun) {
		c.server.log.Warn("cancelling an expired check run failed", "run", report.RunID, "reason", err)
	}
}

// attemptDiagnostic renders an attempt's failure for an operator. Details are
// already masked of job values where the launcher and worker produced them.
func attemptDiagnostic(attempt workflow.JobRun[definitions.Job]) string {
	detail := shorten(attempt.Status.Result.Detail)
	kind := attempt.Status.Result.Failure.Kind
	switch {
	case detail != "" && kind != workflow.FailureNone:
		return string(kind) + ": " + detail
	case detail != "":
		return detail
	case kind != workflow.FailureNone:
		return string(kind)
	default:
		return string(attempt.Status.State)
	}
}

// remove deletes stored objects, execution state and the reserved run, in that
// order. Read attempt IDs first: deleting the run removes their index.
// Ordinary and unfinished runs are refused before any data is deleted.
func (c *checker) remove(ctx context.Context, report *selftest.Report) {
	c.archiveMu.Lock()
	defer c.archiveMu.Unlock()
	if report.RunID == "" {
		report.Removed = true
		return
	}
	run, err := c.server.engine.GetRun(ctx, report.RunID)
	if errors.Is(err, workflow.ErrNoRun) {
		report.Removed = true
		report.RemovalDetail = ""
		return
	}
	if err != nil {
		c.failedRemoval(report, "reading run "+report.RunID, err)
		return
	}
	reserved, err := c.server.workflows.IsReservedRun(ctx, report.RunID)
	if err != nil {
		c.failedRemoval(report, "checking the workflow of run "+report.RunID, err)
		return
	}
	if !reserved || !run.Status.State.IsTerminal() {
		report.Removed = false
		report.RemovalDetail = "only finished runs of reserved workflows can be removed"
		return
	}
	attempts, err := c.attempts(ctx, report.RunID)
	if err != nil {
		c.failedRemoval(report, "reading the attempts of run "+report.RunID, err)
		return
	}
	executions := make([]string, 0, len(attempts))
	for _, attempt := range attempts {
		executions = append(executions, attempt.ID)
	}

	namespaces := []string{"run/" + report.RunID + "/storage", "run/" + report.RunID + "/assets"}
	for _, attempt := range attempts {
		namespaces = append(namespaces, "output/"+attempt.ID)
	}
	for _, namespace := range namespaces {
		if err := c.server.objects.RemoveNamespace(ctx, namespace); err != nil {
			c.failedRemoval(report, "removing stored objects", err)
			return
		}
	}
	left, err := logfiles.RemoveAttempts(ctx, c.server.launcher.files, executions)
	if err != nil {
		c.failedRemoval(report, "removing the stored objects of run "+report.RunID, err)
		return
	}
	if len(left) > 0 {
		// Keep the attempt IDs until every archive is gone so a later
		// cleanup can retry the exact keys that failed.
		report.Removed = false
		report.RemovalDetail = fmt.Sprintf("%d stored object(s) could not be deleted, starting with %s", len(left), left[0])
		c.server.log.Warn("an installation check left stored objects behind", "check", report.ID, "objects", left)
		return
	}
	if err := c.server.objects.ForgetActivity(ctx, report.RunID); err != nil {
		c.failedRemoval(report, "removing object activity of run "+report.RunID, err)
		return
	}
	if err := c.server.executions.DeleteRun(ctx, report.RunID, executions); err != nil {
		c.failedRemoval(report, "removing the execution state of run "+report.RunID, err)
		return
	}
	if err := c.server.vault.DeleteAttemptValues(ctx, executions); err != nil {
		c.failedRemoval(report, "removing the captured values of run "+report.RunID, err)
		return
	}
	if err := c.server.workflows.DeleteReservedRun(ctx, report.RunID); err != nil && !errors.Is(err, workflow.ErrNoRun) {
		// A run already removed, by a leftover sweep or a retry, is not a failure:
		// removal must be repeatable to be trustworthy.
		c.failedRemoval(report, "removing the run "+report.RunID, err)
		return
	}
	report.Removed = true
	report.RemovalDetail = ""
}

// failedRemoval records an incomplete removal without exposing backend
// addresses, which storage and database errors can contain.
func (c *checker) failedRemoval(report *selftest.Report, what string, err error) {
	c.server.log.Error("removing an installation check run failed", "check", report.ID, "step", what, "reason", err)
	report.Removed = false
	report.RemovalDetail = what + " failed; see the server log"
}

// Prepare publishes the check workflow and recovers an unfinished check.
// Publishing at startup reserves the workflow ID before operators can use it.
// If an operator already uses that ID, their definition is preserved.
// Publication errors are logged without blocking startup: the server must
// keep running even when its installation check is unavailable. A later check
// request reports the publication error.
func (c *checker) Prepare(ctx context.Context) error {
	image := strings.TrimSpace(c.server.operational().SelftestImage)
	if image == "" {
		image = selftest.DefaultImage
	}
	if err := c.server.workflows.PutReservedWorkflow(ctx, selftest.WorkflowID, selftest.Definition(image)); err != nil {
		c.server.log.Warn("the reserved check workflow could not be published",
			"workflow", selftest.WorkflowID, "reason", err)
	}
	if err := c.Recover(ctx); err != nil {
		return err
	}
	c.sweepReservedRuns(ctx)
	return nil
}
