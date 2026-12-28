package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// Object is a JSON object that keeps the order of its keys, which declarations
// shown in order rely on.
type Object struct {
	keys   []string
	values map[string]any
}

// Set gives a key its value, last when the key is new.
func (o *Object) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, exists := o.values[key]; !exists {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Remove deletes a key.
func (o *Object) Remove(key string) {
	delete(o.values, key)
	o.keys = slices.DeleteFunc(o.keys, func(one string) bool { return one == key })
}

// Keys lists the keys in order.
func (o Object) Keys() []string { return o.keys }

// Raw returns the value of a key read by ReadObject, nil when absent.
func (o Object) Raw(key string) json.RawMessage {
	raw, _ := o.values[key].(json.RawMessage)
	return raw
}

func (o Object) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for index, key := range o.keys {
		if index > 0 {
			out.WriteByte(',')
		}
		// The encoder of the whole document decides whether to escape <, > and &.
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(key); err != nil {
			return nil, err
		}
		out.WriteByte(':')
		if err := encoder.Encode(o.values[key]); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// ReadObject reads a JSON object, its values left as JSON.
func ReadObject(raw json.RawMessage) (Object, error) {
	object := Object{values: map[string]any{}}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return object, errors.New("not an object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return object, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return object, err
		}
		object.Set(key.(string), value)
	}
	return object, nil
}

// Patch changes in current the fields patch declares, as a JSON merge patch
// (RFC 7396): objects merge field by field, null removes a field, and any other
// value replaces the current one.
func Patch(current, patch json.RawMessage) (json.RawMessage, error) {
	declared, err := ReadObject(patch)
	if err != nil {
		return patch, nil
	}
	result, err := ReadObject(current)
	if err != nil {
		result = Object{}
	}
	for _, key := range declared.Keys() {
		value := declared.Raw(key)
		if string(value) == "null" {
			result.Remove(key)
			continue
		}
		merged, err := Patch(result.Raw(key), value)
		if err != nil {
			return nil, err
		}
		result.Set(key, merged)
	}
	return json.Marshal(result)
}
