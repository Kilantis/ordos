package definitions_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
)

func TestCheckVersionName(t *testing.T) {
	for _, name := range []string{"", "Cypress 15", strings.Repeat("é", definitions.MaxVersionNameRunes)} {
		if err := definitions.CheckVersionName(name); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	for _, name := range []string{strings.Repeat("a", definitions.MaxVersionNameRunes+1), "two\nlines", " padded", "padded ", "\xff"} {
		var refusal *definitions.Refusal
		if err := definitions.CheckVersionName(name); !errors.As(err, &refusal) || refusal.Faults[0].Field != "name" {
			t.Errorf("name %q: got %v, want a refusal of the name", name, err)
		}
	}
}

func TestCheckVersionMetadata_AcceptsTheLimits(t *testing.T) {
	metadata := map[string]string{
		"ticket":                "FAC-12",
		"git.commit":            "0123456789abcdef0123456789abcdef01234567",
		"note_1":                "Corrige l'étape de revue",
		strings.Repeat("k", 64): strings.Repeat("v", 512),
	}
	for index := len(metadata); index < definitions.MaxVersionMetadataEntries; index++ {
		metadata[fmt.Sprintf("key-%d", index)] = "value"
	}
	if err := definitions.CheckVersionMetadata(metadata); err != nil {
		t.Fatalf("metadata at the limits refused: %v", err)
	}
	if err := definitions.CheckVersionMetadata(nil); err != nil {
		t.Fatalf("absent metadata refused: %v", err)
	}
}

func TestCheckVersionMetadata_RefusesEachViolation(t *testing.T) {
	tooMany := map[string]string{}
	for index := range definitions.MaxVersionMetadataEntries + 1 {
		tooMany[fmt.Sprintf("key-%d", index)] = "value"
	}
	for _, test := range []struct {
		name     string
		metadata map[string]string
		field    string
	}{
		{"too many entries", tooMany, "metadata"},
		{"uppercase key", map[string]string{"Ticket": "FAC-12"}, "metadata"},
		{"key starting with a dot", map[string]string{".ticket": "FAC-12"}, "metadata"},
		{"key with a space", map[string]string{"my ticket": "FAC-12"}, "metadata"},
		{"empty key", map[string]string{"": "FAC-12"}, "metadata"},
		{"long key", map[string]string{strings.Repeat("k", 65): "FAC-12"}, "metadata"},
		{"empty value", map[string]string{"ticket": ""}, "metadata.ticket"},
		{"long value", map[string]string{"ticket": strings.Repeat("v", 513)}, "metadata.ticket"},
		{"line break", map[string]string{"ticket": "FAC-12\nFAC-13"}, "metadata.ticket"},
		{"invalid UTF-8", map[string]string{"ticket": "\xff"}, "metadata.ticket"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := definitions.CheckVersionMetadata(test.metadata)
			var refusal *definitions.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("got %v, want a refusal", err)
			}
			fields := make([]string, 0, len(refusal.Faults))
			for _, fault := range refusal.Faults {
				fields = append(fields, fault.Field)
			}
			if !slices.Equal(fields, []string{test.field}) {
				t.Fatalf("faults on %q, want one on %q: %v", fields, test.field, err)
			}
		})
	}
}
