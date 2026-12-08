package api

import (
	"context"
	"errors"

	"code.kilantis.com/ordos/internal/access"
)

// AuthenticateHook accepts machine bearer identities; browser sessions, CLI
// credentials and worker protocol tokens cannot authenticate a hook.
func (s *Server) AuthenticateHook(ctx context.Context, authorization string) (access.Caller, *Failure) {
	token := bearerOf(authorization)
	if token == "" || len(token) > 64<<10 {
		return access.Caller{}, Refuse(Forbidden, "a valid machine identity is required")
	}
	o := s.opts
	var caller access.Caller
	var err error = access.ErrCredentials
	serviceToken := false
	if o.Authentication != nil {
		account, session, parseErr := o.Signer.ParseService(token, o.Now())
		if parseErr == nil {
			serviceToken = true
			caller, err = o.Authentication.AuthenticateService(ctx, account, session, o.Now())
		}
	}
	if !serviceToken && o.Authenticator != nil {
		caller, err = o.Authenticator.Identify(ctx, token, "")
	}
	if err != nil {
		if errors.Is(err, access.ErrCredentials) {
			return access.Caller{}, Refuse(Forbidden, "invalid or expired machine identity")
		}
		failure, ok := err.(*Failure)
		if ok {
			return access.Caller{}, failure
		}
		o.Log.ErrorContext(ctx, "authenticate hook identity failed", "error", err)
		return access.Caller{}, Refuse(Internal, "could not authenticate hook identity")
	}
	if caller.Proof != access.ByServiceToken && caller.Proof != access.ByWorkloadFederation {
		return access.Caller{}, Refuse(Forbidden, "a machine identity is required")
	}
	if o.Roles != nil {
		if _, err := o.Roles.ResolvePermissions(ctx, caller.Roles); err != nil {
			if errors.Is(err, access.ErrNoRole) {
				return access.Caller{}, Refuse(Forbidden, "identity roles are no longer available")
			}
			o.Log.ErrorContext(ctx, "resolve hook identity roles failed", "error", err)
			return access.Caller{}, Refuse(Internal, "could not resolve hook identity roles")
		}
	}
	return caller, nil
}
