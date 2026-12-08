//go:build integration

package store_test

import (
	"bytes"
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func openRegistryVault(t *testing.T) (*authstore.Vault, *db.Database) {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, schema, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	vault, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return vault, database
}

// A stored password is readable only by the launch path, and replacing it takes
// effect immediately: the next pull uses the new credential.
func TestRegistries_StoreResolveAndReplace(t *testing.T) {
	vault, _ := openRegistryVault(t)
	if err := vault.PutRegistry(t.Context(), "Registry.Example", "team", "first-token", "operator", true); err != nil {
		t.Fatalf("store the credential: %v", err)
	}
	listed, err := vault.ListRegistries(t.Context(), access.CredentialQuery{Limit: 50})
	if err != nil {
		t.Fatalf("list registries: %v", err)
	}
	if len(listed) != 1 || listed[0].Host != "registry.example" || listed[0].Username != "team" {
		t.Fatalf("listed registries = %+v, want one lowercase host with its account", listed)
	}
	if listed[0].UpdatedAt.IsZero() {
		t.Error("a stored credential has no update time")
	}

	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "second-token", "operator", false); err != nil {
		t.Fatalf("replace the credential: %v", err)
	}
	resolved, err := vault.ResolveRegistries(t.Context())
	if err != nil {
		t.Fatalf("resolve registries: %v", err)
	}
	if len(resolved) != 1 || resolved[0].Password != "second-token" {
		t.Fatalf("resolved credentials = %d entries, want the replacement", len(resolved))
	}
}

// A PUT to a host with no stored credential fails unless the caller opts into
// creating one.
func TestRegistries_AllowMissing(t *testing.T) {
	vault, _ := openRegistryVault(t)
	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "token", "operator", false); !errors.Is(err, access.ErrNoRegistry) {
		t.Fatalf("put without allowMissing = %v, want ErrNoRegistry", err)
	}
	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "token", "operator", true); err != nil {
		t.Fatalf("put with allowMissing: %v", err)
	}
	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "rotated", "operator", false); err != nil {
		t.Fatalf("put to an existing host without allowMissing: %v", err)
	}
}

// Deleting a credential leaves anonymous pulls, and deleting an unknown host is
// reported rather than silently accepted.
func TestRegistries_Delete(t *testing.T) {
	vault, _ := openRegistryVault(t)
	if err := vault.DeleteRegistry(t.Context(), "registry.example", "operator"); !errors.Is(err, access.ErrNoRegistry) {
		t.Fatalf("delete an unknown host: got %v, want ErrNoRegistry", err)
	}
	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "token", "operator", true); err != nil {
		t.Fatalf("store the credential: %v", err)
	}
	if err := vault.DeleteRegistry(t.Context(), "registry.example", "operator"); err != nil {
		t.Fatalf("delete the credential: %v", err)
	}
	resolved, err := vault.ResolveRegistries(t.Context())
	if err != nil {
		t.Fatalf("resolve registries: %v", err)
	}
	if len(resolved) != 0 {
		t.Errorf("resolved credentials after deletion = %+v, want none", resolved)
	}
}

// Registry administration is auditable like every other credential operation.
func TestRegistries_RecordedInTheAudit(t *testing.T) {
	vault, _ := openRegistryVault(t)
	if err := vault.PutRegistry(t.Context(), "registry.example", "team", "token", "operator", true); err != nil {
		t.Fatal(err)
	}
	if err := vault.DeleteRegistry(t.Context(), "registry.example", "operator"); err != nil {
		t.Fatal(err)
	}
	entries, err := vault.ListAudit(t.Context(), access.AuditQuery{Limit: 50})
	if err != nil {
		t.Fatalf("read the audit: %v", err)
	}
	var operations []string
	for _, entry := range entries {
		if entry.Key == "registry.example" {
			operations = append(operations, entry.Operation)
		}
	}
	if len(operations) != 2 || operations[0] != "registry.put" || operations[1] != "registry.delete" {
		t.Errorf("audited operations = %v, want registry.put then registry.delete", operations)
	}
}

// Values that cannot describe a registry account are refused without being
// echoed back, so a mistyped password never reaches a diagnostic.
func TestRegistries_RefuseInvalidFields(t *testing.T) {
	vault, _ := openRegistryVault(t)
	for name, attempt := range map[string][3]string{
		"empty host":      {"", "team", "token"},
		"empty username":  {"registry.example", "", "token"},
		"empty password":  {"registry.example", "team", ""},
		"host with path":  {"registry.example/tools", "team", "token"},
		"padded password": {"registry.example", "team", " token"},
	} {
		err := vault.PutRegistry(t.Context(), attempt[0], attempt[1], attempt[2], "operator", true)
		if !errors.Is(err, access.ErrInvalidRegistry) {
			t.Errorf("%s: got %v, want ErrInvalidRegistry", name, err)
		}
	}
}
