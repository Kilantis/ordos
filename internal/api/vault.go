package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"github.com/danielgtaylor/huma/v2"
)

// Secrets manages named values without exposing plaintext reads.
type Secrets interface {
	ListSecrets(context.Context, access.CredentialQuery) ([]access.SecretMetadata, error)
	PutSecret(ctx context.Context, key, value string, allowMissing bool) error
	DeleteSecret(context.Context, string) error
}

// Registries manages image-pull credentials without exposing their passwords.
// Listing returns hosts and usernames only: an operator needs to know which
// registries are configured, not what authenticates against them.
type Registries interface {
	ListRegistries(context.Context, access.CredentialQuery) ([]access.RegistryMetadata, error)
	PutRegistry(ctx context.Context, host, username, password string, allowMissing bool) error
	DeleteRegistry(ctx context.Context, host string) error
}

// SigningKeys rotates the live signer together with its durable key registry.
// The implementation must serialize persistence and replacement of the signer.
type SigningKeys interface {
	ListSigningKeys(context.Context, string, int) ([]access.SigningKeyMetadata, error)
	RotateSigningKey(context.Context) (access.SigningKeyMetadata, error)
	DeleteSigningKey(context.Context, string, bool) error
}

// WorkloadKeys manages the RSA keys behind outgoing workload identity
// tokens: a distinct namespace from SigningKeys' internal HS256 keyring,
// with its own WorkloadKeys permissions.
type WorkloadKeys interface {
	ListWorkloadKeys(context.Context, string, int) ([]access.SigningKeyMetadata, error)
	RotateWorkloadKey(context.Context) (access.SigningKeyMetadata, error)
	DeleteWorkloadKey(context.Context, string, bool) error
}

type secretListInput struct {
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type credentialListInput struct {
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Name  string `query:"name" maxLength:"512"`
	Order string `query:"order" default:"asc" enum:"asc,desc"`
}
type secretKeyInput struct {
	IfMatch string `header:"If-Match"`
	Key     string `path:"key" minLength:"1" maxLength:"200"`
}
type putSecretInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Key          string `path:"key" minLength:"1" maxLength:"200"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Value string `json:"value" minLength:"1" maxLength:"65536"`
	}
}
type secretListOutput struct{ Body []access.SecretMetadata }
type signingListOutput struct{ Body []access.SigningKeyMetadata }
type signingOutput struct{ Body access.SigningKeyMetadata }
type signingDeleteInput struct {
	ID    string `path:"id"`
	Force bool   `query:"force"`
}

type registryHostInput struct {
	IfMatch string `header:"If-Match"`
	Host    string `path:"host" minLength:"1" maxLength:"512" doc:"Registry host as it appears in an image reference, such as registry.example or registry.example:5000. Use docker.io for unqualified images."`
}
type putRegistryInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Host         string `path:"host" minLength:"1" maxLength:"512"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Username string `json:"username" minLength:"1" maxLength:"512"`
		Password string `json:"password" minLength:"1" maxLength:"512" doc:"Registry password or access token. It is stored encrypted and never returned."`
	}
}
type registryListOutput struct{ Body []access.RegistryMetadata }

