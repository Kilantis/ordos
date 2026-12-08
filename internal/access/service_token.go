package access

import "time"

type accessTokenClaims struct {
	Subject string `json:"sub"`
	Session string `json:"sid"`
	Expiry  int64  `json:"exp"`
}

// IssueService issues a short access JWT. Its session must also remain present
// in the identity store; a valid signature alone does not authorize requests.
func (s *Signer) IssueService(account, session string, at time.Time) (string, error) {
	if account == "" || session == "" {
		return "", ErrCredentials
	}
	return s.signToken("service-access+jwt", accessTokenClaims{account, session, at.Add(5 * time.Minute).Unix()})
}

func (s *Signer) ParseService(token string, at time.Time) (account, session string, err error) {
	var claims accessTokenClaims
	if err := s.verifyToken(token, "service-access+jwt", &claims); err != nil {
		return "", "", ErrCredentials
	}
	if claims.Subject == "" || claims.Session == "" || claims.Expiry <= at.Unix() {
		return "", "", ErrCredentials
	}
	return claims.Subject, claims.Session, nil
}
