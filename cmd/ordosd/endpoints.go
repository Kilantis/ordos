package main

import (
	"errors"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/hooks"
)

// compileHookEndpoints resolves credentials only in the request snapshot. The
// database and operator API retain names, never credential values. Endpoint
// and trigger existence are validated separately, against each workflow's
// trigger subscriptions, by validateDefinitions — this only needs to resolve
// subscribers for dispatch.
func compileHookEndpoints(snapshot definitionsstore.Snapshot, secrets map[string]string) (*hooks.Endpoints, error) {
	var refusal definitions.Refusal
	webhooks := webhookEndpoints(snapshot.Endpoints)
	resolved := make([]hooks.Endpoint, 0, len(webhooks))
	for _, endpoint := range webhooks {
		definition := endpoint.Definition
		field := "hook-endpoints." + shorten(endpoint.ID) + ".definition"
		secret := ""
		if name := definition.Proof.SecretRef; name != "" {
			var exists bool
			secret, exists = secrets[name]
			if !exists {
				refusal.Faults = append(refusal.Faults, definitions.Fault{Field: field + ".proof.secret", Want: "a configured secret name", Got: name})
			}
		}
		resolved = append(resolved, hooks.Endpoint{ID: endpoint.ID, Path: definition.Path, Proof: hooks.Proof{
			Type: definition.Proof.Type, Roles: slices.Clone(definition.Proof.Roles), Header: definition.Proof.Header, Secret: secret, Prefix: definition.Proof.Prefix,
		}, Triggers: maps.Clone(definition.Triggers)})
	}
	compiled, err := hooks.Compile(resolved, hookSubscribers(snapshot))
	var invalid *hooks.Refusal
	if errors.As(err, &invalid) {
		for _, fault := range invalid.Faults {
			refusal.Faults = append(refusal.Faults, definitions.Fault{Field: fault.Field, Want: fault.Want, Got: fault.Got})
		}
	} else if err != nil {
		return nil, err
	}
	if len(refusal.Faults) != 0 {
		return nil, &refusal
	}
	return compiled, nil
}

func hookSubscribers(snapshot definitionsstore.Snapshot) func(endpointID, trigger string) []hooks.Subscription {
	subscribers := make(map[[2]string][]hooks.Subscription)
	for _, id := range slices.Sorted(maps.Keys(snapshot.Workflows)) {
		for _, subscription := range snapshot.Workflows[id].Triggers {
			key := [2]string{subscription.Endpoint, subscription.Trigger}
			subscribers[key] = append(subscribers[key], hooks.Subscription{Workflow: id, Step: subscription.Step})
		}
	}
	return func(endpointID, trigger string) []hooks.Subscription {
		return subscribers[[2]string{endpointID, trigger}]
	}
}
