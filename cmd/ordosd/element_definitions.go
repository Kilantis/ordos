package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/elements"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

// elementDeclarations reads the element declarations of the published definitions.
func (s *server) elementDeclarations(ctx context.Context) (map[string]definitions.ElementDeclaration, error) {
	return s.definitionsStore.Elements(ctx)
}

// declaredEntriesTx reads, through tx, the entries the published
// declarations give each element of a type.
func (s *server) declaredEntriesTx(ctx context.Context, tx *sql.Tx, typ string) ([]elementstore.DeclaredEntry, error) {
	declared, err := s.definitionsStore.ElementsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	return declaredEntries(declared, typ), nil
}

func declaredEntries(declared map[string]definitions.ElementDeclaration, typ string) []elementstore.DeclaredEntry {
	entries := []elementstore.DeclaredEntry{}
	for _, entry := range declared[typ].Entries {
		entries = append(entries, elementstore.DeclaredEntry{Key: entry.Key, Write: entry.Write()})
	}
	return entries
}

// entriesTriggers reads the published entries triggers of an element type.
func (s *server) entriesTriggers(ctx context.Context, typ string) ([]elements.Trigger, error) {
	var triggers []elements.Trigger
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		triggers, err = s.entriesTriggersTx(ctx, tx, typ)
		return err
	})
	return triggers, err
}

// entriesTriggersTx reads the published entries triggers of an element type
// through tx, each with the workflows subscribing to it.
func (s *server) entriesTriggersTx(ctx context.Context, tx *sql.Tx, typ string) ([]elements.Trigger, error) {
	endpoints, subscriptions, err := s.definitionsStore.EntriesTriggersTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	var triggers []elements.Trigger
	for _, endpoint := range endpoints {
		for _, name := range slices.Sorted(maps.Keys(endpoint.Definition.Triggers)) {
			declared := endpoint.Definition.Triggers[name]
			if declared.ElementType != typ {
				continue
			}
			trigger := elements.Trigger{Endpoint: endpoint.ID, Name: name, ElementType: declared.ElementType, Section: declared.Section, Entry: declared.Entry, On: elements.On(declared.On)}
			for _, subscription := range subscriptions {
				if subscription.Endpoint == endpoint.ID && subscription.Trigger == name {
					trigger.Subscribers = append(trigger.Subscribers, elements.Subscriber{Workflow: subscription.Workflow, Step: subscription.Step})
				}
			}
			triggers = append(triggers, trigger)
		}
	}
	return triggers, nil
}

