package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker"
)

func sendUsage(ctx context.Context, to *host, args []string, errs io.Writer) int {
	set := flag.NewFlagSet("ordosw usage", flag.ContinueOnError)
	set.SetOutput(errs)
	counts := usageCounts{}
	set.Var(counts, "count", "incremental category=count, repeat for multiple categories")
	values := usageValues{}
	set.Var(values, "value", "name=number whose latest report is the value, repeat for multiple names")
	named, err := readFlags(set, args)
	if err != nil {
		return failureExitCode
	}
	if named != "" || len(counts)+len(values) == 0 {
		fmt.Fprintln(errs, "usage accepts only --count and --value flags, and requires one")
		return failureExitCode
	}
	var reports []protocol.UsageReport
	if len(counts) > 0 {
		reports = append(reports, protocol.NewUsageReport(protocol.Usage{Counts: counts}))
	}
	if len(values) > 0 {
		reports = append(reports, protocol.NewUsageReport(protocol.Usage{Values: values}))
	}
	return submitUsage(ctx, to, errs, reports...)
}

func sendTokens(ctx context.Context, to *host, args []string, errs io.Writer) int {
	set := flag.NewFlagSet("ordosw tokens", flag.ContinueOnError)
	set.SetOutput(errs)
	model := set.String("model", "", "model whose token consumption is reported")
	input := set.Int64("input", -1, "input tokens, including cached input tokens (required)")
	output := set.Int64("output", -1, "output tokens (required)")
	cached := set.Int64("cached-input", -1, "cached subset of input tokens (optional)")
	extra := tokenCounts{}
	set.Var(extra, "count", "additional token category=count, such as cache-write=100 (repeatable)")
	named, err := readFlags(set, args)
	if err != nil {
		return failureExitCode
	}
	if named != "" || *input < 0 || *output < 0 {
		fmt.Fprintln(errs, "tokens requires --model, --input and --output with nonnegative integer counts")
		return failureExitCode
	}
	counts := map[string]int64{"input": *input, "output": *output}
	for category, count := range extra {
		if category == "input" || category == "output" || category == "cached-input" {
			fmt.Fprintln(errs, "input, output and cached-input have dedicated flags")
			return failureExitCode
		}
		counts[category] = count
	}
	set.Visit(func(f *flag.Flag) {
		if f.Name == "cached-input" {
			counts["cached-input"] = *cached
		}
	})
	if value, ok := counts["cached-input"]; ok && (value < 0 || value > *input) {
		fmt.Fprintln(errs, "cached-input must be between zero and input")
		return failureExitCode
	}
	return submitUsage(ctx, to, errs, protocol.NewUsageReport(protocol.Usage{Tokens: &protocol.TokenUsage{Model: *model, Counts: counts}}))
}

func submitUsage(ctx context.Context, to *host, errs io.Writer, reports ...protocol.UsageReport) int {
	for _, report := range reports {
		if err := report.Check(); err != nil {
			fmt.Fprintln(errs, err)
			return failureExitCode
		}
	}
	for _, report := range reports {
		var warnings []string
		if err := worker.CallWithRetries(ctx, "reporting usage", defaultRetryLimit, func() (err error) {
			warnings, err = to.reportUsage(ctx, report)
			return err
		}); err != nil {
			fmt.Fprintln(errs, err)
			return failureExitCode
		}
		for _, warning := range warnings {
			fmt.Fprintln(errs, "warning:", warning)
		}
	}
	return 0
}

type usageCounts map[string]float64

type tokenCounts map[string]int64

func (c tokenCounts) String() string { return "" }
func (c tokenCounts) Set(text string) error {
	key, value, ok := strings.Cut(text, "=")
	if !ok || key == "" {
		return fmt.Errorf("token count must be category=integer")
	}
	count, err := strconv.ParseInt(value, 10, 64)
	if err != nil || count < 0 {
		return fmt.Errorf("token count must be a nonnegative integer")
	}
	if _, exists := c[key]; exists {
		return fmt.Errorf("token category is repeated")
	}
	c[key] = count
	return nil
}

func (c usageCounts) String() string { return "" }
func (c usageCounts) Set(text string) error {
	key, value, ok := strings.Cut(text, "=")
	if !ok || key == "" {
		return fmt.Errorf("count must be category=number")
	}
	count, err := strconv.ParseFloat(value, 64)
	if err != nil || count < 0 || math.IsNaN(count) || math.IsInf(count, 0) {
		return fmt.Errorf("count must be a finite nonnegative number")
	}
	if _, exists := c[key]; exists {
		return fmt.Errorf("count category is repeated")
	}
	c[key] = count
	return nil
}

// A receipt can contain 32 warnings with JSON-escaped 64-byte counter names.
const maxUsageReceiptBytes = 32 << 10

// reportUsage sends a report and returns the warnings of the answer, such as
// a counter the element type does not declare.
func (h *host) reportUsage(ctx context.Context, report protocol.UsageReport) ([]string, error) {
	response, err := h.sendJSON(ctx, "usage", report)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var answer struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxUsageReceiptBytes)).Decode(&answer); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return answer.Warnings, nil
}

// ReportUsage sends what an agent consumed.
func (h *host) ReportUsage(ctx context.Context, report protocol.UsageReport) error {
	_, err := h.reportUsage(ctx, report)
	return err
}

type usageValues map[string]float64

func (v usageValues) String() string { return "" }
func (v usageValues) Set(text string) error {
	key, value, ok := strings.Cut(text, "=")
	if !ok || key == "" {
		return fmt.Errorf("value must be name=number")
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return fmt.Errorf("value must be a finite number")
	}
	if _, exists := v[key]; exists {
		return fmt.Errorf("value name is repeated")
	}
	v[key] = number
	return nil
}
