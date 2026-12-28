package objects

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLabelName is the maximum number of bytes in a label name.
const maxLabelName = 128

// CheckLabelName accepts 1–128 bytes of lowercase letters, digits and `.`, `-`
// or `_`, starting with a letter or a digit.
func CheckLabelName(name string) error {
	valid := name != "" && len(name) <= maxLabelName && !strings.ContainsRune(".-_", rune(name[0])) &&
		!strings.ContainsFunc(name, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_')
		})
	if !valid {
		return fmt.Errorf("a label name must contain 1–%d characters of a–z, 0–9, '.', '-' or '_', starting with a letter or digit: %w", maxLabelName, ErrInvalid)
	}
	return nil
}

// CheckLabelValue accepts UTF-8 text without control characters.
func CheckLabelValue(value string) error {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return fmt.Errorf("a label value must be UTF-8 text without control characters: %w", ErrInvalid)
	}
	return nil
}

// CheckLabels checks a complete set of labels, whose names and values may take
// up to maxBytes together. Zero sets no limit.
func CheckLabels(labels map[string]string, maxBytes int) error {
	total := 0
	for name, value := range labels {
		if err := CheckLabelName(name); err != nil {
			return err
		}
		if err := CheckLabelValue(value); err != nil {
			return fmt.Errorf("label %q: %w", name, err)
		}
		total += len(name) + len(value)
	}
	if maxBytes > 0 && total > maxBytes {
		return fmt.Errorf("the labels exceed the configured %d-byte limit: %w", maxBytes, ErrTooLarge)
	}
	return nil
}
