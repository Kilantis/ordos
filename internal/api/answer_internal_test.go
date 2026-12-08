package api

import (
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
)

func TestDefinitionsRefusal_PreservesAllFieldLocations(t *testing.T) {
	failure := translateProjectError(&definitions.Refusal{Faults: []definitions.Fault{
		{Field: "steps[0].name", Want: "an identifier", Got: "Build Thing"},
		{Field: "proof.secret", Want: "a configured name", Got: "missing"},
		{Want: "a mapping", Got: "a sequence"},
	}})
	if failure.ErrorCode != InvalidArgument || len(failure.Details) != 1 {
		t.Fatalf("failure = %+v", failure)
	}
	violations := failure.Details[0].Violations
	if len(violations) != 3 {
		t.Fatalf("violations = %+v", violations)
	}
	for i, field := range []string{"steps[0].name", "proof.secret", ""} {
		if violations[i].Field != field || violations[i].Code != InvalidArgument {
			t.Errorf("violation %d = %+v, want %s", i, violations[i], field)
		}
	}
}
