package main

import (
	"context"
	"errors"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func (l *launcher) workerSettings(ctx context.Context, id string) (executionstore.WorkerSettings, error) {
	config := configuration.Defaults()
	if l.configuration != nil {
		config = l.configuration()
	}
	captured := executionstore.WorkerSettings{LogFlushInterval: config.LogFlushInterval.AsDuration(), MaxRetryDelay: config.MaxRetryDelay.AsDuration(), CleanupTimeout: config.CleanupTimeout.AsDuration()}
	if l.executions == nil {
		return captured, nil
	}
	return l.executions.CaptureWorkerSettings(ctx, id, captured)
}

// attemptValues are the values a job may read, by name.
type attemptValues struct {
	Secrets, Parameters, Variables map[string]string
}

// attemptValues captures secrets and parameters once per attempt. Variables
// come from the run snapshot and survive retries unchanged.
func (l *launcher) attemptValues(id string, job definitions.Job) (attemptValues, error) {
	values := attemptValues{Variables: make(map[string]string)}
	for _, name := range job.VariableNames() {
		if variable, declared := job.VersionVariables[name]; declared {
			values.Variables[name] = variable.Value
		}
	}
	secrets, parameters := job.SecretNames(), job.ParameterNames()
	if l.vault == nil {
		if len(secrets) != 0 || len(parameters) != 0 {
			return attemptValues{}, errors.New("secrets and parameters require a credential store")
		}
		return values, nil
	}
	captured, err := l.vault.CaptureAttemptValues(l.lifetime, id, secrets, parameters)
	if err != nil {
		return attemptValues{}, err
	}
	values.Secrets, values.Parameters = captured.Secrets, captured.Parameters
	return values, nil
}

func (l *launcher) maskValues(id string, values map[string]string) []string {
	result := make([]string, 0, len(values)+2)
	for _, value := range values {
		result = append(result, value)
	}
	l.mu.Lock()
	watch := l.watching[id]
	l.mu.Unlock()
	result = append(result, watch.token, watch.refreshToken)
	return result
}
