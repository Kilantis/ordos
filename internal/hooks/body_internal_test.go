package hooks

import "testing"

func TestReadBody_AcceptedFormats(t *testing.T) {
	// Only a JSON object or an empty body is valid.
	for _, tt := range []struct {
		name  string
		body  string
		valid bool
	}{
		{"object", `{"event":"push"}`, true},
		{"empty", "", true},
		{"whitespace", "  \n\t", true},
		{"list", `["push"]`, false},
		{"string", `"push"`, false},
		{"number", `42`, false},
		{"YAML", "event: push\n", false},
		{"trailing value", `{"a":1} {"b":2}`, false},
		{"incomplete object", `{"a":`, false},
	} {
		_, err := readBody([]byte(tt.body))
		if (err == nil) != tt.valid {
			t.Errorf("%s: valid = %v, want %v; error: %v", tt.name, err == nil, tt.valid, err)
		}
	}
}

func TestReadBody_EmptyObject(t *testing.T) {
	// An empty body must support missing-field expression evaluation.
	fields, err := readBody(nil)
	if err != nil {
		t.Fatalf("read empty body: %v", err)
	}
	if fields == nil || len(fields) != 0 {
		t.Errorf("fields = %v, want non-nil empty map", fields)
	}
}
