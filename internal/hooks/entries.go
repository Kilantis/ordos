package hooks

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// EntriesCall is one entry change received by an entries trigger definition,
// which has no path nor proof: ordos itself sends it when an entry its
// triggers watch changes.
type EntriesCall struct {
	// ID identifies the change for this definition, the same for every
	// delivery attempt, so a repeated attempt admits no second run.
	ID string
	// Endpoint is the ID of the receiving trigger definition.
	Endpoint string
	// Element is the element whose entry changed; every run starts for it.
	Element Element
	// Body describes the change; the call history keeps it.
	Body []byte
	// Fired holds the input of each trigger whose condition the change meets,
	// by trigger name. A trigger's when expression reads its input as body.
	Fired map[string][]byte
	At    time.Time
}

// EntriesEndpoint is an entries trigger definition with its when expressions
// compiled and its subscribers resolved.
type EntriesEndpoint struct {
	ID       string
	triggers []trigger
}

// CompileEntries validates the when expressions of an entries trigger
// definition. A trigger without when matches every change its condition
// selects.
func CompileEntries(id string, declared map[string]Trigger, subscribers func(endpointID, trigger string) []Subscription) (*EntriesEndpoint, error) {
	var refusal Refusal
	endpoint := &EntriesEndpoint{ID: id}
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		compiled := trigger{Name: name, endpoint: id, Trigger: declared[name]}
		if subscribers != nil {
			compiled.subscribers = subscribers(id, name)
		}
		if compiled.When != "" {
			compiled.when = compileField(&refusal, "triggers."+id+".triggers."+name+".when", compiled.When, reflect.Bool)
		}
		endpoint.triggers = append(endpoint.triggers, compiled)
	}
	if err := refusal.err(); err != nil {
		return nil, err
	}
	return endpoint, nil
}

// ReceiveEntries evaluates the triggers of endpoint for call, requests the runs
// of those that match and records the call with each trigger's result, as
// Receive records a webhook call.
//
// retry reports a failure another attempt may resolve: a run request failing
// for a reason transient accepts, or the call history not being stored. A
// failed when expression and a refused run request are recorded and not
// retried. err describes admission and storage failures for logs.
func (r *Receiver) ReceiveEntries(ctx context.Context, endpoint *EntriesEndpoint, call EntriesCall, transient func(error) bool) (received Received, retry bool, err error) {
	received = Received{ID: newID(), Endpoint: endpoint.ID, At: time.Now(), Body: call.Body}
	var failures []error
	for _, trigger := range endpoint.triggers {
		base := Triggered{Trigger: trigger.Name}
		input, fired := call.Fired[trigger.Name]
		if !fired {
			received.Triggered = append(received.Triggered, base)
			continue
		}
		matched, err := matchesEntries(trigger, input)
		if err != nil {
			base.Fault = oneLine(err)
		}
		if err != nil || !matched {
			received.Triggered = append(received.Triggered, base)
			continue
		}
		base.Matched, base.Element = true, call.Element
		if len(trigger.subscribers) == 0 {
			received.Triggered = append(received.Triggered, base)
			continue
		}
		for _, subscriber := range trigger.subscribers {
			result := base
			result.Workflow, result.Step = subscriber.Workflow, subscriber.Step
			request := RunRequest{Workflow: subscriber.Workflow, Element: call.Element, Step: subscriber.Step, Endpoint: endpoint.ID, Trigger: trigger.Name, Entries: true}
			runID, err := r.runs.CreateRun(ctx, request, Delivery{
				Key:    entriesDeliveryKey(call.ID, trigger.Name, subscriber.Workflow),
				CallID: received.ID,
				At:     call.At,
				Body:   input,
			})
			result.Run = runID
			if err != nil {
				result.Fault = oneLine(err)
				failures = append(failures, fmt.Errorf("trigger %s, workflow %s: %w", trigger.Name, subscriber.Workflow, err))
				retry = retry || transient(err)
			}
			received.Triggered = append(received.Triggered, result)
		}
	}
	if err := r.store.KeepReceived(ctx, received); err != nil {
		failures = append(failures, fmt.Errorf("%w: storing entries call %s: %w", ErrCallNotStored, call.ID, err))
		retry = true
	}
	return received, retry, errors.Join(failures...)
}

// RefuseEntries records a call its trigger definition cannot evaluate, such
// as a definition removed since the change, with fault.
func (r *Receiver) RefuseEntries(ctx context.Context, call EntriesCall, fault string) error {
	received := Received{ID: newID(), Endpoint: call.Endpoint, At: time.Now(), Body: call.Body, Fault: fault}
	if err := r.store.KeepReceived(ctx, received); err != nil {
		return fmt.Errorf("%w: storing entries call %s: %w", ErrCallNotStored, call.ID, err)
	}
	return nil
}

// matchesEntries evaluates a trigger's when expression on its input; no
// expression matches.
func matchesEntries(trigger trigger, input []byte) (bool, error) {
	if trigger.when == nil {
		return true, nil
	}
	fields, err := readBody(input)
	if err != nil {
		return false, err
	}
	return matchesTrigger(trigger, environment{Body: fields})
}

// entriesDeliveryKey identifies the run one change starts for one workflow
// subscribing to one trigger.
func entriesDeliveryKey(call, trigger, workflow string) string {
	digest := sha256.New()
	for _, part := range []string{"entries", call, trigger, workflow} {
		digest.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	return "entries-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest.Sum(nil)))[:26]
}
