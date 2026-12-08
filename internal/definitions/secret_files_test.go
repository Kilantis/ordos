package definitions

import (
	"testing"
)

func TestSecretFileDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		file  SecretFile
		valid bool
	}{
		{"home", SecretFile{Secret: "key", Path: "~/.ssh/key"}, true},
		{"missing secret", SecretFile{Secret: "absent", Path: "key"}, false},
		{"empty path", SecretFile{Secret: "key"}, false},
		{"other home", SecretFile{Secret: "key", Path: "~other/key"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Refusal{}
			checkJobConfig(r, "job", Job{Image: "alpine", Commands: []Command{{Run: new("true")}}, SecretFiles: []SecretFile{tc.file}}, Available{Secrets: []string{"key"}})
			if (r.err() == nil) != tc.valid {
				t.Fatalf("validation: %v", r.err())
			}
		})
	}
}
