// Package redact removes known confidential values from diagnostics.
package redact

import "strings"

// Text replaces the union of all secret occurrences, including overlaps.
// Matches are found in the original text so replacements cannot expose a suffix.
func Text(message string, values []string, replacement string) string {
	covered := make([]bool, len(message))
	for _, value := range values {
		if value == "" {
			continue
		}
		// Find every occurrence in the original message, including overlaps.
		// Replacing a prefix first could otherwise expose another value's tail.
		for offset := 0; offset < len(message); {
			found := strings.Index(message[offset:], value)
			if found < 0 {
				break
			}
			start := offset + found
			for i := start; i < start+len(value); i++ {
				covered[i] = true
			}
			offset = start + 1
		}
	}
	var masked strings.Builder
	for i := 0; i < len(message); {
		if !covered[i] {
			masked.WriteByte(message[i])
			i++
			continue
		}
		masked.WriteString(replacement)
		for i < len(message) && covered[i] {
			i++
		}
	}
	return masked.String()
}
