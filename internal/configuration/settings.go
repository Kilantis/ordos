// Package configuration defines settings that operators can change while the server runs.
package configuration

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

var ErrInvalid = errors.New("invalid runtime settings")

type Settings struct {
	Languages         corpus.Languages `json:"languages"`
	MemoryEntryKiB    int              `json:"memoryEntryKiB" minimum:"1" maximum:"65536" doc:"Maximum size of a memory's content, in KiB."`
	KnowledgeEntryKiB int              `json:"knowledgeEntryKiB" minimum:"1" maximum:"65536" doc:"Maximum size of a knowledge entry's content, in KiB."`
	IndexConcurrency  int              `json:"indexConcurrency" minimum:"1" maximum:"256" doc:"Entries the search index embeds at once."`

	TechnicalRetry     workflow.RetryPolicy `json:"technicalRetry"`
	MaxConcurrentJobs  int                  `json:"maxConcurrentJobs" minimum:"1"`
	PriorityInterval   workflow.Duration    `json:"priorityInterval"`
	CleanupTimeout     workflow.Duration    `json:"cleanupTimeout"`
	LogFlushInterval   workflow.Duration    `json:"logFlushInterval" doc:"Interval between buffered log deliveries during a command; strictly positive."`
	MaxRetryDelay      workflow.Duration    `json:"maxRetryDelay"`
	StopGracePeriod    workflow.Duration    `json:"stopGracePeriod"`
	Limits             workflow.Limits      `json:"limits"`
	Compute            compute.Policy       `json:"compute" doc:"Default CPU, memory and disk requests and limits for jobs, and the largest amounts a job may declare."`
	ArtifactMaxMiB     int64                `json:"artifactMaxMiB" minimum:"1"`
	ObjectMetadataKiB  int64                `json:"objectMetadataKiB" minimum:"1" doc:"Maximum combined size of object label names and values, in KiB."`
	LogMaxRunMiB       int64                `json:"logMaxRunMiB" minimum:"1"`
	UsageMaxAttemptMiB int64                `json:"usageMaxAttemptMiB" minimum:"1" doc:"Maximum retained report and tariff bytes per attempt, in MiB. New reports are refused at the limit; accepted history is preserved."`
	CacheMaxMiB        int64                `json:"cacheMaxMiB" minimum:"1" doc:"Total job cache size maintenance keeps, in MiB. Oldest archives are evicted first once the total is exceeded."`
	CacheMaxAge        workflow.Duration    `json:"cacheMaxAge" doc:"Maximum time a cache archive is kept since its last write, regardless of total size."`
	SelftestImage      string               `json:"selftestImage" doc:"Container image the installation check runs. Empty uses the built-in default. Like any image ordos runs, it needs a shell and curl or wget."`
}

func Defaults() Settings {
	return Settings{
		TechnicalRetry: workflow.RetryPolicy{
			Attempts:     3,
			Delay:        workflow.Duration(3 * time.Second),
			MaximumDelay: new(workflow.Duration(30 * time.Second)),
		},
		Languages:         corpus.DefaultLanguages(),
		MemoryEntryKiB:    64,
		KnowledgeEntryKiB: 1024,
		IndexConcurrency:  1,
		LogFlushInterval:  workflow.Duration(3 * time.Second),
		MaxConcurrentJobs: 4,
		CleanupTimeout:    workflow.Duration(30 * time.Second),
		MaxRetryDelay:     workflow.Duration(5 * time.Minute),
		StopGracePeriod:   workflow.Duration(30 * time.Second),
		Limits: workflow.Limits{
			Creating: workflow.Duration(5 * time.Minute),
			Starting: workflow.Duration(30 * time.Second),
		},
		ArtifactMaxMiB:     64,
		ObjectMetadataKiB:  8,
		LogMaxRunMiB:       64,
		UsageMaxAttemptMiB: 16,
		CacheMaxMiB:        10240,
		CacheMaxAge:        workflow.Duration(14 * 24 * time.Hour),
	}
}

