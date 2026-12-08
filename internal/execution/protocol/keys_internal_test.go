package protocol

import (
	"strings"
	"testing"
)

func TestCheckKey_LengthLimit(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want string
	}{
		{name: "key at length limit", key: strings.Repeat("a", MaxKeyRunes)},
		{name: "key above length limit", key: strings.Repeat("a", MaxKeyRunes+1), want: "exceeds 120 characters"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckKey(c.key)

			if c.want == "" {
				if err != nil {
					t.Errorf("checkKey rejected valid key: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("checkKey accepted an oversized key")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("checkKey error %q does not contain %q", err, c.want)
			}
		})
	}
}

func TestCheckKey_InvalidCharacters(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{name: "uppercase", key: "Built"},
		{name: "underscore", key: "built_again"},
		{name: "dot", key: "built.tar"},
		{name: "space", key: "what it built"},
		{name: "colon", key: "built:1"},
		{name: "non-ASCII", key: "bâti"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckKey(c.key)

			if err == nil {
				t.Fatalf("checkKey accepted invalid key %q", c.key)
			}
			if !strings.Contains(err.Error(), "lowercase letters, digits and hyphens") {
				t.Errorf("error does not describe the allowed characters: %v", err)
			}
			if !strings.Contains(err.Error(), c.key) {
				t.Errorf("error %q does not identify rejected key %q", err, c.key)
			}
		})
	}
}

// Match the workflow schema's rule that hyphens separate alphanumeric segments.
func TestCheckKey_HyphenPlacement(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		refused bool
	}{
		{name: "leading hyphen", key: "-built", refused: true},
		{name: "trailing hyphen", key: "built-", refused: true},
		{name: "consecutive hyphens", key: "built--again", refused: true},
		{name: "single hyphen", key: "-", refused: true},
		{name: "only hyphens", key: "---", refused: true},
		{name: "hyphen between letters", key: "built-again"},
		{name: "hyphens around digit", key: "built-2-again"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckKey(c.key)

			if !c.refused {
				if err != nil {
					t.Errorf("checkKey rejected valid key %q: %v", c.key, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("checkKey accepted invalid key %q", c.key)
			}
			if !strings.Contains(err.Error(), "hyphens must separate") {
				t.Errorf("error does not describe valid hyphen placement: %v", err)
			}
			if !strings.Contains(err.Error(), c.key) {
				t.Errorf("error %q does not identify rejected key %q", err, c.key)
			}
		})
	}
}

func TestCheckKey_LengthCountsRunes(t *testing.T) {
	// Each rune occupies two bytes, so only a byte-based check would reject
	// this key for length rather than for its alphabet.
	key := strings.Repeat("é", MaxKeyRunes/2+1)

	err := CheckKey(key)

	if err == nil {
		t.Fatal("checkKey accepted a non-ASCII key")
	}
	if !strings.Contains(err.Error(), "lowercase letters, digits and hyphens") {
		t.Errorf("error does not describe the allowed characters: %v", err)
	}
	if strings.Contains(err.Error(), "exceeds") {
		t.Errorf("key below rune limit rejected for length: %v", err)
	}
}

// Length must be checked first because alphabet errors quote the rejected key.
func TestCheckKey_LengthBeforeAlphabet(t *testing.T) {
	key := strings.Repeat("A", 200_000)

	err := CheckKey(key)

	if err == nil {
		t.Fatal("checkKey accepted an oversized key")
	}
	if !strings.Contains(err.Error(), "exceeds 120 characters") {
		t.Errorf("expected length validation before character validation, got %v", err)
	}
	if len(err.Error()) >= len(key) {
		t.Errorf("error has %d bytes, want fewer than the rejected key's %d bytes", len(err.Error()), len(key))
	}
}
