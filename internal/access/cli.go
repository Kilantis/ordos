package access

import (
	"errors"
	"time"
)

var ErrAuthorizationPending = errors.New("authorization pending")

type DeviceAuthorization struct {
	DeviceCode      string `json:"deviceCode"`
	UserCode        string `json:"userCode"`
	VerificationURI string `json:"verificationURI"`
	ExpiresIn       int    `json:"expiresIn"`
	Interval        int    `json:"interval"`
}

type CLILogin struct {
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	Account      string    `json:"account,omitempty"`
	Expires      time.Time `json:"expires,omitempty"`
	Pending      bool      `json:"pending,omitempty"`
}

// CLI access has its own token type: neither a cookie nor a service assertion
// can be substituted for it.
func (s *Signer) IssueCLI(account, session string, at time.Time) (string, error) {
	if account == "" || session == "" {
		return "", ErrCredentials
	}
	return s.signToken("cli-access+jwt", accessTokenClaims{account, session, at.Add(5 * time.Minute).Unix()})
}
func (s *Signer) ParseCLI(token string, at time.Time) (string, string, error) {
	var c accessTokenClaims
	if s.verifyToken(token, "cli-access+jwt", &c) != nil || c.Subject == "" || c.Session == "" || c.Expiry <= at.Unix() {
		return "", "", ErrCredentials
	}
	return c.Subject, c.Session, nil
}
