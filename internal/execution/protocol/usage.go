package protocol

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// UsageReport identifies an incremental statistics or token report. A retry
// reuses ID; a new invocation adds measurements under a new ID.
type UsageReport struct {
	ID string `json:"id" doc:"Unique 32-character lowercase hexadecimal report ID, reused on retries."`
	Usage
}

// Check requires one report kind and bounds its metadata and counters.
func (r UsageReport) Check() error {
	if len(r.ID) != 32 {
		return fmt.Errorf("usage.id must contain 32 lowercase hexadecimal characters")
	}
	if _, err := hex.DecodeString(r.ID); err != nil || r.ID != strings.ToLower(r.ID) {
		return fmt.Errorf("usage.id must contain 32 lowercase hexadecimal characters")
	}
	kinds := 0
	for _, present := range []bool{r.Counts != nil, r.Values != nil, r.Tokens != nil} {
		if present {
			kinds++
		}
	}
	if kinds > 1 {
		return fmt.Errorf("usage must contain one of counts, values or tokens")
	}
	if r.Values != nil {
		if len(r.Values) == 0 || len(r.Values) > 32 {
			return fmt.Errorf("usage.values must contain 1 to 32 names")
		}
		for key, value := range r.Values {
			if err := checkUsageCategory(key); err != nil {
				return err
			}
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return fmt.Errorf("usage values must be finite")
			}
		}
		return nil
	}
	if r.Tokens != nil {
		model := r.Tokens.Model
		if len(model) == 0 || len(model) > 120 || !utf8.ValidString(model) || strings.TrimSpace(model) != model {
			return fmt.Errorf("usage.tokens.model must contain 1 to 120 UTF-8 bytes without surrounding whitespace")
		}
		counts := r.Tokens.Counts
		if cached, ok := counts["cached-input"]; ok {
			if input, present := counts["input"]; present && cached > input {
				return fmt.Errorf("cached-input tokens cannot exceed input tokens")
			}
		}
		if len(counts) == 0 || len(counts) > 32 {
			return fmt.Errorf("usage.tokens.counts must contain 1 to 32 categories")
		}
		for key, count := range counts {
			if err := checkUsageCategory(key); err != nil {
				return err
			}
			if count < 0 {
				return fmt.Errorf("token counts must be nonnegative integers")
			}
		}
		return nil
	}
	if len(r.Counts) == 0 || len(r.Counts) > 32 {
		return fmt.Errorf("usage.counts must contain 1 to 32 categories")
	}
	for key, count := range r.Counts {
		if err := checkUsageCategory(key); err != nil {
			return err
		}
		if count < 0 || math.IsNaN(count) || math.IsInf(count, 0) {
			return fmt.Errorf("usage counts must be finite and nonnegative")
		}
	}
	return nil
}

func checkUsageCategory(key string) error {
	if len(key) == 0 || len(key) > 64 || !utf8.ValidString(key) || strings.TrimSpace(key) != key {
		return fmt.Errorf("usage category must contain 1 to 64 UTF-8 bytes without surrounding whitespace")
	}
	return nil
}
