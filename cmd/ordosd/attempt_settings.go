package main

import (
	"context"
	"errors"
	"maps"

	authstore "code.kilantis.com/ordos/internal/access/store"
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

// attemptValues captures secrets and project variables once per attempt.
// Version variables come from the run snapshot and survive retries unchanged.
func (l *launcher) attemptValues(id string, job definitions.Job) (authstore.AttemptValues, error) {
	secrets, variables := job.SecretNames(), job.ProjectVariableNames()
	var captured authstore.AttemptValues
	if l.vault == nil {
		if len(secrets) != 0 || len(variables) != 0 {
			return authstore.AttemptValues{}, errors.New("attempt secrets and variables require a credential store")
		}
	} else {
		var err error
		if captured, err = l.vault.CaptureAttemptValues(l.lifetime, id, secrets, variables); err != nil {
			return authstore.AttemptValues{}, err
		}
	}
	if len(job.VersionVariables) > 0 {
		captured.Variables = maps.Clone(captured.Variables)
		if captured.Variables == nil {
			captured.Variables = make(map[string]string, len(job.VersionVariables))
		}
		maps.Copy(captured.Variables, job.VersionVariables)
	}
	return captured, nil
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
