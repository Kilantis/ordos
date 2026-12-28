package configuration_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestPatch_PreservesOmittedLimits(t *testing.T) {
	current := configuration.Defaults()
	var patch configuration.Patch
	if err := json.Unmarshal([]byte(`{"maxConcurrentJobs":8,"limits":{"job":"2m","run":"0s"}}`), &patch); err != nil {
		t.Fatal(err)
	}
	got, err := patch.Apply(current)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxConcurrentJobs != 8 || got.Limits.Job != workflow.Duration(2*time.Minute) || got.Limits.Creating != current.Limits.Creating || got.Limits.Starting != current.Limits.Starting || got.Limits.Run != 0 || got.MaxArtifactBytes() != 64<<20 {
		t.Fatalf("patch = %+v", got)
	}
}

func TestSettings_RejectInvalidValues(t *testing.T) {
	for _, change := range []func(*configuration.Settings){
		func(s *configuration.Settings) { s.MaxConcurrentJobs = 0 },
		func(s *configuration.Settings) { s.CleanupTimeout = workflow.Duration(time.Second) },
		func(s *configuration.Settings) { s.MaxRetryDelay = 0 },
		func(s *configuration.Settings) { s.LogFlushInterval = 0 },
		func(s *configuration.Settings) { s.LogFlushInterval = -1 },
		func(s *configuration.Settings) { s.StopGracePeriod = -1 },
		func(s *configuration.Settings) { s.Limits.Starting = -1 },
		func(s *configuration.Settings) { s.ArtifactMaxMiB = 0 },
		func(s *configuration.Settings) { s.LogMaxRunMiB = -1 },
		func(s *configuration.Settings) { s.ArtifactMaxMiB = math.MaxInt64 },
		func(s *configuration.Settings) { s.FileLabelsKiB = 0 },
		func(s *configuration.Settings) { s.FileLabelsKiB = math.MaxInt64 },
		func(s *configuration.Settings) { s.Compute.Maximum.CPU = "fast" },
		func(s *configuration.Settings) {
			s.Compute.Maximum.Memory = "1Gi"
			s.Compute.Defaults.Limits.Memory = "2Gi"
		},
	} {
		s := configuration.Defaults()
		change(&s)
		if err := s.Check(); !errors.Is(err, configuration.ErrInvalid) {
			t.Fatalf("settings %+v: %v", s, err)
		}
	}
}

func TestFileLabelsLimitPatch(t *testing.T) {
	current := configuration.Defaults()
	if current.MaxFileLabelsBytes() != 8<<10 {
		t.Fatalf("default label budget: %d", current.MaxFileLabelsBytes())
	}
	var patch configuration.Patch
	if err := json.Unmarshal([]byte(`{"fileLabelsKiB":32}`), &patch); err != nil {
		t.Fatal(err)
	}
	next, err := patch.Apply(current)
	if err != nil {
		t.Fatal(err)
	}
	if next.MaxFileLabelsBytes() != 32<<10 {
		t.Fatalf("patch: %+v", next)
	}
}

func TestCorpusSettingsPatch(t *testing.T) {
	current := configuration.Defaults()
	var patch configuration.Patch
	if err := json.Unmarshal([]byte(`{"languages":{"exchange":"FR-fr","additional":["de"]},"lifecycle":{"limits":{"memory":{"entryKiB":2}}}}`), &patch); err != nil {
		t.Fatal(err)
	}
	next, err := patch.Apply(current)
	if err != nil {
		t.Fatal(err)
	}
	if next.Languages.Exchange != "fr-FR" || next.Languages.Documentation != "en" || next.Lifecycle.Limits.Memory.EntryKiB != 2 || next.Lifecycle.Limits.Knowledge != current.Lifecycle.Limits.Knowledge || len(next.Lifecycle.Rules) != len(current.Lifecycle.Rules) {
		t.Fatalf("patch: %+v", next)
	}
	(*patch.Languages.Additional)[0] = "es"
	if next.Languages.Additional[0] != "de" || len(current.Languages.Additional) != 0 {
		t.Fatal("settings alias patch or original")
	}
	for _, body := range []string{`{"languages":{"documentation":"!"}}`, `{"lifecycle":{"limits":{"memory":{"entryKiB":0}}}}`, `{"lifecycle":{"limits":{"knowledge":{"entryKiB":65537}}}}`, `{"lifecycle":{"rules":[{"kind":"runs"}]}}`, `{"indexConcurrency":0}`, `{"languages":{"additional":["en"]}}`} {
		var invalid configuration.Patch
		if err := json.Unmarshal([]byte(body), &invalid); err != nil {
			t.Fatal(err)
		}
		if _, err := invalid.Apply(current); !errors.Is(err, configuration.ErrInvalid) {
			t.Fatalf("%s: %v", body, err)
		}
	}
}

func TestTechnicalRetry_PatchAndValidation(t *testing.T) {
	original := configuration.Defaults()
	attempts := 1
	changed, err := (configuration.Patch{TechnicalRetry: &configuration.RetryPatch{Attempts: &attempts}}).Apply(original)
	if err != nil {
		t.Fatal(err)
	}
	if changed.TechnicalRetry.Attempts != 1 || original.TechnicalRetry.Attempts != 3 || changed.TechnicalRetry.Delay != original.TechnicalRetry.Delay {
		t.Fatalf("patch: %+v", changed.TechnicalRetry)
	}
	*changed.TechnicalRetry.MaximumDelay = 0
	if *original.TechnicalRetry.MaximumDelay == 0 {
		t.Fatal("patch shares the old retry policy")
	}
	attempts = 0
	if _, err := (configuration.Patch{TechnicalRetry: &configuration.RetryPatch{Attempts: &attempts}}).Apply(original); err == nil {
		t.Fatal("zero attempts accepted")
	}
}

// A compute patch changes the named amounts, keeps the others and clears an
// amount set to an empty string.
func TestComputePatch_ChangesIndividualAmounts(t *testing.T) {
	current := configuration.Defaults()
	current.Compute.Defaults.Requests.CPU = "100m"
	current.Compute.Maximum.Disk = "50Gi"
	var patch configuration.Patch
	if err := json.Unmarshal([]byte(`{"compute":{"defaults":{"limits":{"memory":" 2Gi "}},"maximum":{"disk":"","memory":"8Gi"}}}`), &patch); err != nil {
		t.Fatal(err)
	}
	got, err := patch.Apply(current)
	if err != nil {
		t.Fatal(err)
	}
	if got.Compute.Defaults.Requests.CPU != "100m" || got.Compute.Defaults.Limits.Memory != "2Gi" ||
		got.Compute.Maximum.Disk != "" || got.Compute.Maximum.Memory != "8Gi" {
		t.Fatalf("compute = %+v", got.Compute)
	}
	if _, err := (configuration.Patch{Compute: &configuration.ComputePatch{Maximum: &configuration.ComputeAmountsPatch{Memory: new("1Gi")}}}).Apply(got); !errors.Is(err, configuration.ErrInvalid) {
		t.Fatalf("maximum below the default limit accepted: %v", err)
	}
}
