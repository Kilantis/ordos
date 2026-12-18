package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/schedule"
	"code.kilantis.com/ordos/internal/workflow"
)

func checkScheduleDefinition(faults *definitions.Refusal, field string, definition definitions.EndpointDeclaration) {
	proof := definition.Proof
	if definition.Path != "" || proof.Type != "" || len(proof.Roles) > 0 || proof.Header != "" || proof.SecretRef != "" || proof.Prefix != "" {
		faults.Faults = append(faults.Faults, definitions.Fault{Field: field, Want: "no path or proof for source schedule", Got: "webhook fields"})
	}
	if len(definition.Triggers) == 0 {
		faults.Faults = append(faults.Faults, definitions.Fault{Field: field + ".triggers", Want: "at least one trigger", Got: "nothing"})
	}
	for _, name := range slices.Sorted(maps.Keys(definition.Triggers)) {
		trigger := definition.Triggers[name]
		where := field + ".triggers." + name
		if !elements.ValidKey(name) {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: where, Want: "a trigger name of lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", name)})
		}
		if trigger.When != "" || trigger.Identifier != "" || trigger.Body != "" || trigger.DedupKey != "" || trigger.Event != "" ||
			trigger.ElementType != "" || trigger.Section != "" || trigger.Entry != "" || trigger.On != "" {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: where, Want: "cron, timezone, element and optional description for source schedule", Got: "webhook or entries fields"})
		}
		location, err := schedule.LoadLocation(trigger.Timezone)
		if err != nil {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".timezone", Want: "an explicit IANA time zone", Got: fmt.Sprintf("%q", trigger.Timezone)})
			location = time.UTC
		}
		if _, err := schedule.Parse(trigger.Cron, location); err != nil {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".cron", Want: "a five-field crontab expression", Got: err.Error()})
		}
		typ, id, _ := strings.Cut(trigger.Element, "/")
		element := workflow.Element{Type: typ, ID: id}
		if err := element.Check(); err != nil {
			faults.Faults = append(faults.Faults, definitions.Fault{Field: where + ".element", Want: "a fixed element as type/id with both parts valid slugs", Got: fmt.Sprintf("%q", trigger.Element)})
		}
	}
}
