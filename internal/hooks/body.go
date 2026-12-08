package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// wantedBody is shared by all body validation errors.
const wantedBody = "a JSON object or an empty body"

// readBody accepts one JSON object or an empty body. Empty bodies become empty
// objects so expressions can handle absent fields consistently.
func readBody(body []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return map[string]any{}, nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, Fault{Field: "body", Want: wantedBody, Got: "invalid JSON: " + oneLine(err)}
	}
	// Reject trailing values so expressions evaluate the complete recorded body.
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, Fault{Field: "body", Want: wantedBody, Got: "trailing content after the JSON value"}
	}
	// JSON null is not an object; report it explicitly instead of as a missing field.
	if value == nil {
		return nil, Fault{Field: "body", Want: wantedBody, Got: "null"}
	}
	fields, ok := value.(map[string]any)
	if !ok {
		return nil, Fault{Field: "body", Want: wantedBody, Got: describe(value)}
	}
	if err := decodeNumbers(fields); err != nil {
		return nil, Fault{Field: "body", Want: "integers within the signed 64-bit range and finite decimal numbers", Got: err.Error()}
	}
	return fields, nil
}

// Expressions use native numbers. Preserve integer IDs without routing them
// through float64, which rounds distinct values beyond 2^53 to the same number.
func decodeNumbers(value any) error {
	convert := func(value any) (any, error) {
		if number, ok := value.(json.Number); ok {
			if !strings.ContainsAny(string(number), ".eE") {
				integer, err := number.Int64()
				if err != nil {
					return nil, errors.New("integer is outside the signed 64-bit range")
				}
				return integer, nil
			}
			decimal, err := number.Float64()
			if err != nil {
				return nil, errors.New("decimal is outside the supported range")
			}
			return decimal, nil
		}
		return value, decodeNumbers(value)
	}
	switch container := value.(type) {
	case map[string]any:
		for key, value := range container {
			number, err := convert(value)
			if err != nil {
				return err
			}
			container[key] = number
		}
	case []any:
		for index, value := range container {
			number, err := convert(value)
			if err != nil {
				return err
			}
			container[index] = number
		}
	}
	return nil
}

// oneLine collapses whitespace so errors fit in hook history list entries.
func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}