func (s *Server) mountVault() {
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)
	mount(group, access.SecretsList, huma.Operation{OperationID: "list-secrets", Method: http.MethodGet, Path: "/secrets", Errors: refusals}, func(ctx context.Context, in *credentialListInput) (*secretListOutput, error) {
		items, err := s.opts.Secrets.ListSecrets(ctx, access.CredentialQuery{After: in.After, Limit: in.Limit, Filter: in.Name, Descending: in.Order == "desc"})
		return &secretListOutput{Body: items}, s.vaultError(ctx, err)
	})
	mount(group, access.SecretsUpdate, huma.Operation{
		OperationID: "put-secret", Summary: "Create or replace a secret",
		Description: "Fails with 404 unless the key already exists, or allowMissing=true is given to create it. " + conditionalWrite,
		Method:      http.MethodPut, Path: "/secrets/{key}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 512 << 10, Errors: conditionalRefusals,
	}, func(ctx context.Context, in *putSecretInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		create, version, err := optionalPrecondition(in.IfMatch, in.IfNoneMatch, in.AllowMissing)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "secrets", in.Key, create, version); err != nil {
			return nil, err
		}
		return nil, s.vaultError(ctx, s.opts.Secrets.PutSecret(ctx, in.Key, in.Body.Value, in.AllowMissing))
	})
	mount(group, access.SecretsDelete, huma.Operation{OperationID: "delete-secret", Method: http.MethodDelete, Path: "/secrets/{key}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *secretKeyInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		version, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "secrets", in.Key, false, version); err != nil {
			return nil, err
		}
		return nil, s.vaultError(ctx, s.opts.Secrets.DeleteSecret(ctx, in.Key))
	})
	mount(group, access.RegistriesList, huma.Operation{OperationID: "list-registries", Summary: "List configured registries", Description: "Return the hosts with a stored credential and the account each authenticates as. Passwords are never returned.", Method: http.MethodGet, Path: "/registries", Errors: refusals}, func(ctx context.Context, in *credentialListInput) (*registryListOutput, error) {
		items, err := s.opts.Registries.ListRegistries(ctx, access.CredentialQuery{After: in.After, Limit: in.Limit, Filter: in.Name, Descending: in.Order == "desc"})
		return &registryListOutput{Body: items}, s.vaultError(ctx, err)
	})
	mount(group, access.RegistriesUpdate, huma.Operation{OperationID: "put-registry", Summary: "Create or replace a registry credential", Description: "Fails with 404 unless the host already has a credential, or allowMissing=true is given to create it. It applies to the next image pull; running jobs are unaffected. " + conditionalWrite, Method: http.MethodPut, Path: "/registries/{host}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 8 << 10, Errors: conditionalRefusals}, func(ctx context.Context, in *putRegistryInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		create, version, err := optionalPrecondition(in.IfMatch, in.IfNoneMatch, in.AllowMissing)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "registries", in.Host, create, version); err != nil {
			return nil, err
		}
		return nil, s.vaultError(ctx, s.opts.Registries.PutRegistry(ctx, in.Host, in.Body.Username, in.Body.Password, in.AllowMissing))
	})
	mount(group, access.RegistriesDelete, huma.Operation{OperationID: "delete-registry", Summary: "Delete a registry credential", Description: "Remove the credential for this host. Its images are pulled anonymously afterwards.", Method: http.MethodDelete, Path: "/registries/{host}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *registryHostInput) (*struct{}, error) {
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		version, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		if err := s.checkCredentialVersion(ctx, "registries", in.Host, false, version); err != nil {
			return nil, err
		}
		return nil, s.vaultError(ctx, s.opts.Registries.DeleteRegistry(ctx, in.Host))
	})
	mount(group, access.SigningKeysList, huma.Operation{OperationID: "list-signing-keys", Method: http.MethodGet, Path: "/signingKeys", Errors: refusals}, func(ctx context.Context, in *secretListInput) (*signingListOutput, error) {
		items, err := s.opts.SigningKeys.ListSigningKeys(ctx, in.After, in.Limit)
		return &signingListOutput{Body: items}, s.vaultError(ctx, err)
	})
	mount(group, access.SigningKeysRotate, huma.Operation{OperationID: "rotate-signing-key", Method: http.MethodPost, Path: "/signingKeys:rotate", Errors: refusals}, func(ctx context.Context, _ *struct{}) (*signingOutput, error) {
		item, err := s.opts.SigningKeys.RotateSigningKey(ctx)
		if err == nil {
			audit.Changed(ctx, "/signingKeys/"+item.ID)
		}
		return &signingOutput{Body: item}, s.vaultError(ctx, err)
	})
	mount(group, access.SigningKeysDelete, huma.Operation{OperationID: "delete-signing-key", Method: http.MethodDelete, Path: "/signingKeys/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *signingDeleteInput) (*struct{}, error) {
		return nil, s.vaultError(ctx, s.opts.SigningKeys.DeleteSigningKey(ctx, in.ID, in.Force))
	})
	if s.opts.WorkloadKeys != nil {
		mount(group, access.WorkloadKeysList, huma.Operation{OperationID: "list-workload-keys", Summary: "List workload identity signing keys", Method: http.MethodGet, Path: "/workloadKeys", Errors: refusals}, func(ctx context.Context, in *secretListInput) (*signingListOutput, error) {
			items, err := s.opts.WorkloadKeys.ListWorkloadKeys(ctx, in.After, in.Limit)
			return &signingListOutput{Body: items}, s.vaultError(ctx, err)
		})
		mount(group, access.WorkloadKeysRotate, huma.Operation{OperationID: "rotate-workload-key", Summary: "Rotate the active workload identity signing key", Method: http.MethodPost, Path: "/workloadKeys:rotate", Errors: refusals}, func(ctx context.Context, _ *struct{}) (*signingOutput, error) {
			item, err := s.opts.WorkloadKeys.RotateWorkloadKey(ctx)
			if err == nil {
				audit.Changed(ctx, "/workloadKeys/"+item.ID)
			}
			return &signingOutput{Body: item}, s.vaultError(ctx, err)
		})
		mount(group, access.WorkloadKeysDelete, huma.Operation{OperationID: "delete-workload-key", Summary: "Delete a workload identity signing key", Method: http.MethodDelete, Path: "/workloadKeys/{id}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *signingDeleteInput) (*struct{}, error) {
			return nil, s.vaultError(ctx, s.opts.WorkloadKeys.DeleteWorkloadKey(ctx, in.ID, in.Force))
		})
	}
}

