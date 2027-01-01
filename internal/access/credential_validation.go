package access

import (
	"strings"
	"unicode/utf8"
)

// MaxParameterBytes bounds a parameter's UTF-8 value.
const MaxParameterBytes = 64 << 10

const maxCredentialNameBytes = 200
const maxSecretBytes = 64 << 10

// Bound mistaken uploads without imposing registry-specific naming rules.
const maxRegistryFieldBytes = 512

// Credential names are shared by storage and configuration-file validation.
func validCredentialName(name string) bool {
	return name != "" && len(name) <= maxCredentialNameBytes && strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0) && utf8.ValidString(name)
}

func CheckParameter(name, value string) error {
	if CheckParameterName(name) != nil || len(value) > MaxParameterBytes || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		return ErrInvalidParameter
	}
	return nil
}

func CheckSecret(key, value string) error {
	if CheckSecretName(key) != nil || value == "" || len(value) > maxSecretBytes || !utf8.ValidString(value) {
		return ErrInvalidSecret
	}
	return nil
}

// CheckRegistry rejects invalid credentials without including their values in errors.
// The caller normalizes the host before validation.
func CheckRegistry(host, username, password string) error {
	if err := CheckRegistryAccount(host, username); err != nil {
		return err
	}
	if !validRegistryField(password) {
		return ErrInvalidRegistry
	}
	return nil
}

func CheckParameterName(name string) error {
	if !validCredentialName(name) {
		return ErrInvalidParameter
	}
	return nil
}

func CheckSecretName(name string) error {
	if !validCredentialName(name) {
		return ErrInvalidSecret
	}
	return nil
}

func CheckRegistryAccount(host, username string) error {
	for _, field := range []string{host, username} {
		if !validRegistryField(field) {
			return ErrInvalidRegistry
		}
	}
	if strings.ContainsAny(host, "/ \t") {
		return ErrInvalidRegistry
	}
	return nil
}

func validRegistryField(value string) bool {
	return value != "" && len(value) <= maxRegistryFieldBytes && utf8.ValidString(value) && !strings.ContainsRune(value, 0) && strings.TrimSpace(value) == value
}
