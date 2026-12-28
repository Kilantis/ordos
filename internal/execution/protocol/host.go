package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
)

// Batch contains complete, ordered log records with a sequence number. The worker
// assigns its number and reuses it on retries; attempt and number form the
// delivery deduplication key. Reader pagination uses record offsets.
// Check rejects empty batches.
type Batch struct {
	// Attempt is one-based and must match the authenticated job.
	Attempt int `json:"attempt"`
	// Number is the one-based batch number within the attempt.
	Number int `json:"number"`
	// Records contains the next complete log records in order.
	Records []Record `json:"records"`
}

// Outcome contains a job's result. Exactly one of Status and Failed
// must be set so callers can distinguish command failure from execution failure.
type Outcome struct {
	// Status is zero if all commands succeed, otherwise the first failing exit
	// status. Nil indicates an execution failure, such as shell startup failure.
	// A pointer distinguishes success from absence.
	Status *int `json:"status,omitempty"`
	// Failed describes an execution failure with job values masked, including
	// values appearing in paths. It is empty when Status is present.
	Failed string `json:"failed,omitempty"`
}

// Check validates an untrusted outcome and bounds its stored payload. Size
// errors report lengths instead of echoing oversized or sensitive content.
func (outcome Outcome) Check() error {
	switch {
	case outcome.Status != nil && outcome.Failed != "":
		return fmt.Errorf("outcome must contain status or failed, not both: status %d and %d failure bytes",
			*outcome.Status, len(outcome.Failed))
	case outcome.Status == nil && outcome.Failed == "":
		return errors.New("outcome must contain status or failed, got neither")
	}
	if len(outcome.Failed) > MaxLineBytes {
		return fmt.Errorf("outcome.failed exceeds %d bytes, got %d", MaxLineBytes, len(outcome.Failed))
	}
	return nil
}

// Usage contains generic measurements, values or model token consumption.
type Usage struct {
	Counts map[string]float64 `json:"counts,omitempty" doc:"Finite nonnegative incremental measurements; fractional values are allowed. Mutually exclusive with values and tokens."`
	Values map[string]float64 `json:"values,omitempty" doc:"Finite values; the latest one reported for an element is its value. Mutually exclusive with counts and tokens."`
	Tokens *TokenUsage        `json:"tokens,omitempty" doc:"Incremental model token consumption. Mutually exclusive with counts and values."`
}

// TokenUsage keeps model counters separate from generic measurements.
// Missing categories are unreported; explicit zero means measured zero.
type TokenUsage struct {
	Model  string           `json:"model"`
	Counts map[string]int64 `json:"counts" doc:"Token counts by category, such as input, output and cached-input."`
}

// SecretFileValue is delivered only through the authenticated worker manifest.
type SecretFileValue struct {
	Path  string `json:"path"`
	Value string `json:"value"`
}

// VariableFileValue carries non-secret configuration. It is kept apart from
// SecretFileValue because variable files are world-readable and unmasked.
type VariableFileValue struct {
	Path  string `json:"path"`
	Value string `json:"value"`
}

// Job is the manifest for one attempt. Local streams are supplied to the worker separately.
type Job struct {
	// Context is descriptive; the server authorizes every knowledge entry operation independently.
	Context corpus.JobContext `json:"context"`
	// SecretFiles are written before commands.
	SecretFiles []SecretFileValue `json:"secretFiles,omitempty"`
	// VariableFiles are written before commands, with mode 0644.
	VariableFiles []VariableFileValue `json:"variableFiles,omitempty"`
	// Files contains literal files, written before commands with mode 0644.
	Files map[string]string `json:"files,omitempty"`
	// ResourceFiles maps destinations to what ResourcePrefix reads. They are
	// written first, read-only, from the job's resource archive.
	ResourceFiles map[string]string `json:"resourceFiles,omitempty"`
	// Environment lists definition environment entries, secrets and variables
	// to copy from the container.
	Environment []string `json:"environment,omitempty"`
	// Prompts are the instructions its commands are given, at most one each.
	Prompts []Prompt `json:"prompts,omitempty"`
	// Brief is what ordos says of the job before each of its prompts.
	Brief string `json:"brief,omitempty"`
	// Name identifies the job in worker diagnostics.
	Name string `json:"name"`
	// Attempt is the one-based attempt number.
	Attempt int `json:"attempt"`
	// Started is the attempt start time recorded before container creation,
	// rather than the later time at which the worker begins executing.
	Started time.Time `json:"started"`
	// Commands lists shell commands in execution order.
	Commands []string `json:"commands,omitempty"`
	// MaxRetryDelay caps exponential backoff between failed host calls. It must
	// be supplied by ordos so a prolonged outage cannot stretch retries
	// indefinitely. Shutdown grace is managed separately by the runner.
	MaxRetryDelay time.Duration `json:"maxRetryDelay"`
	// LogFlushInterval controls periodic delivery during commands. Omitted values
	// use three seconds for manifests issued before this setting existed.
	LogFlushInterval time.Duration `json:"logFlushInterval,omitempty"`
	// MaskValues contains all values to mask in records and worker diagnostics,
	// including project secrets and the job token. Manifest implementations
	// must include the token explicitly; the worker cannot detect its omission.
	// Masking is by value, so values shared by names or changed over time can
	// all be covered without retaining their names.
	MaskValues []string `json:"maskValues,omitempty"`
}

// ResourcePrefix reads the resource a file declares: one key or, ending with a
// slash, every key under a prefix. A slash alone selects them all.
func ResourcePrefix(declared string) (prefix string, several bool) {
	if declared == "/" {
		return "", true
	}
	return declared, strings.HasSuffix(declared, "/")
}

// Job variables identify the attempt to its commands and locate its workflow's
// assets. The server sets them in every job container, the worker passes them
// to the job shell, and workflow declarations cannot set them.
const (
	ElementTypeVariable = "ORDOS_ELEMENT_TYPE"
	ElementIDVariable   = "ORDOS_ELEMENT_ID"
	RunIDVariable       = "ORDOS_RUN_ID"
	WorkflowVariable    = "ORDOS_WORKFLOW"
	StepVariable        = "ORDOS_STEP"
	JobVariable         = "ORDOS_JOB"
	AttemptVariable     = "ORDOS_ATTEMPT"
)

// JobVariables lists every job variable name.
var JobVariables = []string{
	ElementTypeVariable, ElementIDVariable, RunIDVariable, WorkflowVariable,
	StepVariable, JobVariable, AttemptVariable,
}

// Scope identifies an operator-managed asset catalog.
type Scope string

const (
	InAssets   Scope = "assets"
	InWorkflow Scope = "workflow"
)
