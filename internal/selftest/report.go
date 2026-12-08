package selftest

import "time"

// State is the outcome of one check.
type State string

const (
	// Running means the check is still in progress. Only one check runs at a time.
	Running State = "running"
	// Passed means every stage was reached and succeeded.
	Passed State = "passed"
	// Failed means a stage failed or the check ran out of time.
	Failed State = "failed"
	// Interrupted means a server restart left the check without a watcher.
	// Its run is removed on the next startup, but its stages are incomplete.
	Interrupted State = "interrupted"
)

// Terminal reports whether the check has finished.
func (s State) Terminal() bool { return s != Running }

// StageState is one stage's verdict.
type StageState string

const (
	// Pending means the stage has not been reached yet.
	Pending StageState = "pending"
	// Succeeded means the stage was observed to work.
	Succeeded StageState = "succeeded"
	// StageFailed means the stage failed. Detail contains the diagnostic.
	StageFailed StageState = "failed"
	// Skipped means an earlier failure stopped the check before this stage.
	Skipped StageState = "skipped"
)

// Stage names, in the order a check reaches them. The first three repeat the
// server's own component probes so a check answers even when no container can
// start; the rest can only be established by a job that actually ran.
const (
	StageDatabase = "database"
	StageStorage  = "storage"
	StageRuntime  = "runtime"
	// StageContainer means the runtime created and started the probe container.
	StageContainer = "container"
	// StageWorker means the container downloaded the worker and the worker
	// reached the server's API. This is what proves a job can call ordos back.
	StageWorker = "worker"
	// StageProbeJob means the probe job read the published check file,
	// accepted its content and published its own artifact.
	StageProbeJob = "probe-job"
	// StageVerifyJob means a second container read that artifact back from
	// storage and accepted the content the first one published.
	StageVerifyJob = "verify-job"
	// StageLogs means the workers' output reached the server and is readable.
	StageLogs = "logs"
	// StageLogArchive means the run's logs were archived to storage after it ended.
	StageLogArchive = "log-archive"
)

// Stage is one link of the chain and what became of it.
type Stage struct {
	Name  string
	State StageState
	// Detail explains a verdict. It is masked of job values and bounded, and is
	// meant to be read by an operator rather than parsed.
	Detail string
}

// Report is the result of one check. It outlives the run it observed: the run,
// its attempts, logs and artifacts are removed once the stages are settled.
type Report struct {
	ID    string
	State State
	// Image is the image the check ran, after applying the configured default.
	Image string
	// RunID identifies the run while it exists. It is retained for reference
	// even though the run itself is removed.
	RunID     string
	StartedAt time.Time
	EndedAt   time.Time
	Stages    []Stage
	// Removed reports whether every trace of the run could be deleted.
	Removed bool
	// RemovalDetail names what could not be removed, empty when nothing remains.
	RemovalDetail string
}

// Stages returns the ordered stage names of a check.
func Stages() []string {
	return []string{StageDatabase, StageStorage, StageRuntime, StageContainer,
		StageWorker, StageProbeJob, StageVerifyJob, StageLogs, StageLogArchive}
}

// NewReport returns a running report with every stage pending.
func NewReport(id, image string, at time.Time) Report {
	report := Report{ID: id, State: Running, Image: image, StartedAt: at}
	for _, name := range Stages() {
		report.Stages = append(report.Stages, Stage{Name: name, State: Pending})
	}
	return report
}

// Set records a stage's verdict, leaving unknown names untouched.
func (r *Report) Set(name string, state StageState, detail string) {
	for index := range r.Stages {
		if r.Stages[index].Name == name {
			r.Stages[index].State = state
			r.Stages[index].Detail = detail
			return
		}
	}
}

// Stage returns a stage by name.
func (r Report) Stage(name string) (Stage, bool) {
	for _, stage := range r.Stages {
		if stage.Name == name {
			return stage, true
		}
	}
	return Stage{}, false
}

// Broken returns the first failed stage.
func (r Report) Broken() (Stage, bool) {
	for _, stage := range r.Stages {
		if stage.State == StageFailed {
			return stage, true
		}
	}
	return Stage{}, false
}

// Settle marks pending stages skipped and computes the final result.
func (r *Report) Settle(at time.Time) {
	failed := false
	for index := range r.Stages {
		switch r.Stages[index].State {
		case StageFailed:
			failed = true
		case Pending:
			r.Stages[index].State = Skipped
		}
	}
	r.EndedAt = at
	if failed {
		r.State = Failed
		return
	}
	for _, stage := range r.Stages {
		if stage.State != Succeeded {
			r.State = Failed
			return
		}
	}
	r.State = Passed
}
