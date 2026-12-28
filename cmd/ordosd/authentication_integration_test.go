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
	if token == "limited-operator" {
		return access.Caller{Roles: []access.Assignment{{Role: access.RoleOperator, Condition: access.Condition{Prefix: "docs/"}}}, Proof: access.ByServiceToken}, nil
	}
	if token != "test-operator" {
		return access.Caller{}, api.Refuse(api.Forbidden, "invalid fixture credential")
	}
	return access.Caller{Roles: access.Everywhere(access.RoleOperator), Proof: access.ByServiceToken, Origin: origin}, nil
}
