package workflow

import "testing"

func TestTechnicalRetry_OnlyInfrastructureFailures(t *testing.T) {
	for _, test := range []struct {
		kind  FailureKind
		retry bool
	}{
		{FailureCreate, true}, {FailureStart, true}, {FailureWorkerLost, true}, {FailureRuntimeLost, true},
		{FailureConfiguration, false}, {FailureExited, false}, {FailureWorker, false}, {FailureTimeout, false}, {FailureNone, false}, {FailureKind("unknown"), false},
	} {
		t.Run(string(test.kind), func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1, TechnicalRetry: RetryPolicy{Attempts: 2}})
			f.declare(t, "build", oneStep("compile", "one"))
			run := f.start(t, "build", "one")
			f.round(t)
			f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: test.kind, ExitCode: 75}})
			attempts := f.attempts(t, run.ID, "one")
			if test.retry {
				if len(attempts) != 2 || attempts[1].Status.State != JobRunQueued {
					t.Fatalf("attempts: %+v", attempts)
				}
				f.round(t)
				f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: test.kind}})
			} else if len(attempts) != 1 {
				t.Fatalf("nontechnical failure retried: %+v", attempts)
			}
			if got := f.run(t, run.ID); got.Status.State != RunFailed {
				t.Fatalf("run state: %s", got.Status.State)
			}
		})
	}
}

func TestTechnicalRetry_UsesRunPolicy(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, TechnicalRetry: RetryPolicy{Attempts: 2}})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	f.retry(RetryPolicy{Attempts: 1})
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	if got := len(f.attempts(t, run.ID, "one")); got != 2 {
		t.Fatalf("active run changed policy: %d attempts", got)
	}
}
