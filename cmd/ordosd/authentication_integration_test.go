//go:build integration

package main

import (
	"context"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

// Workflow tests supply an independent authenticator; production has no static keys.
type testOperatorAuthenticator struct{}

func (testOperatorAuthenticator) Identify(_ context.Context, token, origin string) (access.Caller, error) {
	if token != "test-operator" {
		return access.Caller{}, api.Refuse(api.Forbidden, "invalid fixture credential")
	}
	return access.Caller{Roles: []access.Role{access.RoleOperator}, Proof: access.ByServiceToken, Origin: origin}, nil
}
