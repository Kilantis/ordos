package configfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/execution"
	"gopkg.in/yaml.v3"
)

// Store is ordos configuration files describe. A nil part makes its
// subject unavailable.
type Store struct {
	Parameters Parameters
	Secrets    Secrets
	Registries Registries
	Prices     Prices
	Settings   Settings
}

type Parameters interface {
	ListParameters(context.Context, access.CredentialQuery) ([]access.ParameterMetadata, error)
	GetParameter(context.Context, string) (access.Parameter, error)
	PutParameter(ctx context.Context, name, value, actor string, allowMissing bool) error
	DeleteParameter(ctx context.Context, name string) error
}

type Secrets interface {
	ListSecrets(context.Context, access.CredentialQuery) ([]access.SecretMetadata, error)
	PutSecret(ctx context.Context, key, value string, allowMissing bool) error
	DeleteSecret(ctx context.Context, key string) error
}

type Registries interface {
	ListRegistries(context.Context, access.CredentialQuery) ([]access.RegistryMetadata, error)
	PutRegistry(ctx context.Context, host, username, password string, allowMissing bool) error
	DeleteRegistry(ctx context.Context, host string) error
}

type Prices interface {
	ListModelPrices(ctx context.Context, after string, limit int) ([]execution.ModelPrice, error)
	PutModelPrice(ctx context.Context, price execution.ModelPrice, allowMissing bool) error
	DeleteModelPrice(ctx context.Context, name string) error
}

type Settings interface {
	Get(context.Context) (configuration.Settings, error)
	Patch(context.Context, configuration.Patch) (configuration.Settings, error)
}

// available reports whether the store holds a subject.
func (s Store) available(kind string) bool {
	switch kind {
	case ParametersKind:
		return s.Parameters != nil
	case SecretsKind:
		return s.Secrets != nil
	case RegistriesKind:
		return s.Registries != nil
	case PricesKind:
		return s.Prices != nil
	default:
		return s.Settings != nil
	}
}

const pageSize = 200

// The changes a sync reports for an entry or a setting.
const (
	Created   = "created"
	Updated   = "updated"
	Unchanged = "unchanged"
	Removed   = "removed"
	// Sent is a secret or registry password written again: its stored value
	// cannot be read back to compare.
	Sent = "sent"
	// Kept is a declared entry without a value, which ordos already has.
	Kept = "kept"
)

// Change is one entry or setting of a sync. A setting's name is its dotted
// path, and Before and After give its values.
type Change struct {
	Subject string `json:"subject" doc:"parameters, secrets, registries, prices, execution, indexing or audit."`
	Name    string `json:"name" doc:"Entry name, or the dotted path of a setting."`
	Change  string `json:"change" enum:"created,updated,unchanged,removed,sent,kept"`
	Before  string `json:"before,omitempty" doc:"A setting's current value; unset when it has none."`
	After   string `json:"after,omitempty" doc:"A setting's declared value; unset when it has none."`
}

// path is the path of what changed in the API.
func (c Change) path() string {
	switch c.Subject {
	case ParametersKind, SecretsKind, RegistriesKind:
		return "/" + c.Subject + "/" + c.Name
	case PricesKind:
		return "/models/" + c.Name
	}
	return "/settings"
}

// Missing is a declared entry whose value was found neither in the values
// sent nor in ordos.
type Missing struct {
	Subject string `json:"subject"`
	Name    string `json:"name"`
	Problem string `json:"problem"`
}

// Plan is what a sync changes, computed from the files and the project's
// current configuration.
type Plan struct {
	Changes []Change
	Missing []Missing
	// Subjects are the subjects the files select.
	Subjects []string
	steps    []func(context.Context) error
}

// Request selects what a sync reads and how it applies it.
type Request struct {
	Files  map[string][]byte
	Values Values
	// Replace removes the entries of each selected subject its file does not
	// declare and resets its undeclared settings.
	Replace bool
	Ignore  Ignore
	Actor   string
}

// Writes returns the changes that will actually run, in application order.
func (p *Plan) Writes() []Change {
	var writes []Change
	for at, step := range p.steps {
		if step != nil {
			writes = append(writes, p.Changes[at])
		}
	}
	return writes
}