func (s Settings) Check() error {
	if err := s.TechnicalRetry.Check(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if _, err := s.Languages.Normalize(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	for _, field := range []struct {
		name           string
		value, maximum int
	}{{"memoryEntryKiB", s.MemoryEntryKiB, maxEntryKiB}, {"knowledgeEntryKiB", s.KnowledgeEntryKiB, maxEntryKiB}, {"indexConcurrency", s.IndexConcurrency, maxIndexConcurrency}} {
		if field.value < 1 || field.value > field.maximum {
			return fmt.Errorf("%w: %s must be between 1 and %d", ErrInvalid, field.name, field.maximum)
		}
	}

	if s.StopGracePeriod > workflow.Duration(math.MaxInt64)-s.CleanupTimeout {
		return fmt.Errorf("%w: stopGracePeriod plus cleanupTimeout exceeds supported duration", ErrInvalid)
	}
	if s.MaxConcurrentJobs < 1 {
		return fmt.Errorf("%w: maxConcurrentJobs must be positive", ErrInvalid)
	}
	if s.CleanupTimeout < workflow.Duration(30*time.Second) {
		return fmt.Errorf("%w: cleanupTimeout must be at least 30s", ErrInvalid)
	}
	if s.LogFlushInterval <= 0 {
		return fmt.Errorf("%w: logFlushInterval must be positive", ErrInvalid)
	}
	if s.MaxRetryDelay <= 0 {
		return fmt.Errorf("%w: maxRetryDelay must be positive", ErrInvalid)
	}
	for _, field := range []struct {
		name  string
		value workflow.Duration
	}{
		{"priorityInterval", s.PriorityInterval}, {"stopGracePeriod", s.StopGracePeriod}, {"limits.creating", s.Limits.Creating}, {"limits.starting", s.Limits.Starting}, {"limits.maxJobDuration", s.Limits.MaxJobDuration}, {"limits.job", s.Limits.Job}, {"limits.run", s.Limits.Run}, {"cacheMaxAge", s.CacheMaxAge},
	} {
		if field.value < 0 {
			return fmt.Errorf("%w: %s must be nonnegative", ErrInvalid, field.name)
		}
	}
	for _, field := range []struct {
		name  string
		value int64
	}{{"artifactMaxMiB", s.ArtifactMaxMiB}, {"logMaxRunMiB", s.LogMaxRunMiB}, {"usageMaxAttemptMiB", s.UsageMaxAttemptMiB}, {"cacheMaxMiB", s.CacheMaxMiB}} {
		if field.value <= 0 || field.value > math.MaxInt64/(1<<20) {
			return fmt.Errorf("%w: %s must be between 1 and %d", ErrInvalid, field.name, math.MaxInt64/(1<<20))
		}
	}
	if problems := s.Compute.Check(); len(problems) > 0 {
		problem := problems[0]
		return fmt.Errorf("%w: compute.%s must be %s, got %s", ErrInvalid, problem.Field, problem.Want, problem.Got)
	}
	if s.ObjectMetadataKiB <= 0 || s.ObjectMetadataKiB > maxObjectMetadataKiB {
		return fmt.Errorf("%w: objectMetadataKiB must be between 1 and %d", ErrInvalid, maxObjectMetadataKiB)
	}
	// An empty image selects the built-in default. A reference is checked for
	// shape only: whether a registry serves it is what running the check answers.
	if s.SelftestImage != "" {
		if len(s.SelftestImage) > maxImageBytes {
			return fmt.Errorf("%w: selftestImage must be at most %d bytes", ErrInvalid, maxImageBytes)
		}
		if strings.ContainsFunc(s.SelftestImage, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
			return fmt.Errorf("%w: selftestImage must not contain spaces or control characters", ErrInvalid)
		}
	}
	return nil
}

const (
	// maxEntryKiB bounds what one request holds in memory.
	maxEntryKiB         = 64 << 10
	maxIndexConcurrency = 256
)

// maxImageBytes bounds a stored image reference. Registry, repository and tag
// or digest fit well within it; the exact limit is naming policy.
const maxImageBytes = 512

func (s Settings) WorkflowConfig() workflow.Config {
	return workflow.Config{MaxConcurrentJobs: s.MaxConcurrentJobs, StopGracePeriod: s.StopGracePeriod, Limits: s.Limits, TechnicalRetry: s.TechnicalRetry}
}

// Cap labels because validation loads them into memory.
const maxObjectMetadataKiB = 1024

func (s Settings) MaxArtifactBytes() int64 { return s.ArtifactMaxMiB << 20 }

func (s Settings) MaxObjectMetadataBytes() int64 { return s.ObjectMetadataKiB << 10 }

func (s Settings) ObjectLimits() objects.MetadataLimits {
	return objects.MetadataLimits{TotalBytes: int(s.MaxObjectMetadataBytes())}
}
func (s Settings) MaxRunLogBytes() int64 { return s.LogMaxRunMiB << 20 }
func (s Settings) MaxCacheBytes() int64  { return s.CacheMaxMiB << 20 }

type Patch struct {
	Languages         *LanguagesPatch `json:"languages,omitempty"`
	MemoryEntryKiB    *int            `json:"memoryEntryKiB,omitempty" minimum:"1" maximum:"65536"`
	KnowledgeEntryKiB *int            `json:"knowledgeEntryKiB,omitempty" minimum:"1" maximum:"65536"`
	IndexConcurrency  *int            `json:"indexConcurrency,omitempty" minimum:"1" maximum:"256"`

	TechnicalRetry     *RetryPatch        `json:"technicalRetry,omitempty"`
	MaxConcurrentJobs  *int               `json:"maxConcurrentJobs,omitempty" minimum:"1"`
	PriorityInterval   *workflow.Duration `json:"priorityInterval,omitempty"`
	CleanupTimeout     *workflow.Duration `json:"cleanupTimeout,omitempty"`
	LogFlushInterval   *workflow.Duration `json:"logFlushInterval,omitempty"`
	MaxRetryDelay      *workflow.Duration `json:"maxRetryDelay,omitempty"`
	StopGracePeriod    *workflow.Duration `json:"stopGracePeriod,omitempty"`
	Limits             *LimitsPatch       `json:"limits,omitempty"`
	Compute            *ComputePatch      `json:"compute,omitempty"`
	ArtifactMaxMiB     *int64             `json:"artifactMaxMiB,omitempty" minimum:"1"`
	ObjectMetadataKiB  *int64             `json:"objectMetadataKiB,omitempty" minimum:"1"`
	LogMaxRunMiB       *int64             `json:"logMaxRunMiB,omitempty" minimum:"1"`
	UsageMaxAttemptMiB *int64             `json:"usageMaxAttemptMiB,omitempty" minimum:"1"`
	CacheMaxMiB        *int64             `json:"cacheMaxMiB,omitempty" minimum:"1"`
	CacheMaxAge        *workflow.Duration `json:"cacheMaxAge,omitempty"`
	SelftestImage      *string            `json:"selftestImage,omitempty"`
}

type LanguagesPatch struct {
	Exchange      *string   `json:"exchange,omitempty"`
	Documentation *string   `json:"documentation,omitempty"`
	Additional    *[]string `json:"additional,omitempty"`
}

func (p LanguagesPatch) apply(l corpus.Languages) corpus.Languages {
	l = l.Clone()
	if p.Exchange != nil {
		l.Exchange = *p.Exchange
	}
	if p.Documentation != nil {
		l.Documentation = *p.Documentation
	}
	if p.Additional != nil {
		l.Additional = slices.Clone(*p.Additional)
	}
	return l
}

type RetryPatch struct {
	Attempts     *int               `json:"attempts,omitempty" minimum:"1"`
	Delay        *workflow.Duration `json:"delay,omitempty"`
	MaximumDelay *workflow.Duration `json:"maximumDelay,omitempty"`
}

type LimitsPatch struct {
	Creating       *workflow.Duration `json:"creating,omitempty"`
	Starting       *workflow.Duration `json:"starting,omitempty"`
	MaxJobDuration *workflow.Duration `json:"maxJobDuration,omitempty"`
	Job            *workflow.Duration `json:"job,omitempty"`
	Run            *workflow.Duration `json:"run,omitempty"`
}

// ComputePatch changes individual compute amounts. An empty string clears one.
type ComputePatch struct {
	Defaults *ComputeResourcesPatch `json:"defaults,omitempty"`
	Maximum  *ComputeAmountsPatch   `json:"maximum,omitempty"`
}

type ComputeResourcesPatch struct {
	Requests *ComputeAmountsPatch `json:"requests,omitempty"`
	Limits   *ComputeAmountsPatch `json:"limits,omitempty"`
}

type ComputeAmountsPatch struct {
	CPU    *string `json:"cpu,omitempty"`
	Memory *string `json:"memory,omitempty"`
	Disk   *string `json:"disk,omitempty"`
}

func (p *ComputePatch) apply(policy compute.Policy) compute.Policy {
	if p.Defaults != nil {
		policy.Defaults.Requests = p.Defaults.Requests.apply(policy.Defaults.Requests)
		policy.Defaults.Limits = p.Defaults.Limits.apply(policy.Defaults.Limits)
	}
	policy.Maximum = p.Maximum.apply(policy.Maximum)
	return policy
}

func (p *ComputeAmountsPatch) apply(amounts compute.Amounts) compute.Amounts {
	if p == nil {
		return amounts
	}
	for _, amount := range []struct {
		patch *string
		value *string
	}{{p.CPU, &amounts.CPU}, {p.Memory, &amounts.Memory}, {p.Disk, &amounts.Disk}} {
		if amount.patch != nil {
			*amount.value = strings.TrimSpace(*amount.patch)
		}
	}
	return amounts
}

// Apply preserves omitted fields, including individual limits. Null is omitted.
func (p Patch) Apply(s Settings) (Settings, error) {
	s = s.Clone()
	if p.TechnicalRetry != nil {
		if p.TechnicalRetry.Attempts != nil {
			s.TechnicalRetry.Attempts = *p.TechnicalRetry.Attempts
		}
		if p.TechnicalRetry.Delay != nil {
			s.TechnicalRetry.Delay = *p.TechnicalRetry.Delay
		}
		if p.TechnicalRetry.MaximumDelay != nil {
			s.TechnicalRetry.MaximumDelay = new(*p.TechnicalRetry.MaximumDelay)
		}
	}
	if p.Languages != nil {
		s.Languages = p.Languages.apply(s.Languages)
	}
	normalized, err := s.Languages.Normalize()
	if err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.Languages = normalized
	if p.MemoryEntryKiB != nil {
		s.MemoryEntryKiB = *p.MemoryEntryKiB
	}
	if p.KnowledgeEntryKiB != nil {
		s.KnowledgeEntryKiB = *p.KnowledgeEntryKiB
	}
	if p.IndexConcurrency != nil {
		s.IndexConcurrency = *p.IndexConcurrency
	}

	if p.MaxConcurrentJobs != nil {
		s.MaxConcurrentJobs = *p.MaxConcurrentJobs
	}
	if p.PriorityInterval != nil {
		s.PriorityInterval = *p.PriorityInterval
	}
	if p.CleanupTimeout != nil {
		s.CleanupTimeout = *p.CleanupTimeout
	}
	if p.LogFlushInterval != nil {
		s.LogFlushInterval = *p.LogFlushInterval
	}
	if p.MaxRetryDelay != nil {
		s.MaxRetryDelay = *p.MaxRetryDelay
	}
	if p.StopGracePeriod != nil {
		s.StopGracePeriod = *p.StopGracePeriod
	}
	if p.ArtifactMaxMiB != nil {
		s.ArtifactMaxMiB = *p.ArtifactMaxMiB
	}
	if p.ObjectMetadataKiB != nil {
		s.ObjectMetadataKiB = *p.ObjectMetadataKiB
	}
	if p.LogMaxRunMiB != nil {
		s.LogMaxRunMiB = *p.LogMaxRunMiB
	}
	if p.UsageMaxAttemptMiB != nil {
		s.UsageMaxAttemptMiB = *p.UsageMaxAttemptMiB
	}
	if p.CacheMaxMiB != nil {
		s.CacheMaxMiB = *p.CacheMaxMiB
	}
	if p.CacheMaxAge != nil {
		s.CacheMaxAge = *p.CacheMaxAge
	}
	if p.SelftestImage != nil {
		s.SelftestImage = strings.TrimSpace(*p.SelftestImage)
	}
	if p.Compute != nil {
		s.Compute = p.Compute.apply(s.Compute)
	}
	if p.Limits != nil {
		if p.Limits.Creating != nil {
			s.Limits.Creating = *p.Limits.Creating
		}
		if p.Limits.Starting != nil {
			s.Limits.Starting = *p.Limits.Starting
		}
		if p.Limits.MaxJobDuration != nil {
			s.Limits.MaxJobDuration = *p.Limits.MaxJobDuration
		}
		if p.Limits.Job != nil {
			s.Limits.Job = *p.Limits.Job
		}
		if p.Limits.Run != nil {
			s.Limits.Run = *p.Limits.Run
		}
	}
	return s, s.Check()
}

// Clone copies all reference fields so callers cannot change a published snapshot.
func (s Settings) Clone() Settings {
	s.Languages = s.Languages.Clone()
	if s.TechnicalRetry.MaximumDelay != nil {
		s.TechnicalRetry.MaximumDelay = new(*s.TechnicalRetry.MaximumDelay)
	}
	return s
}
