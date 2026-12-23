package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/oidcclient"
	"github.com/danielgtaylor/huma/v2"
)

type oidcStatus struct {
	Body struct {
		Enabled bool `json:"enabled"`
	}
}
type oidcStart struct {
	Mode   string `cookie:"__Host-ordos-oidc-mode"`
	Prompt string `query:"prompt" enum:"login"`
	Next   string `query:"next" maxLength:"2048"`
}
type oidcCallback struct {
	Error  string `query:"error"`
	Cookie string `cookie:"__Host-ordos-oidc"`
	State  string `query:"state"`
	Code   string `query:"code"`
	Issuer string `query:"iss"`
}
type oidcRedirect struct {
	Location string   `header:"Location"`
	Cookies  []string `header:"Set-Cookie"`
	Cache    string   `header:"Cache-Control"`
	Referrer string   `header:"Referrer-Policy"`
}

func (s *Server) mountOIDC(public huma.API) {
	mountOpen(public, huma.Operation{OperationID: "oidc-status", Method: http.MethodGet, Path: "/auth/oidc"}, func(context.Context, *struct{}) (*oidcStatus, error) {
		out := &oidcStatus{}
		out.Body.Enabled = s.opts.OIDC != nil
		return out, nil
	})
	mountOpen(public, huma.Operation{OperationID: "oidc-start", Method: http.MethodGet, Path: "/auth/oidc/start", DefaultStatus: http.StatusSeeOther}, s.startOIDC)
	// Providers may return extension parameters such as session_state.
	mountOpen(public, huma.Operation{SkipValidateParams: true, OperationID: "oidc-callback", Method: http.MethodGet, Path: "/auth/oidc/callback", DefaultStatus: http.StatusSeeOther}, s.finishOIDC)
}

func transactionCookie(value string, age int) string {
	return (&http.Cookie{Name: "__Host-ordos-oidc", Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: age}).String()
}

func redirectOIDC(location string, cookies ...string) *oidcRedirect {
	return &oidcRedirect{Location: location, Cookies: cookies, Cache: "no-store", Referrer: "no-referrer"}
}

const oidcFailure = "/sign-in?oidc=failed"

func (s *Server) startOIDC(ctx context.Context, in *oidcStart) (*oidcRedirect, error) {
	if s.opts.OIDC == nil {
		return redirectOIDC(oidcFailure), nil
	}
	target, cookie, err := s.opts.OIDC.Begin(ctx, in.Next, in.Prompt == "login" || in.Mode == "reauth", s.opts.Now())
	if err != nil {
		return redirectOIDC(oidcFailure), nil
	}
	return redirectOIDC(target, transactionCookie(cookie, int(oidcclient.Lifetime.Seconds()))), nil
}

func (s *Server) finishOIDC(ctx context.Context, in *oidcCallback) (*oidcRedirect, error) {
	if s.opts.OIDC == nil {
		return redirectOIDC(oidcFailure), nil
	}
	if in.Error != "" {
		in.Code = ""
	}
	account, next, err := s.opts.OIDC.Complete(ctx, in.Cookie, in.State, in.Code, in.Issuer, s.opts.Now())
	if err != nil {
		return redirectOIDC(oidcFailure), nil
	}
	login, err := s.opts.Authentication.LoginOIDC(ctx, account, s.opts.Now())
	if err != nil {
		return redirectOIDC(oidcFailure, transactionCookie("", -1)), nil
	}
	return redirectOIDC(next, transactionCookie("", -1), oidcMode("active"), sessionResponse(login).Cookies[0]), nil
}

// This cookie only controls browser navigation. It grants no access.
type logoutInput struct {
	Mode string `cookie:"__Host-ordos-oidc-mode"`
}

func oidcMode(mode string) string {
	age := 365 * 24 * 60 * 60
	if mode == "" {
		age = -1
	}
	return (&http.Cookie{Name: "__Host-ordos-oidc-mode", Value: mode, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: age}).String()
}
