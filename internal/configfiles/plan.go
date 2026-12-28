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
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/execution"
	"gopkg.in/yaml.v3"
)

// Store is the project's configuration. A nil part makes its subject
// unavailable.
type Store struct {
	Parameters Parameters
	Secrets    Secrets
	Registries Registries
	Prices     Prices
	Settings   Settings
	// Uses tells which parameters and secrets cannot be deleted. Optional: nil
	// lets their deletion decide.
	Uses Uses
}

// Uses lists what uses each parameter and each secret, by name: published
// definitions as workflows/<id> or triggers/<id>, and unfinished runs as
// runs/<id>.
type Uses interface {
	CredentialUses(context.Context) (parameters, secrets map[string][]string, err error)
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

// The changes reported for an entry or a setting.
const (
	Created   = "created"
	Updated   = "updated"
	Unchanged = "unchanged"
	Removed   = "removed"
	// Sent is a secret or registry password written again: its stored value
	// cannot be read back to compare.
	Sent = "sent"
	// Kept is an entry left as it is: declared without a value, or undeclared
	// but still used.
	Kept = "kept"
)

// Change is what documents do to one entry or setting. A setting's name is its
// dotted path, and Before and After give its values.
type Change struct {
	Subject string `json:"subject" doc:"parameters, secrets, registries, prices, execution, indexing, lifecycle or audit."`
	Name    string `json:"name" doc:"Entry name, or the dotted path of a setting."`
	Change  string `json:"change" enum:"created,updated,unchanged,removed,sent,kept"`
	Before  string `json:"before,omitempty" doc:"A setting's current value; unset when it has none."`
	After   string `json:"after,omitempty" doc:"A setting's declared value; unset when it has none."`
	// UsedBy is set for an entry that would be deleted if nothing used it.
	UsedBy []string `json:"usedBy,omitempty" doc:"What still uses a parameter or a secret to delete, which is why it is kept: workflows/<id> and triggers/<id> of the published definitions, and runs/<id> for unfinished runs."`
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

// Plan is what documents change, computed from the project's current
// configuration.
type Plan struct {
	Changes []Change
	Missing []Missing
	steps   []func(context.Context) error
}

// Request holds documents and how they apply. Documents of other types than
// configuration are ignored.
type Request struct {
	Documents []documents.Document
	Values    Values
	// Patch changes only the declared fields. Otherwise a declared object takes
	// exactly the declared state: the settings a document leaves out return to
	// their default.
	Patch bool
	// Delete deletes the declared entries and returns the settings of the
	// declared types to their defaults.
	Delete       bool
	DeferDeletes bool
	// Selection chooses the undeclared entries to delete, among the types the
	// documents hold or, with a prefix, the type it names.
	documents.Selection
	Actor string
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

// Subjects lists the subjects a request reads or changes.
func (r Request) Subjects() []string {
	pruned, _, _ := strings.Cut(r.Prefix, "/")
	var subjects []string
	for _, kind := range documents.Configuration {
		held := slices.ContainsFunc(r.Documents, func(one documents.Document) bool { return one.Type == kind })
		if (held || r.Prune && pruned == kind && !slices.Contains(settingsKinds, kind)) && !slices.Contains(r.Ignore, kind) {
			subjects = append(subjects, kind)
		}
	}
	return subjects
}

// NewPlan compares documents with the store. Problems in the documents are a
// *documents.Error listing each.
func NewPlan(ctx context.Context, store Store, request Request) (*Plan, error) {
	plan := &Plan{}
	subjects := request.Subjects()
	for _, kind := range subjects {
		var err error
		switch {
		case !store.available(kind):
			err = &documents.Error{Problems: []string{"this project has no " + kind}}
		case kind == PricesKind:
			err = planPrices(ctx, store.Prices, request, plan)
		case !slices.Contains(settingsKinds, kind):
			err = planEntries(ctx, store, kind, request, plan)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := planSettings(ctx, store.Settings, subjects, request, plan); err != nil {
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

// planEntries plans the parameters, secrets or registries. A declared entry
// without a value is kept when ordos has it, and missing otherwise.
func planEntries(ctx context.Context, store Store, kind string, request Request, plan *Plan) error {
	declared, err := readEntries(request.Documents, kind)
	if err != nil {
		return err
	}
	existing, err := listEntries(ctx, store, kind)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, one := range declared {
		names[one.name] = true
	}
	if request.Delete {
		return planRemovals(ctx, store, kind, request.toDelete(kind, names, existing), plan)
	}
	var problems []string
	for _, one := range declared {
		if request.Ignores(kind + "/" + one.name) {
			continue
		}
		current, exists := existing[one.name]
		if kind == RegistriesKind && one.username == "" {
			if !request.Patch || !exists {
				problems = append(problems, fmt.Sprintf("%s: registries %s: username is required", one.place, one.name))
				continue
			}
			one.username = current.username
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
			problems = append(problems, fmt.Sprintf("%s: entry %q: %v", one.place, one.name, invalid))
			continue
		}
		value, found := request.Values.resolve(one.source)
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
			problems = append(problems, one.place+": "+problem)
		}
	}
	if len(problems) > 0 {
		return &documents.Error{Problems: problems}
	}
	return planRemovals(ctx, store, kind, request.toDelete(kind, names, existing), plan)
}

// toDelete lists the existing entries of a type to delete: the declared ones
// with Delete, and otherwise the undeclared ones that Prune chooses.
func (r Request) toDelete[T any](kind string, declared map[string]bool, existing map[string]T) []string {
	if r.DeferDeletes {
		return nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(existing)) {
		at := kind + "/" + name
		if r.Delete && declared[name] && !r.Ignores(at) || !declared[name] && r.Prunes(at) {
			names = append(names, name)
		}
	}
	return names
}

// planRemovals plans the deletion of entries, except the parameters and the
// secrets still used.
func planRemovals(ctx context.Context, store Store, kind string, names []string, plan *Plan) error {
	var users map[string][]string
	if len(names) > 0 && kind != RegistriesKind && store.Uses != nil {
		parameters, secrets, err := store.Uses.CredentialUses(ctx)
		if err != nil {
			return err
		}
		users = secrets
		if kind == ParametersKind {
			users = parameters
		}
	}
	for _, name := range names {
		if len(users[name]) > 0 {
			plan.add(Change{Subject: kind, Name: name, Change: Kept, UsedBy: users[name]}, nil)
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

// readPrices reads the models of the prices documents: each has a currency and
// the price per million tokens of each category. A patch keeps, from existing,
// what a model does not state.
func readPrices(request Request, existing map[string]execution.ModelPrice) ([]execution.ModelPrice, error) {
	found, err := ofType(request.Documents, PricesKind)
	if err != nil {
		return nil, err
	}
	var prices []execution.ModelPrice
	var problems []string
	places := map[string]string{}
	for _, document := range found {
		node := document.Field(entriesField[PricesKind])
		if node == nil || node.Tag == "!!null" {
			continue
		}
		if node.Kind != yaml.MappingNode {
			problems = append(problems, document.Place+": models maps model names to their prices")
			continue
		}
		for at := 0; at+1 < len(node.Content); at += 2 {
			name := node.Content[at].Value
			if first, twice := places[name]; twice {
				problems = append(problems, fmt.Sprintf("%s: %s/%s is also declared in %s", document.Place, PricesKind, name, first))
				continue
			}
			places[name] = document.Place
			price := execution.ModelPrice{Model: name, Prices: map[string]string{}}
			if request.Delete {
				prices = append(prices, price)
				continue
			}
			if current, exists := existing[name]; exists && request.Patch {
				price.Currency, price.Prices = current.Currency, maps.Clone(current.Prices)
			}
			err := readPrice(node.Content[at+1], &price)
			if err == nil {
				err = price.Check()
			}
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: model %s: %v", document.Place, name, err))
				continue
			}
			prices = append(prices, price)
		}
	}
	if len(problems) > 0 {
		return nil, &documents.Error{Problems: problems}
	}
	return prices, nil
}

func readPrice(node *yaml.Node, price *execution.ModelPrice) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("a model states its currency and prices")
	}
	for field := 0; field+1 < len(node.Content); field += 2 {
		key, content := node.Content[field].Value, node.Content[field+1]
		switch {
		case key == "currency" && content.Kind == yaml.ScalarNode:
			price.Currency = content.Value
		case key == "prices" && content.Kind == yaml.MappingNode:
			for item := 0; item+1 < len(content.Content); item += 2 {
				if content.Content[item+1].Kind != yaml.ScalarNode {
					return errors.New("a price is a decimal number")
				}
				price.Prices[content.Content[item].Value] = content.Content[item+1].Value
			}
		default:
			return errors.New("a model has currency and prices")
		}
	}
	return nil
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

// planPrices plans the tariffs of the models.
func planPrices(ctx context.Context, store Prices, request Request, plan *Plan) error {
	existing, err := listPrices(ctx, store)
	if err != nil {
		return err
	}
	declared, err := readPrices(request, existing)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, price := range declared {
		names[price.Model] = true
		if request.Delete || request.Ignores(PricesKind+"/"+price.Model) {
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
	for _, name := range request.toDelete(PricesKind, names, existing) {
		plan.add(Change{Subject: PricesKind, Name: name, Change: Removed}, func(ctx context.Context) error {
			return store.DeleteModelPrice(ctx, name)
		})
	}
	return nil
}

// planSettings plans the runtime settings as one patch of the settings, applied
// to the current ones to report each changed field.
func planSettings(ctx context.Context, store Settings, subjects []string, request Request, plan *Plan) error {
	defaults, err := jsonObject(configuration.Defaults())
	if err != nil {
		return err
	}
	// Settings omit compute amounts when unset.
	defaults["compute"] = clearedCompute()
	patch := map[string]any{}
	selected := map[string]bool{}
	for _, kind := range settingsKinds {
		if !slices.Contains(subjects, kind) {
			continue
		}
		selected[kind] = true
		declared, err := declaredSettings(request.Documents, kind, defaults)
		if err != nil {
			return err
		}
		initial := map[string]any{}
		for key, value := range defaults {
			if SettingsSubject(key) == kind {
				initial[key] = value
			}
		}
		// Without a value, a declared field returns to its default.
		replaceNulls(declared, initial)
		part := declared
		if !request.Patch {
			part = initial
			if !request.Delete {
				mergeSettings(part, declared)
			}
		}
		for _, one := range request.Ignore {
			name, found := strings.CutPrefix(one, kind+"/")
			if !found || name == "" {
				continue
			}
			path := strings.Split(name, ".")
			if holdsOneSetting(kind) {
				path = append([]string{kind}, path...)
			}
			removeSetting(part, path)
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
		return &documents.Error{Problems: []string{"settings: " + err.Error()}}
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
		return &documents.Error{Problems: []string{"settings: " + err.Error()}}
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
	// In the order of the types.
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

// declaredSettings merges what the documents of a settings type declare, by
// setting name.
func declaredSettings(declared []documents.Document, kind string, defaults map[string]any) (map[string]any, error) {
	found, err := ofType(declared, kind)
	if err != nil {
		return nil, err
	}
	merged := map[string]any{}
	var merger documents.Merger
	var problems []string
	known, _ := defaults[kind].(map[string]any)
	for _, document := range found {
		fields, err := document.Fields()
		if err != nil {
			return nil, &documents.Error{Problems: []string{document.Place + ": " + err.Error()}}
		}
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			_, exists := defaults[key]
			if holdsOneSetting(kind) {
				_, exists = known[key]
			} else if SettingsSubject(key) != kind {
				exists = false
			}
			if !exists {
				problems = append(problems, fmt.Sprintf("%s: unknown field %q in the type %s", document.Place, key, kind))
				continue
			}
			if err := merger.Merge(merged, key, fields[key], document.Place); err != nil {
				problems = append(problems, err.Error())
			}
		}
	}
	if len(problems) > 0 {
		return nil, &documents.Error{Problems: problems}
	}
	if holdsOneSetting(kind) {
		return map[string]any{kind: merged}, nil
	}
	return merged, nil
}

// replaceNulls gives the fields declared as null their value in defaults.
func replaceNulls(declared, defaults map[string]any) {
	for key, value := range declared {
		initial, exists := defaults[key]
		if nested, isObject := value.(map[string]any); isObject {
			below, _ := initial.(map[string]any)
			replaceNulls(nested, below)
		} else if value == nil && exists {
			declared[key] = initial
		}
	}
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