// Apply makes the plan's changes in order, stopping at the first failure.
// It refuses a plan with missing values.
func (p *Plan) Apply(ctx context.Context) error {
	if len(p.Missing) > 0 {
		return errors.New("values are missing; nothing changed")
	}
	for at, step := range p.steps {
		if step == nil {
			continue
		}
		change := p.Changes[at]
		if err := step(ctx); err != nil {
			return fmt.Errorf("%s %s: %w", change.Subject, change.Name, err)
		}
		audit.Changed(ctx, change.path())
	}
	return nil
}

func (p *Plan) add(change Change, step func(context.Context) error) {
	p.Changes = append(p.Changes, change)
	p.steps = append(p.steps, step)
}

// Selected lists the subjects configuration files select, ignored ones aside.
func Selected(contents map[string][]byte, ignored Ignore) ([]string, error) {
	files, err := readFiles(contents)
	if err != nil {
		return nil, err
	}
	var subjects []string
	for _, one := range Subjects {
		if files[one.Kind] != nil && !ignored.Whole(one.Kind) {
			subjects = append(subjects, one.Kind)
		}
	}
	return subjects, nil
}

// NewPlan reads configuration files and compares them with the store. Problems
// in the files are an *Error listing each.
func NewPlan(ctx context.Context, store Store, request Request) (*Plan, error) {
	files, err := readFiles(request.Files)
	if err != nil {
		return nil, err
	}
	plan := &Plan{}
	for _, one := range Subjects {
		read := files[one.Kind]
		if read == nil || request.Ignore.Whole(one.Kind) {
			continue
		}
		if !store.available(one.Kind) {
			return nil, &Error{Problems: []string{fmt.Sprintf("%s: this project has no %s", read.name, one.Kind)}}
		}
		plan.Subjects = append(plan.Subjects, one.Kind)
		switch one.Kind {
		case PricesKind:
			err = planPrices(ctx, store.Prices, read, request, plan)
		case ExecutionKind, IndexingKind, LifecycleKind, AuditKind:
			continue
		default:
			err = planEntries(ctx, store, read, request, plan)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := planSettings(ctx, store.Settings, files, request, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// stored is an entry of ordos: a parameter, a secret or a registry.
type stored struct {
	name, username string
	updatedAt      time.Time
}

func listEntries(ctx context.Context, store Store, kind string) (map[string]stored, error) {
	entries := map[string]stored{}
	query := access.CredentialQuery{Limit: pageSize}
	for {
		var names []stored
		switch kind {
		case ParametersKind:
			listed, err := store.Parameters.ListParameters(ctx, query)
			if err != nil {
				return nil, err
			}
			for _, one := range listed {
				names = append(names, stored{name: one.Name})
			}
		case SecretsKind:
			listed, err := store.Secrets.ListSecrets(ctx, query)
			if err != nil {
				return nil, err
			}
			for _, one := range listed {
				names = append(names, stored{name: one.Key, updatedAt: one.UpdatedAt})
			}
		case RegistriesKind:
			listed, err := store.Registries.ListRegistries(ctx, query)
			if err != nil {
				return nil, err
			}
			for _, one := range listed {
				names = append(names, stored{name: one.Host, username: one.Username, updatedAt: one.UpdatedAt})
			}
		}
		for _, one := range names {
			entries[one.name] = one
		}
		if len(names) < pageSize {
			return entries, nil
		}
		query.After = names[len(names)-1].name
	}
}

// planEntries plans a parameters, secrets or registries file. A declared entry
// without a value is kept when ordos has it, and missing otherwise.
func planEntries(ctx context.Context, store Store, read *file, request Request, plan *Plan) error {
	declared, err := readEntries(read)
	if err != nil {
		return &Error{Problems: []string{read.name + ": " + err.Error()}}
	}
	kind := read.kind
	existing, err := listEntries(ctx, store, kind)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	var problems []string
	for _, one := range declared {
		names[one.name] = true
		if request.Ignore.entry(kind, one.name) {
			continue
		}
		var invalid error
		switch kind {
		case ParametersKind:
			invalid = access.CheckParameterName(one.name)
		case SecretsKind:
			invalid = access.CheckSecretName(one.name)
		case RegistriesKind:
			invalid = access.CheckRegistryAccount(one.name, one.username)
		}
		if invalid != nil {
			problems = append(problems, fmt.Sprintf("%s: entry %q: %v", read.name, one.name, invalid))
			continue
		}
		value, found := request.Values.resolve(one.source)
		current, exists := existing[one.name]
		if !found {
			switch {
			case !exists:
				plan.Missing = append(plan.Missing, Missing{Subject: kind, Name: one.name, Problem: "no value in " + one.source.describe()})
			case kind == RegistriesKind && current.username != one.username:
				plan.Missing = append(plan.Missing, Missing{Subject: kind, Name: one.name, Problem: "the username changes, which needs the password in " + one.source.describe()})
			default:
				plan.add(Change{Subject: kind, Name: one.name, Change: Kept}, nil)
			}
			continue
		}
		problem, err := planEntry(ctx, store, kind, one, value, exists, request.Actor, plan)
		if err != nil {
			return err
		}
		if problem != "" {
			problems = append(problems, read.name+": "+problem)
		}
	}
	if len(problems) > 0 {
		return &Error{Problems: problems}
	}
	if request.Replace {
		for _, name := range slices.Sorted(maps.Keys(existing)) {
			if names[name] || request.Ignore.entry(kind, name) {
				continue
			}
			plan.add(Change{Subject: kind, Name: name, Change: Removed}, func(ctx context.Context) error {
				switch kind {
				case ParametersKind:
					return store.Parameters.DeleteParameter(ctx, name)
				case SecretsKind:
					return store.Secrets.DeleteSecret(ctx, name)
				default:
					return store.Registries.DeleteRegistry(ctx, name)
				}
			})
		}
	}
	return nil
}

// planEntry plans writing one declared entry whose value was found, returning
// a problem with the value. A parameter is compared with the project's value;
// a secret or registry password cannot be read back, so it is sent each time.
func planEntry(ctx context.Context, store Store, kind string, one entry, value string, exists bool, actor string, plan *Plan) (string, error) {
	name := one.name
	created := func(updated string) string {
		if exists {
			return updated
		}
		return Created
	}
	switch kind {
	case ParametersKind:
		if err := access.CheckParameter(name, value); err != nil {
			return fmt.Sprintf("parameter %q: %v", name, err), nil
		}
		if exists {
			current, err := store.Parameters.GetParameter(ctx, name)
			if err != nil {
				return "", err
			}
			if current.Value == value {
				plan.add(Change{Subject: kind, Name: name, Change: Unchanged}, nil)
				return "", nil
			}
		}
		plan.add(Change{Subject: kind, Name: name, Change: created(Updated)}, func(ctx context.Context) error {
			return store.Parameters.PutParameter(ctx, name, value, actor, true)
		})
	case SecretsKind:
		if err := access.CheckSecret(name, value); err != nil {
			return fmt.Sprintf("secret %q: %v", name, err), nil
		}
		plan.add(Change{Subject: kind, Name: name, Change: created(Sent)}, func(ctx context.Context) error {
			return store.Secrets.PutSecret(ctx, name, value, true)
		})
	default:
		// A password file usually ends with a newline, which the registry
		// would refuse.
		password := strings.TrimRight(value, "\r\n")
		if err := access.CheckRegistry(name, one.username, password); err != nil {
			return fmt.Sprintf("registry %q: %v", name, err), nil
		}
		plan.add(Change{Subject: kind, Name: name, Change: created(Sent)}, func(ctx context.Context) error {
			return store.Registries.PutRegistry(ctx, name, one.username, password, true)
		})
	}
	return "", nil
}

// readPrices reads the models of a prices file: each has a currency and the
// price per million tokens of each category.
func readPrices(read *file) ([]execution.ModelPrice, error) {
	node := read.fields["models"]
	if node == nil || node.Tag == "!!null" {
		return nil, nil
	}
	if node.Kind != yaml.MappingNode {
		return nil, errors.New("models maps model names to their prices")
	}
	var prices []execution.ModelPrice
	seen := map[string]bool{}
	for at := 0; at+1 < len(node.Content); at += 2 {
		name, value := node.Content[at].Value, node.Content[at+1]
		if seen[name] {
			return nil, fmt.Errorf("model %s is declared twice", name)
		}
		seen[name] = true
		price := execution.ModelPrice{Model: name, Prices: map[string]string{}}
		if value.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("model %s states its currency and prices", name)
		}
		for field := 0; field+1 < len(value.Content); field += 2 {
			key, content := value.Content[field].Value, value.Content[field+1]
			switch {
			case key == "currency" && content.Kind == yaml.ScalarNode:
				price.Currency = content.Value
			case key == "prices" && content.Kind == yaml.MappingNode:
				for item := 0; item+1 < len(content.Content); item += 2 {
					if content.Content[item+1].Kind != yaml.ScalarNode {
						return nil, fmt.Errorf("model %s: a price is a decimal number", name)
					}
					price.Prices[content.Content[item].Value] = content.Content[item+1].Value
				}
			default:
				return nil, fmt.Errorf("model %s: a model has currency and prices", name)
			}
		}
		if err := price.Check(); err != nil {
			return nil, fmt.Errorf("model %s: %w", name, err)
		}
		prices = append(prices, price)
	}
	return prices, nil
}

func listPrices(ctx context.Context, store Prices) (map[string]execution.ModelPrice, error) {
	prices := map[string]execution.ModelPrice{}
	after := ""
	for {
		listed, err := store.ListModelPrices(ctx, after, pageSize)
		if err != nil {
			return nil, err
		}
		for _, price := range listed {
			prices[price.Model] = price
		}
		if len(listed) < pageSize {
			return prices, nil
		}
		after = listed[len(listed)-1].Model
	}
}

// planPrices plans a prices file: each declared model takes its currency and
// prices; with replace, the other models lose their tariff.
func planPrices(ctx context.Context, store Prices, read *file, request Request, plan *Plan) error {
	declared, err := readPrices(read)
	if err != nil {
		return &Error{Problems: []string{read.name + ": " + err.Error()}}
	}
	existing, err := listPrices(ctx, store)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, price := range declared {
		names[price.Model] = true
		if request.Ignore.entry(PricesKind, price.Model) {
			continue
		}
		current, exists := existing[price.Model]
		if exists && current.Currency == price.Currency && maps.Equal(current.Prices, price.Prices) {
			plan.add(Change{Subject: PricesKind, Name: price.Model, Change: Unchanged}, nil)
			continue
		}
		change := Created
		if exists {
			change = Updated
		}
		plan.add(Change{Subject: PricesKind, Name: price.Model, Change: change}, func(ctx context.Context) error {
			return store.PutModelPrice(ctx, price, true)
		})
	}
	if request.Replace {
		for _, name := range slices.Sorted(maps.Keys(existing)) {
			if names[name] || request.Ignore.entry(PricesKind, name) {
				continue
			}
			plan.add(Change{Subject: PricesKind, Name: name, Change: Removed}, func(ctx context.Context) error {
				return store.DeleteModelPrice(ctx, name)
			})
		}
	}
	return nil
}

// planSettings plans the runtime settings files as one settings patch,
// applied to the current settings to report each changed field.
func planSettings(ctx context.Context, store Settings, files map[string]*file, request Request, plan *Plan) error {
	defaults, err := jsonObject(configuration.Defaults())
	if err != nil {
		return err
	}
	patch := map[string]any{}
	selected := map[string]bool{}
	for _, kind := range settingsKinds {
		read := files[kind]
		if read == nil || request.Ignore.Whole(kind) {
			continue
		}
		selected[kind] = true
		declared := map[string]any{}
		fields, _ := defaults[kind].(map[string]any)
		for _, key := range read.order {
			_, found := defaults[key]
			if holdsOneSetting(kind) {
				_, found = fields[key]
			} else if SettingsSubject(key) != kind {
				found = false
			}
			if !found {
				return &Error{Problems: []string{fmt.Sprintf("%s: unknown field %q in an %s file", read.name, key, kind)}}
			}
			var value any
			if err := read.fields[key].Decode(&value); err != nil {
				return &Error{Problems: []string{fmt.Sprintf("%s: %s: %v", read.name, key, err)}}
			}
			declared[key] = value
		}
		if holdsOneSetting(kind) {
			declared = map[string]any{kind: declared}
		}
		part := declared
		if request.Replace {
			part = map[string]any{}
			for key, value := range defaults {
				if SettingsSubject(key) == kind {
					part[key] = value
				}
			}
			if kind == ExecutionKind {
				part["compute"] = clearedCompute()
			}
			mergeSettings(part, declared)
		}
		for _, name := range request.Ignore[kind] {
			if name != "" {
				path := strings.Split(name, ".")
				if holdsOneSetting(kind) {
					path = append([]string{kind}, path...)
				}
				removeSetting(part, path)
			}
		}
		maps.Copy(patch, part)
	}
	unchanged := func(changed map[string]bool) {
		for _, kind := range settingsKinds {
			if selected[kind] && !changed[kind] {
				plan.add(Change{Subject: kind, Name: "-", Change: Unchanged}, nil)
			}
		}
	}
	if len(patch) == 0 {
		unchanged(nil)
		return nil
	}
	encoded, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	var parsed configuration.Patch
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed); err != nil {
		return &Error{Problems: []string{"settings: " + err.Error()}}
	}
	current, err := store.Get(ctx)
	if err != nil {
		return err
	}
	target, err := parsed.Apply(current)
	if err == nil {
		err = target.Check()
	}
	if err != nil {
		return &Error{Problems: []string{"settings: " + err.Error()}}
	}
	before, err := jsonObject(current)
	if err != nil {
		return err
	}
	after, err := jsonObject(target)
	if err != nil {
		return err
	}
	paths := slices.Sorted(maps.Keys(settingPaths(after, before)))
	// As the files are listed.
	position := func(path string) int {
		top, _, _ := strings.Cut(path, ".")
		return slices.Index(settingsKinds, SettingsSubject(top))
	}
	slices.SortStableFunc(paths, func(a, b string) int { return position(a) - position(b) })
	changed := map[string]bool{}
	first := true
	for _, path := range paths {
		top, _, _ := strings.Cut(path, ".")
		if _, declared := patch[top]; !declared {
			continue
		}
		previous, next := settingValue(before, path), settingValue(after, path)
		if reflect.DeepEqual(previous, next) {
			continue
		}
		kind := SettingsSubject(top)
		changed[kind] = true
		var step func(context.Context) error
		if first {
			// One patch makes every settings change.
			step = func(ctx context.Context) error {
				_, err := store.Patch(ctx, parsed)
				return err
			}
			first = false
		}
		name := path
		if holdsOneSetting(kind) {
			name = strings.TrimPrefix(path, kind+".")
		}
		plan.add(Change{Subject: kind, Name: name, Change: Updated, Before: settingText(previous), After: settingText(next)}, step)
	}
	unchanged(changed)
	return nil
}

// clearedCompute clears every compute amount, which settings omit when unset.
func clearedCompute() map[string]any {
	amounts := func() map[string]any { return map[string]any{"cpu": "", "memory": "", "disk": ""} }
	return map[string]any{
		"defaults": map[string]any{"requests": amounts(), "limits": amounts()},
		"maximum":  amounts(),
	}
}

func jsonObject(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	object := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	return object, decoder.Decode(&object)
}

// mergeSettings applies declared fields recursively to the defaults.
func mergeSettings(into, from map[string]any) {
	for key, value := range from {
		nested, isObject := value.(map[string]any)
		existing, wasObject := into[key].(map[string]any)
		if isObject && wasObject {
			mergeSettings(existing, nested)
			continue
		}
		into[key] = value
	}
}

// removeSetting deletes the field at path, so that the patch leaves it unchanged.
func removeSetting(object map[string]any, path []string) {
	if len(path) == 1 {
		delete(object, path[0])
		return
	}
	if nested, isObject := object[path[0]].(map[string]any); isObject {
		removeSetting(nested, path[1:])
	}
}

// settingPaths lists the dotted paths of the values of every object given; a list
// is one value.
func settingPaths(objects ...map[string]any) map[string]bool {
	paths := map[string]bool{}
	var walk func(prefix string, object map[string]any)
	walk = func(prefix string, object map[string]any) {
		for key, value := range object {
			if nested, isObject := value.(map[string]any); isObject {
				walk(prefix+key+".", nested)
				continue
			}
			paths[prefix+key] = true
		}
	}
	for _, object := range objects {
		walk("", object)
	}
	return paths
}

// settingValue reads a dotted path; absent fields return nil.
func settingValue(object map[string]any, path string) any {
	var value any = object
	for _, part := range strings.Split(path, ".") {
		nested, isObject := value.(map[string]any)
		if !isObject {
			return nil
		}
		value = nested[part]
	}
	return value
}

// settingText formats a value for the change preview, not for equality checks.
func settingText(value any) string {
	if value == nil || value == "" {
		return "unset"
	}
	if text, isText := value.(string); isText && text != "unset" {
		return text
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
