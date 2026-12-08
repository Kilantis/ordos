package workflow

import (
	"context"
	"testing"
	"time"
)

func (m *memory) GetRunConfig(_ context.Context, id string) (Config, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.runConfigs[id]
	return cfg, ok, nil
}
func (m *memory) GetJobRunConfig(_ context.Context, id string) (Config, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.jobConfigs[id]
	return cfg, ok, nil
}

func TestConfigure_PreservesStartedBudgetsAndChangesCapacity(t *testing.T) {
	old := Config{MaxConcurrentJobs: 1, StopGracePeriod: Duration(time.Minute), Limits: Limits{Job: Duration(time.Minute), Run: Duration(2 * time.Minute)}}
	f := newProject(old)
	f.declare(t, "build", oneStep("compile", "one"))
	first := f.start(t, "build", "first")
	f.round(t)
	firstJob := f.attempt(t, first.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), firstJob.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	second := f.start(t, "build", "second")
	f.engine.Configure(Config{MaxConcurrentJobs: 2, Limits: Limits{Job: Duration(time.Second), Run: Duration(2 * time.Second)}})
	f.round(t)
	secondJob := f.attempt(t, second.ID, "one")
	if secondJob.Status.State != JobRunCreating {
		t.Fatalf("capacity did not change: %+v", secondJob.Status)
	}
	if err := f.engine.SetJobRunState(t.Context(), secondJob.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(3 * time.Second)
	f.round(t)
	if got := f.attempt(t, first.ID, "one"); got.Status.State != JobRunRunning {
		t.Fatalf("old job got new timeout: %+v", got.Status)
	}
	if got := f.attempt(t, second.ID, "one"); got.Status.State != JobRunFailed || got.Status.Result.Failure.Kind != FailureTimeout {
		t.Fatalf("new job escaped new timeout: %+v", got.Status)
	}
	cfg, err := f.engine.JobRunConfig(t.Context(), firstJob.ID)
	if err != nil || cfg != old {
		t.Fatalf("old snapshot = %+v %v", cfg, err)
	}
}
