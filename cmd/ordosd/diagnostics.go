package main

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/redact"
	"code.kilantis.com/ordos/internal/runner"
)

func (l *launcher) maskRuntimeDiagnostic(id, diagnostic string) string {
	var secrets map[string]string
	if l.vault != nil {
		var err error
		secrets, err = l.vault.AttemptSecrets(l.lifetime, id)
		if err != nil {
			return "runtime diagnostic unavailable: could not load masking secrets"
		}
	}
	values := make([]string, 0, len(secrets)+2)
	for _, value := range secrets {
		values = append(values, value)
	}
	// A runtime can quote what it was given. Registry passwords are masked
	// alongside the attempt's secrets rather than trusted not to appear.
	if l.vault != nil {
		registries, err := l.vault.ResolveRegistries(l.lifetime)
		if err != nil {
			return "runtime diagnostic unavailable: could not load masking secrets"
		}
		for _, registry := range registries {
			values = append(values, registry.Password)
		}
	}
	l.mu.Lock()
	watch := l.watching[id]
	l.mu.Unlock()
	values = append(values, watch.token, watch.refreshToken)
	values = append(values, watch.registryPasswords...)
	diagnostic = redact.Text(diagnostic, values, "[REDACTED]")
	return diagnosticPrefix(diagnostic, 250)
}

type runtimeDiagnosticError struct {
	cause   error
	message string
}

func (e runtimeDiagnosticError) Error() string      { return e.message }
func (e runtimeDiagnosticError) Unwrap() error      { return e.cause }
func (e runtimeDiagnosticError) Diagnostic() string { return e.message }

func (l *launcher) maskRuntimeError(id string, err error) error {
	if err == nil {
		return nil
	}
	return runtimeDiagnosticError{cause: err, message: l.maskRuntimeDiagnostic(id, runner.Diagnostic(err))}
}

// maxRefusalBytes bounds values repeated in configuration diagnostics.
const maxRefusalBytes = 200

func shorten(text string) string {
	return diagnosticPrefix(text, maxRefusalBytes)
}

func diagnosticPrefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

func quote(text string) string {
	if text == "" {
		return "nothing"
	}
	prefix := shorten(text)
	if len(prefix) == len(text) {
		return strconv.Quote(prefix)
	}
	return fmt.Sprintf("%s and %d bytes more", strconv.Quote(prefix), len(text)-len(prefix))
}
