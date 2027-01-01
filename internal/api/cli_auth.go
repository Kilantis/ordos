package api

import (
	"context"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

type CLIAccess interface {
	CreateDevice(context.Context, time.Time) (access.DeviceAuthorization, error)
	ApproveDevice(context.Context, string, string, time.Time) error
	ExchangeDevice(context.Context, string, time.Time) (access.Login, error)
	RefreshCLI(context.Context, string, time.Time) (access.Login, error)
	AuthenticateCLI(context.Context, string, string, time.Time) (access.Caller, error)
}
type deviceOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         access.DeviceAuthorization
}
type cliLoginOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         access.CLILogin
}
type deviceCodeInput struct {
	Body struct {
		DeviceCode string `json:"deviceCode" minLength:"1" maxLength:"128"`
	}
}
type refreshCLIInput struct {
	Body struct {
		RefreshToken string `json:"refreshToken" minLength:"1" maxLength:"128"`
	}
}
type approveDeviceInput struct {
	Body struct {
		UserCode string `json:"userCode" minLength:"1" maxLength:"32"`
	}
}

func (s *Server) mountCLIAccess() {
	if s.opts.CLIAccess == nil {
		return
	}
	public := huma.NewGroup(s.api, userRoutes)
	mountOpen(public, huma.Operation{OperationID: "create-cli-authorization", Method: "POST", Path: "/auth/cli/device", MaxBodyBytes: 1024}, func(ctx context.Context, _ *struct{}) (*deviceOutput, error) {
		device, err := s.opts.CLIAccess.CreateDevice(ctx, s.opts.Now())
		device.VerificationURI = s.opts.APIURL + "/cli-login"
		return &deviceOutput{"no-store", device}, s.authError(ctx, err)
	})
	mountOpen(public, huma.Operation{OperationID: "exchange-cli-authorization", Middlewares: huma.Middlewares{s.auditSignIn}, Method: "POST", Path: "/auth/cli/exchange", MaxBodyBytes: 1024}, func(ctx context.Context, in *deviceCodeInput) (*cliLoginOutput, error) {
		login, err := s.opts.CLIAccess.ExchangeDevice(ctx, in.Body.DeviceCode, s.opts.Now())
		if errors.Is(err, access.ErrAuthorizationPending) {
			return &cliLoginOutput{"no-store", access.CLILogin{Pending: true}}, nil
		}
		if err != nil {
			return nil, s.authError(ctx, err)
		}
		out, err := s.cliResponse(login)
		if err == nil {
			signedIn(ctx, login.Session.Account, access.ByCLIToken)
		}
		return out, err
	})
	mountOpen(public, huma.Operation{OperationID: "refresh-cli-access", Method: "POST", Path: "/auth/cli/refresh", MaxBodyBytes: 1024}, func(ctx context.Context, in *refreshCLIInput) (*cliLoginOutput, error) {
		login, err := s.opts.CLIAccess.RefreshCLI(ctx, in.Body.RefreshToken, s.opts.Now())
		if err != nil {
			return nil, s.authError(ctx, err)
		}
		return s.cliResponse(login)
	})
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)
	mountAuthenticated(group, huma.Operation{OperationID: "approve-cli-authorization", Method: "POST", Path: "/auth/cli/approve", MaxBodyBytes: 1024, DefaultStatus: 204}, func(ctx context.Context, in *approveDeviceInput) (*struct{}, error) {
		caller, ok := CallerOf(ctx)
		if !ok || caller.Proof != access.BySession {
			return nil, Refuse(Forbidden, "a browser session is required")
		}
		return nil, s.authError(ctx, s.opts.CLIAccess.ApproveDevice(ctx, in.Body.UserCode, caller.Session, s.opts.Now()))
	})
}
func (s *Server) cliResponse(login access.Login) (*cliLoginOutput, error) {
	token, err := s.opts.Signer.IssueCLI(login.Session.Account, login.Session.ID, s.opts.Now())
	if err != nil {
		return nil, err
	}
	return &cliLoginOutput{"no-store", access.CLILogin{AccessToken: token, RefreshToken: login.Token, Account: login.Session.Account, Expires: s.opts.Now().Add(5 * time.Minute)}}, nil
}
