package objects

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MetaNameMax is the maximum number of bytes in a label name.
const MetaNameMax = 128

// MetaName validates a label name: 1–128 bytes of lowercase letters, digits
// and `.`, `-` or `_`, starting with a letter or a digit.
func MetaName(name string) (string, error) {
	invalid := fmt.Errorf("meta name must contain 1–%d characters of a–z, 0–9, '.', '-' or '_', starting with a letter or digit: %w", MetaNameMax, ErrInvalid)
	if name == "" || len(name) > MetaNameMax {
		return "", invalid
	}
	for i := range len(name) {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '.' || c == '-' || c == '_') && i > 0:
		default:
			return "", invalid
		}
	}
	return name, nil
}

// MetaValue accepts UTF-8 text without control characters.
func MetaValue(value string) (string, error) {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return "", fmt.Errorf("meta value must be UTF-8 text without control characters: %w", ErrInvalid)
	}
	return value, nil
}

// MetadataLimits bounds the combined byte length of label names and values.
type MetadataLimits struct {
	TotalBytes int
}

// MetadataBytes returns the combined byte length of names and values.
func MetadataBytes(metadata map[string]string) int {
	total := 0
	for name, value := range metadata {
		total += len(name) + len(value)
	}
	return total
}

// ValidateMetadata checks a complete set of labels: each name and value against
// the fixed syntax, and the whole set against the installation's budget.
func ValidateMetadata(metadata map[string]string, limits MetadataLimits) error {
	for name, value := range metadata {
		if _, err := MetaName(name); err != nil {
			return err
		}
		if _, err := MetaValue(value); err != nil {
			return fmt.Errorf("meta %q: %w", name, err)
		}
	}
	if limits.TotalBytes > 0 && MetadataBytes(metadata) > limits.TotalBytes {
		return fmt.Errorf("object metadata exceed the configured %d-byte limit: %w", limits.TotalBytes, ErrTooLarge)
	}
	return nil
}
