package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"github.com/danielgtaylor/huma/v2"
	"github.com/go-jose/go-jose/v4"
)

// Authentication manages revocable user sessions and service identities.
type Authentication interface {
	ChangeOwnPassword(context.Context, string, string, string, time.Time) error
	ResetPassword(context.Context, string, string) error
	CreateIdentity(context.Context, access.Identity, string) error
	GetIdentity(context.Context, string, string) (access.Identity, error)
	GetServiceAccountByPublicID(context.Context, string) (access.Identity, error)
	UpdateIdentity(context.Context, string, string, access.IdentityPatch) error
	ListIdentities(context.Context, string, string, string, int) ([]access.Identity, error)
	DeleteIdentity(context.Context, string, string) error
	PutKey(context.Context, string, string, string) error
	ListKeys(context.Context, string, string, int) ([]access.ServiceKey, error)
	GetKey(context.Context, string, string) (access.ServiceKey, error)
	DeleteKey(context.Context, string, string) error
	Login(context.Context, string, string, time.Time) (access.Login, error)
	Exchange(context.Context, string, string, time.Time) (access.Login, error)
	Authenticate(context.Context, string, string, bool, bool, time.Time) (access.Caller, error)
	AuthenticateService(context.Context, string, string, time.Time) (access.Caller, error)
	Renew(context.Context, string, string, time.Time) (access.Login, error)
	RevokeSession(context.Context, string, string) error
	ListSessions(context.Context, string, string, int, time.Time) ([]access.Session, error)
}

const sessionCookie = "__Host-ordos-session"

type changePasswordInput struct {
	Body struct {
		Current string `json:"current" minLength:"1" maxLength:"72"`
		Next    string `json:"next" minLength:"12" maxLength:"72"`
	}
}

type loginInput struct {
	Origin string `header:"Origin"`
	Body   struct {
		ID       string `json:"id" minLength:"1" maxLength:"200"`
		Password string `json:"password" minLength:"1" maxLength:"72"`
	}
}
type sessionOutput struct {
	Cookie       string `header:"Set-Cookie"`
	CacheControl string `header:"Cache-Control"`
	Body         access.Login
}
type logoutOutput struct {
	Cookie       string `header:"Set-Cookie"`
	CacheControl string `header:"Cache-Control"`
}
type exchangeInput struct {
	Body struct {
		Assertion string `json:"assertion" minLength:"1" maxLength:"8192"`
	}
}
type exchangeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		AccessToken string    `json:"accessToken"`
		TokenType   string    `json:"tokenType"`
		Expires     time.Time `json:"expires"`
	}
}
type identityInput struct {
	ID   string `path:"id"`
	Body struct {
		Name     string `json:"name,omitempty" maxLength:"200"`
		Enabled  bool   `json:"enabled,omitempty" default:"true"`
		Password string `json:"password" minLength:"12" maxLength:"72"`
	}
}
type serviceIdentityInput struct {
	ID   string `path:"id"`
	Body struct {
		Name    string `json:"name,omitempty" maxLength:"200"`
		Enabled bool   `json:"enabled,omitempty" default:"true"`
	}
}
type identityPatchInput struct {
	ID   string `path:"id"`
	Body access.IdentityPatch
}
type setPasswordInput struct {
	ID   string `path:"id"`
	Body struct {
		Password string `json:"password" minLength:"12" maxLength:"72"`
	}
}

// Principal is who a request comes from.
type Principal struct {
	ID          string              `json:"id,omitempty"`
	Session     string              `json:"session,omitempty"`
	Roles       []access.Assignment `json:"roles"`
	Permissions []access.Permission `json:"permissions" doc:"What the roles grant, everywhere or under their condition."`
	Proof       access.Proof        `json:"proof"`
	CSRF        string              `json:"csrf,omitempty"`
}