func (s *Server) vaultError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, access.ErrInvalidSecret):
		return Refuse(InvalidArgument, "secret key must contain 1 to 200 bytes without surrounding whitespace; value must contain 1 to 65536 bytes")
	case errors.Is(err, access.ErrInvalidRegistry):
		return Refuse(InvalidArgument, "registry host, username and password must each contain 1 to 512 bytes without surrounding whitespace, and the host must not contain a slash")
	case errors.Is(err, access.ErrNoRegistry):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrNoSecret), errors.Is(err, access.ErrNoSigningKey):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrSecretInUse):
		return refuseUsed(ctx, err)
	case errors.Is(err, access.ErrSigningKeyInUse):
		return Refuse(Conflict, err.Error())
	default:
		return translateError(ctx, s.opts.Log, "manage secrets", err)
	}
}

// checkCredentialVersion refuses a value that changed since the caller read
// it, or that a creation would replace. Without create, an empty version
// accepts any. All operator credential writes, including configuration
// imports, hold configurationMu across the comparison and the mutation.
func (s *Server) checkCredentialVersion(ctx context.Context, kind, name string, create bool, version string) error {
	if !create && version == "" {
		return nil
	}
	query := access.CredentialQuery{Exact: name, Limit: 1}
	missing := access.ErrNoSecret
	var current string
	switch kind {
	case "secrets":
		items, err := s.opts.Secrets.ListSecrets(ctx, query)
		if err != nil {
			return s.vaultError(ctx, err)
		}
		if len(items) > 0 {
			current = items[0].ETag
		}
	case "registries":
		missing = access.ErrNoRegistry
		query.Exact = strings.ToLower(strings.TrimSpace(name))
		items, err := s.opts.Registries.ListRegistries(ctx, query)
		if err != nil {
			return s.vaultError(ctx, err)
		}
		if len(items) > 0 {
			current = items[0].ETag
		}
	case "parameters":
		missing = access.ErrNoParameter
		item, err := s.opts.Parameters.GetParameter(ctx, name)
		if err != nil && !errors.Is(err, missing) {
			return s.parameterError(ctx, err)
		}
		current = item.ETag
	}
	switch {
	case create && current != "":
		return refusePrecondition(AlreadyExists, "the name already exists")
	case !create && current == "":
		return Refuse(NotFound, missing.Error())
	case !create && current != strconv.Quote(version):
		return refusePrecondition(RevisionConflict, "the value changed since it was read")
	}
	return nil
}
