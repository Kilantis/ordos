package access

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Templates combine literal text and {{claim/path}} placeholders.
const maxTemplateBytes = 512

// CheckTemplate requires a valid template referencing at least one claim.
func CheckTemplate(what, template string) error {
	if len(template) > maxTemplateBytes {
		return fmt.Errorf("%w: %s must contain at most %d bytes", ErrInvalidFederation, what, maxTemplateBytes)
	}
	if !utf8.ValidString(template) || strings.ContainsFunc(template, unicode.IsControl) {
		return fmt.Errorf("%w: %s must be text without control characters", ErrInvalidFederation, what)
	}
	_, err := expandTemplate(what, template, func(string) (string, error) { return "", nil })
	return err
}

// RenderTemplate resolves a template against a verified claim set. A missing
// or non-scalar claim fails: an external identity is never partially
// resolved and never falls back to an empty value.
func RenderTemplate(what, template string, claims map[string]any) (string, error) {
	rendered, err := expandTemplate(what, template, func(path string) (string, error) {
		value, ok := ResolveJSONPointer(claims, "/"+path)
		if !ok {
			return "", fmt.Errorf("%s: claim {{%s}} is missing", what, path)
		}
		text, ok := ScalarString(value)
		if !ok {
			return "", fmt.Errorf("%s: claim {{%s}} is not text, a number or a boolean", what, path)
		}
		return text, nil
	})
	if err != nil {
		return "", err
	}
	if err := CheckCriterionValue(rendered); err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	return rendered, nil
}

// expandTemplate walks a template once, replacing each placeholder with what
// resolve returns. Validation and rendering share this walk so they accept
// exactly the same templates.
func expandTemplate(what, template string, resolve func(path string) (string, error)) (string, error) {
	var out strings.Builder
	placeholders := 0
	checkLength := func() error {
		if out.Len() > maxCriterionValue {
			return fmt.Errorf("%w: %s renders more than %d bytes", ErrInvalidFederation, what, maxCriterionValue)
		}
		return nil
	}
	for rest := template; ; {
		before, after, found := strings.Cut(rest, "{{")
		out.WriteString(before)
		if err := checkLength(); err != nil {
			return "", err
		}
		if !found {
			break
		}
		path, remainder, closed := strings.Cut(after, "}}")
		if !closed {
			return "", fmt.Errorf("%w: %s has an unterminated {{ placeholder", ErrInvalidFederation, what)
		}
		if err := checkClaimPath(what, path); err != nil {
			return "", err
		}
		value, err := resolve(path)
		if err != nil {
			return "", err
		}
		out.WriteString(value)
		if err := checkLength(); err != nil {
			return "", err
		}
		placeholders++
		rest = remainder
	}
	if placeholders == 0 {
		return "", fmt.Errorf("%w: %s must reference at least one claim, as in {{sub}}", ErrInvalidFederation, what)
	}
	return out.String(), nil
}

func checkClaimPath(what, path string) error {
	if path == "" {
		return fmt.Errorf("%w: %s has a placeholder naming no claim", ErrInvalidFederation, what)
	}
	if strings.ContainsAny(path, "{}") {
		return fmt.Errorf("%w: %s has a placeholder with a stray brace", ErrInvalidFederation, what)
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" {
			return fmt.Errorf("%w: %s has a claim path with an empty segment: {{%s}}", ErrInvalidFederation, what, path)
		}
	}
	return nil
}