type identityIDInput struct {
	ID string `path:"id"`
}
type identitiesInput struct {
	Name  string `query:"name" maxLength:"200" doc:"Literal case-insensitive match on the account ID"`
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type identitiesOutput struct{ Body []access.Identity }
type serviceKeyInput struct {
	ID   string `path:"id"`
	Body struct {
		Mode      string `json:"mode" enum:"register,generate"`
		PublicKey string `json:"publicKey,omitempty" maxLength:"4096"`
	}
}
type createdKeyOutput struct {
	Location     string `header:"Location"`
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		ID          string                     `json:"id"`
		PublicKey   string                     `json:"publicKey"`
		Credentials *access.ServiceCredentials `json:"credentials,omitempty"`
	}
}
type serviceKeyIDInput struct {
	ID  string `path:"id"`
	Key string `path:"key"`
}
type keyOutput struct{ Body []access.ServiceKey }
type sessionsInput struct {
	ID    string `path:"id"`
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type sessionIDInput struct {
	ID      string `path:"id"`
	Session string `path:"session"`
}
type sessionsOutput struct{ Body []access.Session }

func (s *Server) mountAuthentication() {
	public := huma.NewGroup(s.api, userRoutes)
	mountOpen(public, huma.Operation{OperationID: "login", Middlewares: huma.Middlewares{s.auditSignIn}, Method: http.MethodPost, Path: "/auth/login", MaxBodyBytes: 4096, Errors: refusals}, s.login)
	mountOpen(public, huma.Operation{OperationID: "exchange-service-assertion", Middlewares: huma.Middlewares{s.auditSignIn}, Method: http.MethodPost, Path: "/auth/token", MaxBodyBytes: 16384, Errors: refusals}, s.exchangeService)
	mountOpen(public, huma.Operation{
		OperationID: "read-service-account-jwks",
		Summary:     "Read a service account's public keys as a JWKS document",
		Description: "Read current public keys using the account's generated publicId. The account's login ID is not accepted here. No authentication is required.",
		Method:      http.MethodGet, Path: "/iam/serviceAccounts/{publicId}/jwks.json", Errors: refusals,
	}, s.readServiceAccountJWKS)
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)
	mountAuthenticated(group, huma.Operation{OperationID: "current-identity", Method: http.MethodGet, Path: "/auth/me", Errors: refusals}, func(ctx context.Context, _ *struct{}) (*struct{ Body Principal }, error) {
		caller, _ := CallerOf(ctx)
		return &struct{ Body Principal }{Principal{
			ID: caller.ID, Session: caller.Session, Roles: caller.Roles, Permissions: caller.Permissions(), Proof: caller.Proof, CSRF: caller.CSRF,
		}}, nil
	})
	if s.opts.Roles != nil {
		s.mountRoles(group)
	}
	mountAuthenticated(group, huma.Operation{OperationID: "change-own-password", Method: http.MethodPut, Path: "/auth/password", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: refusals}, func(ctx context.Context, in *changePasswordInput) (*struct{}, error) {
		caller, _ := CallerOf(ctx)
		if caller.Proof != access.BySession && caller.Proof != access.ByCLIToken {
			return nil, Refuse(Forbidden, "a user identity is required")
		}
		return nil, s.authError(ctx, s.opts.Authentication.ChangeOwnPassword(ctx, caller.ID, in.Body.Current, in.Body.Next, s.opts.Now()))
	})
	mountAuthenticated(group, huma.Operation{OperationID: "renew-session", Method: http.MethodPost, Path: "/auth/renew", Metadata: auditedAs(unaudited), Errors: refusals}, s.renewSession)
	mountAuthenticated(group, huma.Operation{OperationID: "logout", Method: http.MethodPost, Path: "/auth/logout", DefaultStatus: http.StatusNoContent, Errors: refusals}, s.logout)
	mountAuthenticated(group, huma.Operation{OperationID: "list-own-sessions", Method: http.MethodGet, Path: "/auth/sessions", Errors: refusals}, func(ctx context.Context, in *identitiesInput) (*sessionsOutput, error) {
		caller, _ := CallerOf(ctx)
		if caller.ID == "" {
			return nil, Refuse(Forbidden, "an account identity is required")
		}
		items, err := s.opts.Authentication.ListSessions(ctx, caller.ID, in.After, in.Limit, s.opts.Now())
		return &sessionsOutput{Body: items}, s.authError(ctx, err)
	})
	mountAuthenticated(group, huma.Operation{OperationID: "revoke-own-session", Method: http.MethodDelete, Path: "/auth/sessions/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *identityIDInput) (*struct{}, error) {
		caller, _ := CallerOf(ctx)
		if caller.ID == "" {
			return nil, Refuse(Forbidden, "an account identity is required")
		}
		return nil, s.authError(ctx, s.opts.Authentication.RevokeSession(ctx, in.ID, caller.ID))
	})
	// User and service-account routes have separate permissions, and listing
	// an account's sessions is separate again from listing the accounts.
	getByKind := map[string]access.Permission{"user": access.IAMUsersGet, "service": access.IAMServiceAccountsGet}
	listByKind := map[string]access.Permission{"user": access.IAMUsersList, "service": access.IAMServiceAccountsList}
	createByKind := map[string]access.Permission{"user": access.IAMUsersCreate, "service": access.IAMServiceAccountsCreate}
	updateByKind := map[string]access.Permission{"user": access.IAMUsersUpdate, "service": access.IAMServiceAccountsUpdate}
	deleteByKind := map[string]access.Permission{"user": access.IAMUsersDelete, "service": access.IAMServiceAccountsDelete}
	listSessionsByKind := map[string]access.Permission{"user": access.IAMUsersSessionsList, "service": access.IAMServiceAccountsSessionsList}
	revokeSessionByKind := map[string]access.Permission{"user": access.IAMUsersSessionsRevoke, "service": access.IAMServiceAccountsSessionsRevoke}
	for _, kind := range []string{"user", "service"} {
		path := "/iam/users"
		resource := "user"
		if kind == "service" {
			path = "/iam/serviceAccounts"
			resource = "service-account"
		}
		mount(group, listByKind[kind], huma.Operation{OperationID: "list-" + resource + "s", Method: http.MethodGet, Path: path, Errors: refusals}, func(ctx context.Context, in *identitiesInput) (*identitiesOutput, error) {
			items, err := s.opts.Authentication.ListIdentities(ctx, kind, in.Name, in.After, in.Limit)
			if err != nil {
				return nil, s.authError(ctx, err)
			}
			return &identitiesOutput{Body: items}, nil
		})
		mount(group, getByKind[kind], huma.Operation{OperationID: "get-" + resource, Method: http.MethodGet, Path: path + "/{id}", Errors: refusals}, func(ctx context.Context, in *identityIDInput) (*struct{ Body access.Identity }, error) {
			account, err := s.opts.Authentication.GetIdentity(ctx, in.ID, kind)
			return &struct{ Body access.Identity }{account}, s.authError(ctx, err)
		})
		createOp := huma.Operation{OperationID: "create-" + resource, Method: http.MethodPost, Path: path + "/{id}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: refusals}
		if kind == "service" {
			mount(group, createByKind[kind], createOp, func(ctx context.Context, in *serviceIdentityInput) (*struct{}, error) {
				return nil, s.authError(ctx, s.opts.Authentication.CreateIdentity(ctx, access.Identity{ID: in.ID, Kind: kind, Name: in.Body.Name, Enabled: in.Body.Enabled}, ""))
			})
		} else {
			mount(group, createByKind[kind], createOp, func(ctx context.Context, in *identityInput) (*struct{}, error) {
				return nil, s.authError(ctx, s.opts.Authentication.CreateIdentity(ctx, access.Identity{ID: in.ID, Kind: kind, Name: in.Body.Name, Enabled: in.Body.Enabled}, in.Body.Password))
			})
		}
		mount(group, updateByKind[kind], huma.Operation{OperationID: "update-" + resource, Method: http.MethodPatch, Path: path + "/{id}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: refusals}, func(ctx context.Context, in *identityPatchInput) (*struct{}, error) {
			return nil, s.authError(ctx, s.opts.Authentication.UpdateIdentity(ctx, in.ID, kind, in.Body))
		})
		mount(group, deleteByKind[kind], huma.Operation{OperationID: "delete-" + kind, Method: http.MethodDelete, Path: path + "/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *identityIDInput) (*struct{}, error) {
			return nil, s.authError(ctx, s.opts.Authentication.DeleteIdentity(ctx, in.ID, kind))
		})
		mount(group, listSessionsByKind[kind], huma.Operation{OperationID: "list-" + kind + "-sessions", Method: http.MethodGet, Path: path + "/{id}/sessions", Errors: refusals}, func(ctx context.Context, in *sessionsInput) (*sessionsOutput, error) {
			if _, err := s.opts.Authentication.GetIdentity(ctx, in.ID, kind); err != nil {
				return nil, s.authError(ctx, err)
			}
			items, err := s.opts.Authentication.ListSessions(ctx, in.ID, in.After, in.Limit, s.opts.Now())
			return &sessionsOutput{Body: items}, s.authError(ctx, err)
		})
		mount(group, revokeSessionByKind[kind], huma.Operation{OperationID: "revoke-" + kind + "-session", Method: http.MethodDelete, Path: path + "/{id}/sessions/{session}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *sessionIDInput) (*struct{}, error) {
			if _, err := s.opts.Authentication.GetIdentity(ctx, in.ID, kind); err != nil {
				return nil, s.authError(ctx, err)
			}
			return nil, s.authError(ctx, s.opts.Authentication.RevokeSession(ctx, in.Session, in.ID))
		})
	}
	mount(group, access.IAMUsersResetPassword, huma.Operation{OperationID: "reset-user-password", Method: http.MethodPost, Path: "/iam/users/{id}:resetPassword", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: refusals}, func(ctx context.Context, in *setPasswordInput) (*struct{}, error) {
		return nil, s.authError(ctx, s.opts.Authentication.ResetPassword(ctx, in.ID, in.Body.Password))
	})

	mount(group, access.IAMServiceAccountsGet, huma.Operation{OperationID: "list-service-keys", Method: http.MethodGet, Path: "/iam/serviceAccounts/{id}/keys", Errors: refusals}, func(ctx context.Context, in *sessionsInput) (*keyOutput, error) {
		keys, err := s.opts.Authentication.ListKeys(ctx, in.ID, in.After, in.Limit)
		return &keyOutput{Body: keys}, s.authError(ctx, err)
	})
	mount(group, access.IAMServiceAccountsGet, huma.Operation{OperationID: "get-service-key", Method: http.MethodGet, Path: "/iam/serviceAccounts/{id}/keys/{key}", Errors: refusals}, func(ctx context.Context, in *serviceKeyIDInput) (*struct{ Body access.ServiceKey }, error) {
		key, err := s.opts.Authentication.GetKey(ctx, in.ID, in.Key)
		return &struct{ Body access.ServiceKey }{key}, s.authError(ctx, err)
	})
	mount(group, access.IAMServiceAccountsKeysCreate, huma.Operation{OperationID: "create-service-key", Method: http.MethodPost, Path: "/iam/serviceAccounts/{id}/keys", DefaultStatus: http.StatusCreated, MaxBodyBytes: 8192, Errors: refusals}, func(ctx context.Context, in *serviceKeyInput) (*createdKeyOutput, error) {
		if in.Body.Mode == "generate" && in.Body.PublicKey != "" {
			return nil, Refuse(InvalidArgument, "generate does not accept publicKey")
		}
		account, err := s.opts.Authentication.GetIdentity(ctx, in.ID, "service")
		if err != nil {
			return nil, s.authError(ctx, err)
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, s.authError(ctx, err)
		}
		keyID := hex.EncodeToString(id[:])
		out := &createdKeyOutput{CacheControl: "no-store", Location: "/api/v1/iam/serviceAccounts/" + url.PathEscape(in.ID) + "/keys/" + keyID}
		out.Body.ID = keyID
		out.Body.PublicKey = in.Body.PublicKey
		if in.Body.Mode == "generate" {
			credentials, public, err := access.GenerateServiceCredentials(in.ID, keyID)
			if err != nil {
				return nil, s.authError(ctx, err)
			}
			credentials.PublicID = account.PublicID
			credentials.JWKSURL = s.opts.APIURL + "/api/v1/iam/serviceAccounts/" + account.PublicID + "/jwks.json"
			out.Body.Credentials = &credentials
			out.Body.PublicKey = public
		}
		if _, err := access.ParseServicePublicKey(out.Body.PublicKey); err != nil {
			return nil, Refuse(InvalidArgument, err.Error())
		}
		if err := s.opts.Authentication.PutKey(ctx, in.ID, keyID, out.Body.PublicKey); err != nil {
			return nil, s.authError(ctx, err)
		}
		audit.Changed(ctx, "/iam/serviceAccounts/"+in.ID+"/keys/"+keyID)
		return out, nil
	})
	mount(group, access.IAMServiceAccountsKeysDelete, huma.Operation{OperationID: "delete-service-key", Method: http.MethodDelete, Path: "/iam/serviceAccounts/{id}/keys/{key}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *serviceKeyIDInput) (*struct{}, error) {
		return nil, s.authError(ctx, s.opts.Authentication.DeleteKey(ctx, in.ID, in.Key))
	})
}

func (s *Server) operatorSecurity(op *huma.Operation) {
	op.Security = []map[string][]string{{"operatorToken": {}}}
	if s.opts.Authentication != nil {
		browser := map[string][]string{"sessionCookie": {}}
		if op.Method != http.MethodGet && op.Method != http.MethodHead && op.Method != http.MethodOptions {
			browser["csrfToken"] = []string{}
		}
		op.Security = append(op.Security, browser)
	}
}

func (s *Server) login(ctx context.Context, in *loginInput) (*sessionOutput, error) {
	if err := s.opts.Guard.CheckOrigin(in.Origin); err != nil {
		return nil, s.authError(ctx, err)
	}
	login, err := s.opts.Authentication.Login(ctx, in.Body.ID, in.Body.Password, s.opts.Now())
	if err != nil {
		return nil, s.authError(ctx, err)
	}
	signedIn(ctx, login.Session.Account, access.BySession)
	return sessionResponse(login), nil
}
func sessionResponse(login access.Login) *sessionOutput {
	cookie := (&http.Cookie{Name: sessionCookie, Value: login.Token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: login.Session.Expires}).String()
	return &sessionOutput{Cookie: cookie, CacheControl: "no-store", Body: login}
}
func (s *Server) renewSession(ctx context.Context, _ *struct{}) (*sessionOutput, error) {
	caller, _ := CallerOf(ctx)
	if caller.Proof != access.BySession {
		return nil, Refuse(Forbidden, "a browser session is required")
	}
	login, err := s.opts.Authentication.Renew(ctx, caller.Session, caller.ID, s.opts.Now())
	if err != nil {
		return nil, s.authError(ctx, err)
	}
	return sessionResponse(login), nil
}
func (s *Server) logout(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
	caller, _ := CallerOf(ctx)
	if caller.Proof != access.BySession {
		return nil, Refuse(Forbidden, "a browser session is required")
	}
	if err := s.opts.Authentication.RevokeSession(ctx, caller.Session, caller.ID); err != nil {
		return nil, s.authError(ctx, err)
	}
	return &logoutOutput{Cookie: (&http.Cookie{Name: sessionCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1}).String(), CacheControl: "no-store"}, nil
}
func (s *Server) exchangeService(ctx context.Context, in *exchangeInput) (*exchangeOutput, error) {
	login, err := s.opts.Authentication.Exchange(ctx, in.Body.Assertion, s.opts.APIURL, s.opts.Now())
	if err != nil {
		return nil, s.authError(ctx, err)
	}
	token, err := s.opts.Signer.IssueService(login.Session.Account, login.Session.ID, s.opts.Now())
	if err != nil {
		return nil, s.authError(ctx, err)
	}
	signedIn(ctx, login.Session.Account, access.ByServiceToken)
	out := &exchangeOutput{CacheControl: "no-store"}
	out.Body.AccessToken = token
	out.Body.TokenType = "Bearer"
	out.Body.Expires = login.Session.Expires
	return out, nil
}

type serviceAccountJWKSInput struct {
	PublicID string `path:"publicId"`
}

// Public discovery uses a separate ID so its URL does not expose the account login.
func (s *Server) readServiceAccountJWKS(ctx context.Context, in *serviceAccountJWKSInput) (*jwksOutput, error) {
	account, err := s.opts.Authentication.GetServiceAccountByPublicID(ctx, in.PublicID)
	if err != nil {
		return nil, s.authError(ctx, err)
	}
	set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{}}
	after := ""
	for {
		keys, err := s.opts.Authentication.ListKeys(ctx, account.ID, after, 200)
		if err != nil {
			return nil, s.authError(ctx, err)
		}
		for _, key := range keys {
			public, err := access.ParseServicePublicKey(key.PublicKey)
			if err != nil {
				return nil, s.authError(ctx, err)
			}
			set.Keys = append(set.Keys, jose.JSONWebKey{Key: public, KeyID: key.ID, Use: "sig", Algorithm: "EdDSA"})
		}
		if len(keys) < 200 {
			break
		}
		after = keys[len(keys)-1].ID
	}
	out, err := rawJWKS(set)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "encode service account JWKS", err)
	}
	out.CacheControl = "max-age=60"
	return &out, nil
}

func (s *Server) authError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, access.ErrLoginBusy) {
		return huma.ErrorWithHeaders(Refuse(RateLimited, "too many login attempts", WithRetryAfter(1)), http.Header{"Retry-After": {"1"}})
	}
	if errors.Is(err, access.ErrCredentials) {
		return Refuse(Forbidden, "invalid or expired credentials")
	}
	if errors.Is(err, access.ErrNoIdentity) {
		return Refuse(NotFound, "identity, key or session not found")
	}
	if errors.Is(err, access.ErrKeyExists) {
		return Refuse(Conflict, "service key already exists; choose a new key ID")
	}
	if errors.Is(err, access.ErrIdentityExists) {
		return Refuse(Conflict, "identity already exists")
	}
	if errors.Is(err, access.ErrLastAdministrator) {
		return Refuse(Conflict, "the last administrator cannot be removed or demoted")
	}
	if errors.Is(err, access.ErrInvalidIdentity) || errors.Is(err, access.ErrNoRole) {
		return Refuse(InvalidArgument, err.Error())
	}
	return translateError(ctx, s.opts.Log, "authentication", err)
}
