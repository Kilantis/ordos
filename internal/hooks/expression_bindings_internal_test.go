package hooks

import (
	"reflect"
	"testing"
)

func TestExpression_UserBindingsDoNotCollideWithNilGuards(t *testing.T) {
	program, err := compileExpression(`let read0 = 2; body.value + read0 == 5`, reflect.Bool)
	if err != nil {
		t.Fatal(err)
	}
	value, err := run(program, environment{Body: map[string]any{"value": int64(3)}})
	if err != nil || value != true {
		t.Fatalf("expression = %v, %v; want true", value, err)
	}
}
