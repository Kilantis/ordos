package api

import (
	"context"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestRefuseUsed_NamesOnlyWhatTheCallerReads(t *testing.T) {
	err := &access.InUseError{Reason: access.ErrSecretInUse, Users: []string{"workflows/build", "runs/r-1"}}
	everywhere := func(permissions ...access.Permission) context.Context {
		caller := access.Caller{Grants: []access.Grant{{Permissions: permissions}}}
		return context.WithValue(t.Context(), callerKey, caller)
	}
	reason := access.ErrSecretInUse.Error()
	for name, test := range map[string]struct {
		ctx  context.Context
		want string
	}{
		"definitions and runs": {everywhere(access.DefinitionsGet, access.RunsGet), reason + ": workflows/build"},
		"runs alone":           {everywhere(access.RunsGet), reason + ": runs/r-1"},
		"neither":              {everywhere(access.SecretsDelete), reason},
	} {
		if refusal := refuseUsed(test.ctx, err); refusal.Error() != test.want {
			t.Errorf("%s: %q, want %q", name, refusal, test.want)
		}
	}
}
