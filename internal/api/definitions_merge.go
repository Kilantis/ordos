package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"code.kilantis.com/ordos/internal/definitions"
)

// MergeConflict identifies a value changed differently in the draft and the published version.
type MergeConflict struct {
	Path []any `json:"path" doc:"Place in the definitions: object keys, {\"step\": name} for a step of a workflow's steps, or [\"assets\", key] for an asset file."`
	// Absent values are omitted.
	Base   any  `json:"base,omitempty" doc:"Value in the version the draft started from; for an asset, its etag and mode."`
	Mine   any  `json:"mine,omitempty" doc:"Value in the draft; for an asset, its etag and mode."`
	Theirs any  `json:"theirs,omitempty" doc:"Value in the version the draft updates from; for an asset, its etag and mode."`
	Order  bool `json:"order,omitempty" doc:"Both sides reordered the steps at path differently; the values are the step names in order."`
}

// MergeResolution settles one conflict.
type MergeResolution struct {
	Path []any  `json:"path" doc:"Path of the conflict, as the conflict states it."`
	Take string `json:"take" enum:"mine,theirs" doc:"mine keeps the draft's value, theirs takes the version's."`
}

// MergeConflictsError refuses an update whose conflicts are not all settled.
type MergeConflictsError struct {
	Conflicts []MergeConflict
}

func (e *MergeConflictsError) Error() string {
	return fmt.Sprintf("the update has %d unresolved conflicts: settle each one with mine or theirs", len(e.Conflicts))
}

// PathKey identifies a conflict path for matching resolutions.
func PathKey(path []any) string {
	encoded, _ := json.Marshal(path)
	return string(encoded)
}

// MergeDefinitions merges three ways the definitions a draft started from
// (base), the draft's (mine) and those of the version it updates from
// (theirs). Objects merge field by field; a workflow's steps are matched by
// name, jobs, prompts, variables, experiments and trigger definitions by their key, and
// every other list is one value. On a conflict, the result keeps mine.
func MergeDefinitions(base, mine, theirs Definitions) (Definitions, []MergeConflict, error) {
	values := make([]any, 3)
	for index, defs := range []Definitions{base, mine, theirs} {
		value, err := toValue(defs)
		if err != nil {
			return Definitions{}, nil, err
		}
		values[index] = value
	}
	var conflicts []MergeConflict
	merged := mergeValue(values[0], values[1], values[2], []any{}, &conflicts)
	result, err := fromValue(merged)
	return result, conflicts, err
}

// TakeTheirs copies into merged the value the conflict names in theirs, or
// removes it when theirs has none.
func TakeTheirs(merged, theirs Definitions, conflict MergeConflict) (Definitions, error) {
	target, err := toValue(merged)
	if err != nil {
		return Definitions{}, err
	}
	source, err := toValue(theirs)
	if err != nil {
		return Definitions{}, err
	}
	return fromValue(takeValue(target, source, conflict))
}

func toValue(defs Definitions) (any, error) {
	encoded, err := json.Marshal(defs)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var value any
	err = decoder.Decode(&value)
	return value, err
}

func fromValue(value any) (Definitions, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return Definitions{}, err
	}
	var defs Definitions
	if err := json.Unmarshal(encoded, &defs); err != nil {
		return Definitions{}, err
	}
	if defs.Workflows == nil {
		defs.Workflows = map[string]WorkflowSpec{}
	}
	if defs.Triggers == nil {
		defs.Triggers = map[string]definitions.EndpointDeclaration{}
	}
	return defs, nil
}