// checkEntriesTriggers refuses trigger definitions mixing the fields of
// webhooks and of the entries source, and entries triggers naming an element
// type or a section the element declarations do not declare.
func checkEntriesTriggers(faults *definitions.Refusal, endpoints []definitions.HookEndpoint, declared map[string]definitions.ElementDeclaration) {
	for _, endpoint := range endpoints {
		definition := endpoint.Definition
		field := "triggers." + endpoint.ID
		switch definition.Source {
		case "":
			for _, name := range slices.Sorted(maps.Keys(definition.Triggers)) {
				trigger := definition.Triggers[name]
				if trigger.ElementType != "" || trigger.Section != "" || trigger.Entry != "" || trigger.On != "" {
					faults.Faults = append(faults.Faults, definitions.Fault{Field: field + ".triggers." + name, Want: "elementType, section, entry and on only with source entries", Got: "an entries selection in a webhook trigger"})
				}
			}
			continue
		case definitions.EntriesSource:
		default:
			faults.Faults = append(faults.Faults, definitions.Fault{Field: field + ".source", Want: "entries, or no source for a webhook", Got: fmt.Sprintf("%q", definition.Source)})
			continue
		}
		proof := definition.Proof
		if definition.Path != "" || proof.Type != "" || len(proof.Roles) > 0 || proof.Header != "" || proof.SecretRef != "" || proof.Prefix != "" {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: field, Want: "no path nor proof for source entries", Got: "webhook fields"})
		}
		if len(definition.Triggers) == 0 {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: field + ".triggers", Want: "at least one trigger", Got: "nothing"})
		}
		for _, name := range slices.Sorted(maps.Keys(definition.Triggers)) {
			trigger := definition.Triggers[name]
			fieldPath := field + ".triggers." + name
			if trigger.Identifier != "" || trigger.Body != "" || trigger.DedupKey != "" || trigger.Event != "" {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath, Want: "elementType, section or entry, on and an optional when for source entries", Got: "webhook expressions"})
			}
			if !elements.ValidKey(name) {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath, Want: "a trigger name of lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", name)})
			}
			declaration, typeDeclared := declared[trigger.ElementType]
			switch {
			case trigger.ElementType == "":
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath + ".elementType", Want: "the element type whose entries it watches", Got: "nothing"})
			case !typeDeclared:
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath + ".elementType", Want: "an element type the project declares under elements", Got: fmt.Sprintf("%q", trigger.ElementType)})
			}
			switch {
			case (trigger.Section == "") == (trigger.Entry == ""):
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath, Want: "exactly one of section and entry", Got: "both or neither"})
			case trigger.Section != "" && typeDeclared && !declaration.DeclaresSection(trigger.Section):
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath + ".section", Want: "a section element type " + trigger.ElementType + " declares", Got: fmt.Sprintf("%q", trigger.Section)})
			case trigger.Entry != "" && !elements.ValidKey(trigger.Entry):
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath + ".entry", Want: "an entry key of lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", trigger.Entry)})
			}
			switch elements.On(trigger.On) {
			case elements.AllDone, elements.AnyFailed, elements.Changed:
			default:
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fieldPath + ".on", Want: "all-done, any-failed or changed", Got: fmt.Sprintf("%q", trigger.On)})
			}
		}
		_, err := hooks.CompileEntries(endpoint.ID, definition.Triggers, nil)
		var refusal *hooks.Refusal
		if errors.As(err, &refusal) {
			for _, fault := range refusal.Faults {
				faults.Faults = append(faults.Faults, definitions.Fault{Field: fault.Field, Want: fault.Want, Got: fault.Got})
			}
		}
	}
}

// webhookEndpoints keeps the endpoints that receive webhooks.
func webhookEndpoints(endpoints []definitions.HookEndpoint) []definitions.HookEndpoint {
	return slices.DeleteFunc(slices.Clone(endpoints), func(endpoint definitions.HookEndpoint) bool {
		return endpoint.Definition.Source == definitions.EntriesSource
	})
}

// counterWarnings names the counters of a report the element type does not
// declare, or declares in the other mode. The report is kept either way: such
// counters appear only in the element's statistics.
func (s *server) counterWarnings(ctx context.Context, spec workflow.JobRunSpec[definitions.Job], report protocol.UsageReport) ([]string, error) {
	mode, names := "sum", slices.Sorted(maps.Keys(report.Counts))
	if report.Values != nil {
		mode, names = "last", slices.Sorted(maps.Keys(report.Values))
	}
	if len(names) == 0 {
		return nil, nil
	}
	declaration, err := s.elementDeclaration(ctx, spec.Element.Type, spec.Element.ID)
	if err != nil {
		return nil, err
	}
	subject, err := subjectOf(ctx, s.engine, spec)
	if err != nil {
		return nil, err
	}
	var warnings []string
	for _, name := range names {
		counter, declared := declaration.Counter(name)
		switch {
		case !declared:
			warnings = append(warnings, fmt.Sprintf("element type %s declares no counter %s; it appears only in the statistics", subject.Type, name))
		case counter.Mode != mode:
			warnings = append(warnings, fmt.Sprintf("element type %s declares counter %s in mode %s; this report appears only in the statistics", subject.Type, name, counter.Mode))
		}
	}
	return warnings, nil
}
