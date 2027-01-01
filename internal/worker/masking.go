package worker

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Redacted replaces job values without identifying the original value.
const Redacted = "redacted"

// mask replaces job values with Redacted, allowing whitespace to vary so that
// reindentation or flattening a multiline value does not bypass masking.
//
// Individual lines are also matched because output records are masked separately.
// Lines containing no letters or digits are excluded: a JSON brace should not
// redact every brace in the log. This still over-redacts ordinary text such as
// "apiVersion: v1" from a kubeconfig, including matches inside longer words.
// Command streams include adjacent bytes when masking a long line.
//
// Overlapping matches are merged before replacement. Sequential replacement
// could otherwise remove the start of a second secret while exposing its end.
type mask struct {
	// pattern selects the longest match at each position. Nil means no values;
	// an empty regular expression would incorrectly match everywhere.
	pattern *regexp.Regexp
}

// newMask includes individual lines of multiline values. Run validates UTF-8
// before constructing the recorder: a regexp compilation panic could expose values.
func newMask(values []string) *mask {
	uniqueValues := make(map[string]bool, len(values))
	for _, value := range values {
		// Ignore empty and whitespace-only values; they would redact text
		// boundaries or ordinary spaces throughout the log.
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		uniqueValues[trimmed] = true
		// Output is masked a line at a time, so match each line independently.
		for _, line := range strings.Split(trimmed, "\n") {
			if line = strings.TrimSpace(line); containsLetterOrDigit(line) {
				uniqueValues[line] = true
			}
		}
	}
	if len(uniqueValues) == 0 {
		return &mask{}
	}
	// Sort for a reproducible pattern; Longest controls match selection.
	sortedValues := slices.Sorted(maps.Keys(uniqueValues))
	patterns := make([]string, 0, len(sortedValues))
	for _, value := range sortedValues {
		patterns = append(patterns, whitespacePattern(value))
	}
	// Prefer the longest match to avoid exposing a longer value's suffix.
	// Sorting alone is insufficient because whitespace matches variable lengths.
	pattern := regexp.MustCompile(strings.Join(patterns, "|"))
	pattern.Longest()
	return &mask{pattern: pattern}
}

// containsLetterOrDigit identifies lines eligible for independent masking. Requiring a
// letter or digit avoids treating structural punctuation as a secret.
func containsLetterOrDigit(line string) bool {
	return strings.ContainsFunc(line, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	})
}

// anyWhitespace separates the literal parts of a value's matching pattern.
var anyWhitespace = regexp.MustCompile(`\s+`)

// whitespacePattern builds a literal pattern with flexible whitespace so formatting
// changes, such as replacing indentation with tabs, do not expose a value.
func whitespacePattern(value string) string {
	parts := anyWhitespace.Split(value, -1)
	for index, part := range parts {
		parts[index] = regexp.QuoteMeta(part)
	}
	return strings.Join(parts, `\s+`)
}

// replace masks values, merging overlapping matches into one replacement.
// Each search resumes one byte after the previous match's start to detect
// nested or overlapping values. Dense matches require repeated searches of
// overlapping text; text without a match is searched once and returned unchanged.
func (m *mask) replace(text string) string {
	return m.window(text, 0, len(text))
}

// window includes matches crossing either edge but emits only this record.
func (m *mask) window(text string, lo, hi int) string {
	if m.pattern == nil {
		return text[lo:hi]
	}
	match := m.pattern.FindStringIndex(text)
	if match == nil {
		return text[lo:hi]
	}
	var result strings.Builder
	result.Grow(hi - lo)
	copied := lo
	for match != nil {
		start, end := match[0], match[1]
		// Extend this interval through all overlapping matches. Save the
		// first non-overlapping match for the outer loop.
		searchStart := start
		for {
			match = m.pattern.FindStringIndex(text[searchStart+1:])
			if match == nil {
				break
			}
			match[0], match[1] = match[0]+searchStart+1, match[1]+searchStart+1
			if match[0] >= end {
				break
			}
			searchStart, end = match[0], max(end, match[1])
		}
		if start >= hi {
			break
		}
		if end <= lo {
			continue
		}
		result.WriteString(text[copied:max(start, lo)])
		result.WriteString(Redacted)
		copied = min(end, hi)
	}
	result.WriteString(text[copied:hi])
	return result.String()
}
