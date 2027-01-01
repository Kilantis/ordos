package hooks

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Request contains the original webhook request. The caller reads and bounds
// the request body; this package authenticates its bytes before parsing them.
type Request struct {
	Path    string
	Headers map[string][]string
	Body    []byte
	// Roles are supplied by the transport after verifying a machine bearer token.
	Roles []string
}

// Received records a webhook request or entry change and each trigger result.
// Authentication headers are excluded, but the original body is retained for
// diagnosing invalid payloads and trigger failures.
type Received struct {
	// ID identifies this call independently of its body and configuration.
	ID string
	// Endpoint is the configured webhook path or the trigger definition ID for entries.
	Endpoint string
	Path     string
	At       time.Time
	// Headers contains the first value of each header, with lowercase names
	// and authentication headers removed.
	Headers map[string]string
	Body    []byte
	// Fault records a body parsing error or the reason an entries call was refused.
	Fault string
	// Triggered follows trigger-name order and is empty if body parsing failed.
	Triggered []Triggered
}

// Triggered records the result of evaluating one trigger for one subscribing
// workflow. A matching trigger with several subscribers produces one entry
// per subscriber, all sharing the same Trigger name and Element; a trigger
// that does not match, or that has no subscribers, produces exactly one
// entry with an empty Workflow.
type Triggered struct {
	// Trigger is the matched (or evaluated) trigger's name.
	Trigger  string
	Workflow string
	Matched  bool
	// Element is populated only when the trigger matches and its identifier
	// expression returns a valid element.
	Element Element
	Step    string
	Event   string
	// Run identifies the created, aggregated, or previously registered run.
	// It is empty if no run was created or found.
	Run string
	// Fault can coexist with Run when a failure occurs after creating the run.
	Fault string
}

// Receive authenticates a request, evaluates its triggers, requests their runs,
// and records the result before returning. Unknown endpoints and failed
// authentication return ErrNoEndpoint or ErrUnproved without recording the call.
//
// A populated result can accompany an error, including a body parsing or
// storage error. Individual trigger errors are recorded in Triggered.Fault;
// they do not stop other triggers. Completed work is not rolled back.
// endpoints is the configuration snapshot used for the entire request.
func (r *Receiver) Receive(ctx context.Context, endpoints *Endpoints, req Request) (Received, error) {
	endpoint, ok := endpoints.findEndpoint(req.Path)
	if !ok {
		return Received{}, ErrNoEndpoint
	}
	if err := authenticateRequest(endpoint.Proof, authenticationHeaders(req.Headers), req.Body, req.Roles); err != nil {
		// The transport may log this detail, but must return only a generic
		// authentication failure to the sender.
		return Received{}, fmt.Errorf("%w: %s", ErrUnproved, err)
	}
	received := Received{
		ID:       newID(),
		Endpoint: endpoint.Path,
		Path:     req.Path,
		At:       time.Now(),
		Headers:  retainedHeaders(req.Headers, endpoint.Proof),
		Body:     req.Body,
	}
	fields, bodyErr := readBody(req.Body)
	var admissionErrors []error
	if bodyErr != nil {
		received.Fault = bodyErr.Error()
	} else {
		env := environment{Body: fields, Headers: received.Headers, Path: req.Path}
		for _, trigger := range endpoint.triggers {
			results, err := r.evaluateTrigger(ctx, trigger, env, received)
			received.Triggered = append(received.Triggered, results...)
			if errors.Is(err, ErrAdmissionFailed) {
				admissionErrors = append(admissionErrors, err)
			}
		}
	}
	if err := r.store.KeepReceived(ctx, received); err != nil {
		storeErr := fmt.Errorf("%w: storing webhook call for %s: %w", ErrCallNotStored, req.Path, err)
		return received, errors.Join(bodyErr, storeErr, errors.Join(admissionErrors...))
	}
	return received, errors.Join(bodyErr, errors.Join(admissionErrors...))
}

// evaluateTrigger records any trigger error on one line for history lists.
func (r *Receiver) evaluateTrigger(ctx context.Context, trigger trigger, env environment, received Received) ([]Triggered, error) {
	results, err := r.runTrigger(ctx, trigger, env, received)
	if err != nil && !errors.Is(err, ErrAdmissionFailed) {
		if len(results) == 1 && results[0].Matched && len(trigger.subscribers) > 0 {
			base := results[0]
			results = make([]Triggered, len(trigger.subscribers))
			for i, subscriber := range trigger.subscribers {
				results[i] = base
				results[i].Workflow = subscriber.Workflow
				results[i].Step = subscriber.Step
			}
		}
		for i := range results {
			if results[i].Fault == "" {
				results[i].Fault = oneLine(err)
			}
		}
	}
	return results, err
}

// runTrigger evaluates one trigger's condition once, then starts a run for
// each workflow subscribing to it. A trigger that does not match, or that no
// workflow subscribes to, produces exactly one result with no Workflow.
func (r *Receiver) runTrigger(ctx context.Context, trigger trigger, env environment, received Received) ([]Triggered, error) {
	base := Triggered{Trigger: trigger.Name, Event: trigger.Event}
	matched, err := matchesTrigger(trigger, env)
	if err != nil || !matched {
		return []Triggered{base}, err
	}
	base.Matched = true
	identifier, err := evaluateIdentifier(trigger, env)
	if err != nil {
		return []Triggered{base}, err
	}
	element, err := ElementOf(identifier)
	if err != nil {
		return []Triggered{base}, fmt.Errorf("field identifier: the expression %s: %s", quote(trigger.Identifier), err)
	}
	base.Element = element
	if len(trigger.subscribers) == 0 {
		return []Triggered{base}, nil
	}
	body, err := evaluateBody(trigger, env, received.Body)
	if err != nil {
		return []Triggered{base}, err
	}
	var value string
	if trigger.dedupKey != nil {
		value, err = evaluateDedupKey(trigger, env)
		if err != nil {
			return []Triggered{base}, err
		}
	}
	results := make([]Triggered, 0, len(trigger.subscribers))
	var admissionErrors []error
	for _, subscriber := range trigger.subscribers {
		result := base
		result.Workflow, result.Step = subscriber.Workflow, subscriber.Step
		var key string
		if trigger.dedupKey != nil {
			key = selectedDeliveryKey(received.Endpoint, trigger.Name, value, subscriber.Workflow)
		} else {
			key = deliveryKey(received.Path, env.Headers, received.Body, trigger.Name, trigger.Trigger, subscriber.Workflow, subscriber.Step)
		}
		request := RunRequest{Workflow: subscriber.Workflow, Element: element, Step: subscriber.Step, Event: trigger.Event, Endpoint: trigger.endpoint, Trigger: trigger.Name}
		runID, err := r.runs.CreateRun(ctx, request, Delivery{
			Key:    key,
			CallID: received.ID,
			Path:   received.Path,
			At:     received.At,
			Body:   body,
		})
		result.Run = runID
		if err != nil {
			result.Fault = oneLine(err)
			admissionErrors = append(admissionErrors, fmt.Errorf("%w: %w", ErrAdmissionFailed, err))
		}
		results = append(results, result)
	}
	return results, errors.Join(admissionErrors...)
}

func (e *Endpoints) findEndpoint(path string) (endpoint, bool) {
	if e == nil {
		return endpoint{}, false
	}
	for _, endpoint := range e.endpoints {
		if covers(endpoint.Path, path) {
			return endpoint, true
		}
	}
	return endpoint{}, false
}

// newID uses a random call ID so it remains independent of payloads and
// configuration changes. Lowercase matches the identifier format used in URLs.
func newID() string { return strings.ToLower(rand.Text()) }
