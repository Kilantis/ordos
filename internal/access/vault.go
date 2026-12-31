package access

import (
	"errors"
	"strconv"
	"time"
)

var (
	ErrNoSecret        = errors.New("secret not found")
	ErrInvalidSecret   = errors.New("invalid secret")
	ErrSecretInUse     = errors.New("secret is referenced by a definition or an active run")
	ErrNoSigningKey    = errors.New("signing key not found")
	ErrSigningKeyInUse = errors.New("signing key is active or may still verify unexpired tokens")
)

// ChangeTag is the ETag of an entry last changed at the given time.
func ChangeTag(at time.Time) string {
	return strconv.Quote(strconv.FormatInt(at.UnixNano(), 36))
}

// SecretMetadata never contains the secret value.
type SecretMetadata struct {
	Key       string    `json:"key"`
	UpdatedAt time.Time `json:"updatedAt"`
	ETag      string    `json:"etag"`
}

type SigningKeyMetadata struct {
	ID        string     `json:"id"`
	Active    bool       `json:"active"`
	CreatedAt time.Time  `json:"createdAt"`
	RetiredAt *time.Time `json:"retiredAt,omitempty"`
}

var (
	ErrNoRegistry      = errors.New("registry credential not found")
	ErrInvalidRegistry = errors.New("invalid registry credential")
)

// RegistryMetadata never contains the password. Listing registries tells an
// operator which hosts are configured and who they authenticate as, which is
// what they need to know without disclosing the credential.
type RegistryMetadata struct {
	Host      string    `json:"host"`
	Username  string    `json:"username"`
	UpdatedAt time.Time `json:"updatedAt"`
	ETag      string    `json:"etag"`
}

// RegistryCredential authenticates image pulls for one host. It carries the
// password and belongs to the launch path, never to an API representation.
type RegistryCredential struct {
	Host     string
	Username string
	Password string
}

// CredentialQuery selects one page by name, without reading secret values.
type CredentialQuery struct {
	Exact  string // Match one key or registry host when checking a write.
	After  string
	Limit  int
	Filter string
	// Prefix keeps the names that start with it. Only parameters support it.
	Prefix     string
	Descending bool
}
