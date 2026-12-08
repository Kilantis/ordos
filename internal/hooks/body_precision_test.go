package hooks

import (
	"reflect"
	"testing"
)

func TestBodyExpressionsPreserveLargeIntegerIDs(t *testing.T) {
	body, err := readBody([]byte(`{"id":9007199254740993,"nested":[{"id":9007199254740995}],"fraction":1.25}`))
	if err != nil {
		t.Fatal(err)
	}
	env := environment{Body: body}
	for expression, want := range map[string]any{
		`string(body.id)`:             "9007199254740993",
		`body.id == 9007199254740993`: true,
		`body.id == 9007199254740992`: false,
		`body.nested[0].id`:           int64(9007199254740995),
		`body.fraction + 0.5`:         1.75,
	} {
		program, err := compileExpression(expression, reflect.Invalid)
		if err != nil {
			t.Fatal(err)
		}
		got, err := run(program, env)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v (%T), %v; want %v", expression, got, got, err, want)
		}
	}
	program, err := compileExpression(`body`, reflect.Invalid)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := evaluateBody(trigger{body: program}, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(selected) != `{"fraction":1.25,"id":9007199254740993,"nested":[{"id":9007199254740995}]}` {
		t.Fatal(string(selected))
	}
}

func TestBodyRejectsUnsupportedNumbersInsteadOfRoundingIntegers(t *testing.T) {
	for _, body := range []string{`{"id":9223372036854775808}`, `{"nested":[-9223372036854775809]}`, `{"fraction":1e9999}`} {
		if _, err := readBody([]byte(body)); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}
