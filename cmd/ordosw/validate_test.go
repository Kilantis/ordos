package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReadValidationKnowledge(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"JSON", `{"reply":"ok","n":9007199254740993}`, true},
		{"YAML", "reply: ok\nn: 9007199254740993\n", true},
		{"null", "null", true},
		{"duplicate JSON", `{"a":1,"a":2}`, false},
		{"duplicate YAML", "a: 1\na: 2", false},
		{"multiple documents", "a: 1\n---\na: 2", false},
		{"trailing JSON", `{} {}`, false},
		{"non-string key", "1: value", false},
		{"nonfinite", "value: .inf", false},
		{"empty", "", false},
		{"alias cycle", "a: &a [*a]", false},
		{"merge key", "a: &a {x: 1}\nb: {<<: *a}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := readValidationDocument(strings.NewReader(tc.input))
			if (err == nil) != tc.valid {
				t.Fatalf("value=%v err=%v", value, err)
			}
			if tc.name == "JSON" || tc.name == "YAML" {
				if n := value.(map[string]any)["n"]; n != json.Number("9007199254740993") {
					t.Fatalf("lost integer precision: %v", n)
				}
			}
		})
	}
}

func TestValidationNumbersKeepPrecision(t *testing.T) {
	for _, number := range []string{"123456789012345678901234567890", "9007199254740993.1", "1.00000000000000000001"} {
		value, err := readValidationDocument(strings.NewReader("number: " + number))
		if err != nil {
			t.Fatal(err)
		}
		if value.(map[string]any)["number"] != json.Number(number) {
			t.Fatalf("lost precision: %v", value)
		}
	}
}

func TestValidationYAMLNumberNotation(t *testing.T) {
	for input, want := range map[string]string{".5": "0.5", "1.": "1.0", "09": "9", "00.9": "0.9", "0x10": "16", "0o10": "8", "+2": "2"} {
		value, err := readValidationDocument(strings.NewReader(input))
		if err != nil || value != json.Number(want) {
			t.Fatalf("%s: %v, %v", input, value, err)
		}
	}
}
