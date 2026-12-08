package selftest_test

import (
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/selftest"
	"slices"
	"strings"
)

var checked = time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)

// A settled report passes only when every stage was reached and succeeded, so
// a check that stopped early cannot be read as an installation that works.
func TestReport_SettleRequiresEveryStage(t *testing.T) {
	report := selftest.NewReport("check", selftest.DefaultImage, checked)
	for _, name := range selftest.Stages() {
		report.Set(name, selftest.Succeeded, "")
	}
	report.Settle(checked.Add(time.Minute))
	if report.State != selftest.Passed {
		t.Fatalf("state with every stage succeeded = %s, want passed", report.State)
	}

	partial := selftest.NewReport("check", selftest.DefaultImage, checked)
	partial.Set(selftest.StageDatabase, selftest.Succeeded, "")
	partial.Settle(checked.Add(time.Minute))
	if partial.State != selftest.Failed {
		t.Errorf("state with unreached stages = %s, want failed", partial.State)
	}
	for _, stage := range partial.Stages[1:] {
		if stage.State != selftest.Skipped {
			t.Errorf("stage %s = %s, want unreached", stage.Name, stage.State)
		}
	}
}

// A broken stage fails the report and keeps its diagnostic, which is what an
// operator reads to know which link to repair.
func TestReport_SettleKeepsTheBrokenStage(t *testing.T) {
	report := selftest.NewReport("check", selftest.DefaultImage, checked)
	for _, name := range selftest.Stages() {
		report.Set(name, selftest.Succeeded, "")
	}
	report.Set(selftest.StageWorker, selftest.StageFailed, "the worker never reached the server")
	report.Settle(checked.Add(time.Minute))
	if report.State != selftest.Failed {
		t.Fatalf("state with a broken stage = %s, want failed", report.State)
	}
	stage, found := report.Stage(selftest.StageWorker)
	if !found || stage.Detail == "" {
		t.Errorf("broken stage = %+v, want a retained diagnostic", stage)
	}
}

// The check proves that two containers exchange a persisted object.
func TestDefinition_MovesAnArtifactBetweenTwoSteps(t *testing.T) {
	definition := selftest.Definition("")
	if len(definition.Steps) != 2 {
		t.Fatalf("steps = %d, want a probe and a verify step", len(definition.Steps))
	}
	probe := definition.Steps[0].Jobs[0].Spec
	if probe.Image != selftest.DefaultImage {
		t.Errorf("image without a configured one = %q, want %s", probe.Image, selftest.DefaultImage)
	}

	if !slices.Equal(probe.Access.ObjectsRead(), []objects.Scope{objects.Project}) || !slices.Equal(probe.Access.ObjectsWrite(false), []objects.Scope{objects.Run}) {
		t.Fatalf("probe permissions = %+v", probe.Access)
	}
	verify := definition.Steps[1].Jobs[0].Spec
	if !slices.Equal(verify.Access.ObjectsRead(), []objects.Scope{objects.Run}) || len(verify.Access.ObjectsWrite(false)) != 0 {
		t.Fatalf("verify permissions = %+v", verify.Access)
	}
	if !strings.Contains(*probe.Commands[0].Run, "ordosw objects put published/probe.txt run/selftest/probe.txt") || !strings.Contains(*verify.Commands[0].Run, "ordosw objects get run/selftest/probe.txt") {
		t.Fatal("check must publish and retrieve the same stored object")
	}
}

// The configured image reaches both containers: an ordos project with a private
// mirror must be checkable with its own image.
func TestDefinition_UsesTheConfiguredImage(t *testing.T) {
	definition := selftest.Definition("registry.example/tools/busybox:1")
	for _, step := range definition.Steps {
		if image := step.Jobs[0].Spec.Image; image != "registry.example/tools/busybox:1" {
			t.Errorf("step %s image = %q, want the configured image", step.Name, image)
		}
	}
}

// Every command must be valid for publication.
func TestDefinition_DeclaresValidJobs(t *testing.T) {
	for _, step := range selftest.Definition("").Steps {
		for _, job := range step.Jobs {
			for _, command := range job.Spec.Commands {
				if err := command.Check(); err != nil {
					t.Errorf("step %s command %q: %v", step.Name, *command.Run, err)
				}
			}
		}
	}
}

// The check uses /tmp to support non-root users.
func TestDefinition_RunsInAWritableWorkdir(t *testing.T) {
	for _, step := range selftest.Definition("").Steps {
		for _, job := range step.Jobs {
			if job.Spec.Workdir != "/tmp" {
				t.Errorf("job %s workdir = %q, want /tmp", job.Name, job.Spec.Workdir)
			}
		}
	}
}
