package blobstore

import (
	"fmt"
	"strings"
)

const (
	// maxKeyBytes matches S3's object-key limit. Applying it to both backends
	// keeps accepted keys and validation errors independent of the store.
	maxKeyBytes = 1024

	// maxKeyPreviewBytes bounds untrusted text in errors and logs. A 64-byte
	// prefix helps identify the key without echoing arbitrarily large input;
	// the exact preview length is a diagnostic policy.
	maxKeyPreviewBytes = 64
)

// Key validates and returns a slash-separated key. Components contain lowercase
// ASCII letters, digits, and hyphens. Invalid keys are rejected, never normalized:
// empty components, dots, NULs, and mixed case must not acquire backend-dependent
// meanings. The disk backend separately isolates filesystem paths with hashes.
//
// Callers must validate untrusted names before joining them. Job "a" with
// artifact "b/c" and job "a/b" with artifact "c" both produce "runs/r/a/b/c";
// validation of the assembled key cannot detect that collision.
//
// Leading digits are allowed for generated run IDs. Declaration names impose
// their own stricter rule requiring an initial letter.
func Key(key string) (string, error) {
	const rule = "storage keys require nonempty components of lowercase letters, digits and hyphens"
	if key == "" {
		return "", fmt.Errorf("%s: key is empty", rule)
	}
	if len(key) > maxKeyBytes {
		return "", fmt.Errorf("key %q…: %s; length %d exceeds %d bytes", key[:maxKeyPreviewBytes], rule, len(key), maxKeyBytes)
	}
	for _, component := range strings.Split(key, "/") {
		if err := validateKeyElement(component); err != nil {
			return "", fmt.Errorf("key %q: %s: %w", keyPreview(key), rule, err)
		}
	}
	return key, nil
}

// keyPreview bounds previews before %q can expand invalid bytes into escapes.
func keyPreview(value string) string {
	if len(value) <= maxKeyPreviewBytes {
		return value
	}
	return value[:maxKeyPreviewBytes] + "…"
}

// validateKeyElement checks one component's presence and permitted bytes.
func validateKeyElement(component string) error {
	if component == "" {
		return fmt.Errorf("empty component")
	}
	for index := 0; index < len(component); index++ {
		character := component[index]
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' {
			continue
		}
		return fmt.Errorf("component %q contains invalid byte %q", keyPreview(component), string(character))
	}
	return nil
}