// sameValue compares decoded JSON, an absent value equal to null.
func sameValue(left, right any) bool {
	switch l := left.(type) {
	case nil:
		return right == nil
	case []any:
		r, ok := right.([]any)
		if !ok || len(l) != len(r) {
			return false
		}
		for i := range l {
			if !sameValue(l[i], r[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		r, ok := right.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range l {
			if !sameValue(value, r[key]) {
				return false
			}
		}
		for key, value := range r {
			if _, ok := l[key]; !ok && value != nil {
				return false
			}
		}
		return true
	default:
		return left == right
	}
}

func field(value any, key string) any {
	if record, ok := value.(map[string]any); ok {
		return record[key]
	}
	return nil
}

func isStepList(path []any) bool {
	return len(path) == 3 && path[0] == "workflows" && path[2] == "steps"
}

func stepName(step any) string {
	name, _ := field(step, "name").(string)
	return name
}

func appendPath(path []any, part any) []any {
	return append(slices.Clip(path), part)
}

func mergeValue(base, mine, theirs any, path []any, conflicts *[]MergeConflict) any {
	if sameValue(mine, theirs) {
		return mine
	}
	if sameValue(base, mine) {
		return theirs
	}
	if sameValue(base, theirs) {
		return mine
	}
	baseList, baseIsList := base.([]any)
	mineList, mineIsList := mine.([]any)
	theirList, theirIsList := theirs.([]any)
	if isStepList(path) && mineIsList && theirIsList && (base == nil || baseIsList) {
		if steps, ok := mergeSteps(baseList, mineList, theirList, path, conflicts); ok {
			return steps
		}
	}
	mineRecord, mineIsRecord := mine.(map[string]any)
	theirRecord, theirIsRecord := theirs.(map[string]any)
	baseRecord, baseIsRecord := base.(map[string]any)
	if mineIsRecord && theirIsRecord && (base == nil || baseIsRecord) {
		result := map[string]any{}
		keys := map[string]bool{}
		for _, record := range []map[string]any{theirRecord, mineRecord, baseRecord} {
			for key := range record {
				keys[key] = true
			}
		}
		for key := range keys {
			if value := mergeValue(baseRecord[key], mineRecord[key], theirRecord[key], appendPath(path, key), conflicts); value != nil {
				result[key] = value
			}
		}
		return result
	}
	*conflicts = append(*conflicts, MergeConflict{Path: path, Base: base, Mine: mine, Theirs: theirs})
	return mine
}

// mergeSteps merges steps by name, then takes the order one side changed.
// It reports false when a side repeats a step name: the list is then one value.
func mergeSteps(base, mine, theirs []any, path []any, conflicts *[]MergeConflict) ([]any, bool) {
	named := func(list []any) (map[string]any, bool) {
		steps := make(map[string]any, len(list))
		for _, step := range list {
			if _, repeated := steps[stepName(step)]; repeated {
				return nil, false
			}
			steps[stepName(step)] = step
		}
		return steps, true
	}
	before, okBefore := named(base)
	local, okLocal := named(mine)
	other, okOther := named(theirs)
	if !okBefore || !okLocal || !okOther {
		return nil, false
	}
	var names []string
	seen := map[string]bool{}
	for _, list := range [][]any{theirs, mine, base} {
		for _, step := range list {
			if name := stepName(step); !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	result := map[string]any{}
	for _, name := range names {
		if step := mergeValue(before[name], local[name], other[name], appendPath(path, map[string]any{"step": name}), conflicts); step != nil {
			result[name] = step
		}
	}

	// The relative order of the steps all three versions keep.
	kept := func(list []any) []string {
		var order []string
		for _, step := range list {
			name := stepName(step)
			_, inResult := result[name]
			_, inBefore := before[name]
			_, inLocal := local[name]
			_, inOther := other[name]
			if inResult && inBefore && inLocal && inOther {
				order = append(order, name)
			}
		}
		return order
	}
	baseOrder, mineOrder, theirOrder := kept(base), kept(mine), kept(theirs)
	var order []string
	switch {
	case slices.Equal(mineOrder, theirOrder) || slices.Equal(theirOrder, baseOrder):
		order = slices.Clone(mineOrder)
	case slices.Equal(mineOrder, baseOrder):
		order = slices.Clone(theirOrder)
	default:
		order = slices.Clone(mineOrder)
		*conflicts = append(*conflicts, MergeConflict{Path: path, Base: stringsValue(baseOrder), Mine: stringsValue(mineOrder), Theirs: stringsValue(theirOrder), Order: true})
	}
	// Each other step goes after the step that precedes it on its side.
	for _, side := range [][]any{mine, theirs} {
		sideNames := make([]string, len(side))
		for at, step := range side {
			sideNames[at] = stepName(step)
		}
		for at, name := range sideNames {
			if _, inResult := result[name]; !inResult || slices.Contains(order, name) {
				continue
			}
			previous := at - 1
			for previous >= 0 && !slices.Contains(order, sideNames[previous]) {
				previous--
			}
			position := 0
			if previous >= 0 {
				position = slices.Index(order, sideNames[previous]) + 1
			}
			order = slices.Insert(order, position, name)
		}
	}
	steps := make([]any, 0, len(order))
	for _, name := range order {
		steps = append(steps, result[name])
	}
	return steps, true
}

func stringsValue(names []string) []any {
	values := make([]any, len(names))
	for at, name := range names {
		values[at] = name
	}
	return values
}

// valueAt returns the value at path, nil when absent.
func valueAt(value any, path []any) any {
	for _, part := range path {
		switch part := part.(type) {
		case string:
			value = field(value, part)
		case map[string]any:
			name, _ := part["step"].(string)
			list, _ := value.([]any)
			value = nil
			for _, step := range list {
				if stepName(step) == name {
					value = step
					break
				}
			}
		default:
			return nil
		}
		if value == nil {
			return nil
		}
	}
	return value
}

func stepOrder(value any, path []any) []string {
	list, _ := valueAt(value, path).([]any)
	names := make([]string, len(list))
	for at, step := range list {
		names[at] = stepName(step)
	}
	return names
}

// takeValue copies the value the conflict names from source into target, or
// removes it when source has none. A step goes back after the step preceding
// it in source; an order conflict takes the order of source. Nothing changes
// when the place no longer exists in target.
func takeValue(target, source any, conflict MergeConflict) any {
	path := conflict.Path
	if len(path) == 0 {
		return source
	}
	if conflict.Order {
		if steps, ok := valueAt(target, path).([]any); ok {
			reorder(steps, stepOrder(source, path))
		}
		return target
	}
	parentPath := path[:len(path)-1]
	parent := valueAt(target, parentPath)
	value := valueAt(source, path)
	switch last := path[len(path)-1].(type) {
	case string:
		record, ok := parent.(map[string]any)
		if !ok {
			return target
		}
		if value == nil {
			delete(record, last)
		} else {
			record[last] = value
		}
	case map[string]any:
		name, _ := last["step"].(string)
		steps, ok := parent.([]any)
		if !ok {
			return target
		}
		at := slices.IndexFunc(steps, func(step any) bool { return stepName(step) == name })
		switch {
		case value == nil && at >= 0:
			steps = slices.Delete(steps, at, at+1)
		case value == nil:
		case at >= 0:
			steps[at] = value
		default:
			names := stepOrder(source, parentPath)
			position := 0
			if index := slices.Index(names, name); index > 0 {
				previous := names[index-1]
				after := slices.IndexFunc(steps, func(step any) bool { return stepName(step) == previous })
				if after < 0 {
					position = len(steps)
				} else {
					position = after + 1
				}
			}
			steps = slices.Insert(steps, position, value)
		}
		setAt(target, parentPath, steps)
	}
	return target
}

// setAt replaces the value at path, whose parent exists in target.
func setAt(target any, path []any, value any) {
	if len(path) == 0 {
		return
	}
	parent := valueAt(target, path[:len(path)-1])
	switch last := path[len(path)-1].(type) {
	case string:
		if record, ok := parent.(map[string]any); ok {
			record[last] = value
		}
	case map[string]any:
		name, _ := last["step"].(string)
		if steps, ok := parent.([]any); ok {
			if at := slices.IndexFunc(steps, func(step any) bool { return stepName(step) == name }); at >= 0 {
				steps[at] = value
			}
		}
	}
}

// reorder puts the named steps in the given order, in the places they occupy.
func reorder(steps []any, names []string) {
	var places []int
	for at, step := range steps {
		if slices.Contains(names, stepName(step)) {
			places = append(places, at)
		}
	}
	var moved []any
	for _, name := range names {
		if at := slices.IndexFunc(steps, func(step any) bool { return stepName(step) == name }); at >= 0 {
			moved = append(moved, steps[at])
		}
	}
	for index, place := range places {
		if index < len(moved) {
			steps[place] = moved[index]
		}
	}
}
