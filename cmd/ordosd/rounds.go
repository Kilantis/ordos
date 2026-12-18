package main

import (
	"context"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
)

const (
	// schedulerBeat is the fallback interval for deadlines and retry delays.
	// New runs, completed attempts and resumed scheduling also wake the loop.
	// The minute interval trades deadline responsiveness for database polling.
	schedulerBeat = time.Minute
	// reconcileBeat is the model's interval for detecting missing containers,
	// stopping unexpected ones and restoring watches after a server restart.
	reconcileBeat = 30 * time.Second
)

// runLoops runs scheduling and reconciliation serially until ctx ends. Both run
// immediately at startup to recover work left by the previous server process.
// The returned channel closes after the loop exits.
func (s *server) runLoops(ctx context.Context) <-chan struct{} {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		cleanupCtx, stopCleanup := context.WithCancel(ctx)
		cleanupDone := s.runObjectCleanup(cleanupCtx)
		defer func() { stopCleanup(); <-cleanupDone }()
		archiveCtx, stopArchiver := context.WithCancel(ctx)
		archiveWake := make(chan struct{}, 1)
		archiveDone := s.runArchiver(archiveCtx, archiveWake)
		defer func() { stopArchiver(); <-archiveDone }()
		schedulesCtx, stopSchedules := context.WithCancel(ctx)
		schedulesDone := s.runSchedules(schedulesCtx)
		defer func() { stopSchedules(); <-schedulesDone }()
		wakeArchiver := func() {
			select {
			case archiveWake <- struct{}{}:
			default:
			}
		}
		scheduling := time.NewTicker(schedulerBeat)
		defer scheduling.Stop()
		reconciling := time.NewTicker(reconcileBeat)
		defer reconciling.Stop()
		s.reconcile(ctx)
		s.schedule(ctx)
		wakeArchiver()
		for {
			select {
			case <-ctx.Done():
				return
			case <-reconciling.C:
				s.reconcile(ctx)
			case <-scheduling.C:
				s.schedule(ctx)
			case <-s.rounds:
				s.schedule(ctx)
			}
			wakeArchiver()
		}
	}()
	return stopped
}

// wake requests a scheduler round without blocking. A pending request already
// ensures another round, so additional requests can be coalesced.
func (s *server) wake() {
	select {
	case s.rounds <- struct{}{}:
	default:
	}
}

// schedule logs background scheduling failures; there is no waiting API caller.
func (s *server) schedule(ctx context.Context) {
	s.deliverElementEvents(ctx)
	if err := s.engine.RunScheduler(ctx); err != nil {
		s.log.Error("scheduler round failed", "reason", err)
	}
}

// reconcile compares runtime containers with active attempts. Read the runtime
// first: a concurrently created container must not appear to be an orphan
// because the engine snapshot predates its creation.
//
// Existing containers regain watches; unexpected containers are stopped.
// Missing containers are recreated for creating attempts, or reported lost for
// starting and running attempts. Watches suppress duplicate recovery work.
func (s *server) reconcile(ctx context.Context) {
	runtimeCtx, cancel := context.WithTimeout(ctx, s.operational().CleanupTimeout.AsDuration())
	defer cancel()
	// Launch failures mark the runtime unavailable. Poll for recovery before
	// resuming launches; a failed health check must not settle active attempts.
	if s.launcher.down.Load() {
		if err := s.runner.CheckHealth(runtimeCtx); err != nil {
			s.log.Warn("runtime still unavailable; launches remain suspended", "reason", err)
			return
		}
		s.launcher.down.Store(false)
		s.log.Info("runtime recovered; resuming launches")
	}
	containers, err := s.runner.ListContainers(runtimeCtx)
	if err != nil {
		// An unavailable inventory is not evidence that containers disappeared.
		s.log.Error("listing runtime containers failed", "reason", err)
		return
	}
	expected, err := s.activeAttempts(ctx)
	if err != nil {
		s.log.Error("listing active attempts failed", "reason", err)
		return
	}
	changed := false
	present := make(map[string]bool, len(containers))
	for _, container := range containers {
		if container.ExecutionID == "" {
			// Ownership alone does not identify an attempt. Report the container
			// without guessing whether it is safe to stop.
			s.log.Warn("owned container has no attempt identifier", "container", container.Handle)
			continue
		}
		present[container.ExecutionID] = true
		attempt, ok := expected[container.ExecutionID]
		if !ok {
			s.stopUnexpectedContainer(runtimeCtx, container.ExecutionID, container.Handle)
			changed = true
			continue
		}
		if attempt.Status.State == workflow.JobRunCreating {
			// Creation may have stopped between creating and starting the
			// container. Start resumes it without restarting an exited job.
			if !s.launcher.hasWatch(attempt.ID) {
				if err := s.launcher.Start(ctx, attempt.ID, attempt.Spec); err != nil {
					s.log.Error("resuming attempt creation failed", "attempt", attempt.ID, "reason", err)
				}
			}
			continue
		}
		if s.launcher.registerWatch(attempt.ID) {
			go s.launcher.watch(attempt.ID, container.Handle)
		}
	}
	for _, attempt := range expected {
		if present[attempt.ID] || s.launcher.hasWatch(attempt.ID) {
			continue
		}
		if attempt.Status.State == workflow.JobRunCreating {
			// Creation may never have started or its response may have been
			// lost. Starting by attempt ID reuses an existing container.
			if err := s.launcher.Start(ctx, attempt.ID, attempt.Spec); err != nil {
				s.log.Error("relaunching creating attempt failed",
					"attempt", attempt.ID, "reason", err)
			}
			changed = true
			continue
		}
		if s.launcher.endOnRuntimeLoss(attempt.ID,
			"attempt container is missing from the runtime") {
			s.launcher.closeLog(attempt.ID)
		}
		changed = true
	}
	s.closeRecoveredLogs(ctx, present)
	if changed {
		s.wake()
	}
}

// stopUnexpectedContainer stops a container with minimum grace. No active attempt expects
// its result, so waiting for final output would retain unused runtime resources.
func (s *server) stopUnexpectedContainer(ctx context.Context, name string, handle runner.Handle) {
	s.log.Info("stopping unexpected container", "attempt", name)
	if err := s.runner.Stop(ctx, handle, 0); err != nil {
		s.log.Error("stopping unexpected container failed", "attempt", name, "reason", err)
		return
	}
	// Completion may have been committed before a previous process stopped
	// here. Resume archival after recovering its container cleanup.
	if attempt, err := s.engine.GetJobRun(ctx, name); err == nil && attempt.Status.State.IsTerminal() {
		s.launcher.closeLog(name)
	}
}

// activeAttempts indexes attempts that still own containers by execution ID.
// Queued attempts do not own containers yet.
func (s *server) activeAttempts(ctx context.Context) (map[string]workflow.JobRun[definitions.Job], error) {
	attempts := map[string]workflow.JobRun[definitions.Job]{}
	q := workflow.JobRunQuery{
		States: []workflow.JobRunState{workflow.JobRunCreating, workflow.JobRunStarting, workflow.JobRunRunning, workflow.JobRunInterrupting},
		Limit:  maxPage,
	}
	for {
		page, err := s.engine.ListJobRuns(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, attempt := range page.Items {
			attempts[attempt.ID] = attempt
		}
		if page.Next == "" {
			return attempts, nil
		}
		q.Cursor = page.Next
	}
}

// maxPage matches the engine's page-size limit. Callers follow cursors to read
// larger result sets instead of requesting an unbounded page.
const maxPage = 200
