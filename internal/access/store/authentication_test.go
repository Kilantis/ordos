//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func authStore(t *testing.T) (*authstore.Store, *db.Database) {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "auth.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, files, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	store, err := authstore.New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	return store, database
}

func TestStoresIsolatePrefixes(t *testing.T) {
	s, database := authStore(t)
	ctx := t.Context()
	name, files, err := authstore.Schema("other_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, files); err != nil {
		t.Fatal(err)
	}
	other, err := authstore.New(database, "other_")
	if err != nil {
		t.Fatal(err)
	}
	identity := access.Identity{ID: "builder", Kind: "service", Roles: []access.Role{access.RoleViewer}}
	if err := s.SaveIdentity(ctx, identity, "", true); err != nil {
		t.Fatal(err)
	}
	items, err := other.ListIdentities(ctx, "service", "", "", 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("prefix leak=%v %v", items, err)
	}
	if _, err := authstore.New(database, "bad-prefix"); err == nil {
		t.Fatal("invalid prefix accepted")
	}
}

func TestPasswordChangeRevokesSessions(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	now := time.Now()
	identity := access.Identity{ID: "alice", Kind: "user", Roles: []access.Role{access.RoleViewer}}
	if err := s.SaveIdentity(ctx, identity, "old correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	login, err := s.Login(ctx, identity.ID, "old correct horse battery", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveIdentity(ctx, identity, "new correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, login.Token, login.CSRF, true, true, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("password change retained old session: %v", err)
	}
	if _, err := s.Login(ctx, identity.ID, "old correct horse battery", now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("old password accepted: %v", err)
	}
	if _, err := s.Login(ctx, identity.ID, "new correct horse battery", now); err != nil {
		t.Fatalf("new password refused: %v", err)
	}
}

func TestSessionRotationCSRFAndRoleRevocation(t *testing.T) {
	s, database := authStore(t)
	ctx := t.Context()
	now := time.Now().UTC()
	identity := access.Identity{ID: "alice", Kind: "user", Roles: []access.Role{access.RoleOperator}}
	if err := s.SaveIdentity(ctx, identity, "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, identity.ID, "wrong", now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	login, err := s.Login(ctx, identity.ID, "correct horse battery", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, csrf := range []string{"", "wrong"} {
		if _, err := s.Authenticate(ctx, login.Token, csrf, true, true, now); !errors.Is(err, access.ErrCredentials) {
			t.Fatalf("csrf %q: %v", csrf, err)
		}
	}
	caller, err := s.Authenticate(ctx, login.Token, login.CSRF, true, true, now)
	if err != nil || caller.ID != "alice" {
		t.Fatalf("caller=%+v err=%v", caller, err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", false, false, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("browser credential accepted as service: %v", err)
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var tokenHash, csrfHash, password []byte
		if err := tx.QueryRowContext(ctx, "SELECT token_hash,csrf_hash,password FROM test_auth_sessions JOIN test_auth_identities ON account_id=test_auth_identities.id").Scan(&tokenHash, &csrfHash, &password); err != nil {
			return err
		}
		if string(tokenHash) == login.Token || string(csrfHash) == login.CSRF || string(password) == "correct horse battery" {
			t.Fatal("plaintext credential stored")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	renewed, err := s.Renew(ctx, caller.Session, caller.ID, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Token == login.Token || renewed.CSRF == login.CSRF {
		t.Fatal("renewal reused secrets")
	}
	if _, err := s.Authenticate(ctx, login.Token, login.CSRF, true, true, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("old session survived renewal: %v", err)
	}
	if _, err := s.Authenticate(ctx, renewed.Token, renewed.CSRF, true, true, renewed.Session.Expires); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("expired session accepted: %v", err)
	}
	if err := s.SaveIdentity(ctx, access.Identity{ID: "backup", Kind: "user", Roles: []access.Role{access.RoleOperator}}, "backup correct password", true); err != nil {
		t.Fatal(err)
	}
	identity.Roles = []access.Role{access.RoleViewer}
	if err := s.SaveIdentity(ctx, identity, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, renewed.Token, renewed.CSRF, true, true, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("role edit kept session: %v", err)
	}
	if _, err := s.Login(ctx, identity.ID, "correct horse battery", now); err != nil {
		t.Fatalf("role-only edit lost password: %v", err)
	}
}

func TestServiceAssertionReplayRotationAndDeletion(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	now := time.Now().UTC()
	account := "builder"
	audience := "https://ordos.example"
	if err := s.SaveIdentity(ctx, access.Identity{ID: account, Kind: "service", Roles: []access.Role{access.RoleUser}}, "", true); err != nil {
		t.Fatal(err)
	}
	credentials, public, err := access.GenerateServiceCredentials(account, "first")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutKey(ctx, account, "first", public); err != nil {
		t.Fatal(err)
	}
	assertion, err := credentials.Assertion(audience, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, assertion, "https://other.example", now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("wrong audience: %v", err)
	}
	if _, err := s.Exchange(ctx, assertion, audience, now.Add(time.Minute)); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("expired assertion: %v", err)
	}
	login, err := s.Exchange(ctx, assertion, audience, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, assertion, audience, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("replay accepted: %v", err)
	}
	caller, err := s.AuthenticateService(ctx, account, login.Session.ID, now)
	if err != nil || caller.ID != account {
		t.Fatalf("caller=%+v err=%v", caller, err)
	}
	if _, err := s.AuthenticateService(ctx, account, login.Session.ID, login.Session.Expires); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("expired access accepted: %v", err)
	}
	second, public2, err := access.GenerateServiceCredentials(account, "second")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutKey(ctx, account, "second", public2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateService(ctx, account, login.Session.ID, now); err != nil {
		t.Fatalf("adding second key revoked first: %v", err)
	}
	if err := s.DeleteKey(ctx, account, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateService(ctx, account, login.Session.ID, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("deleted key token accepted: %v", err)
	}
	assertion2, _ := second.Assertion(audience, now)
	login2, err := s.Exchange(ctx, assertion2, audience, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIdentity(ctx, account, "user"); !errors.Is(err, access.ErrNoIdentity) {
		t.Fatalf("wrong collection deleted service: %v", err)
	}
	if err := s.DeleteIdentity(ctx, account, "service"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateService(ctx, account, login2.Session.ID, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("deleted account accepted: %v", err)
	}
}

func TestIdentityPaginationFiltersBeforeLimit(t *testing.T) {
	s, _ := authStore(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		if err := s.SaveIdentity(ctx, access.Identity{ID: id, Kind: "service", Roles: []access.Role{access.RoleViewer}}, "", true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveIdentity(ctx, access.Identity{ID: "z", Kind: "user", Roles: []access.Role{access.RoleViewer}}, "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListIdentities(ctx, "user", "", "", 1)
	if err != nil || len(items) != 1 || items[0].ID != "z" {
		t.Fatalf("items=%v err=%v", items, err)
	}
}

func TestGetKeyReportsMissingIdentityOrKey(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.CreateIdentity(ctx, access.Identity{ID: "builder", Kind: "service", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	for _, account := range []string{"builder", "missing"} {
		if _, err := s.GetKey(ctx, account, "missing"); !errors.Is(err, access.ErrNoIdentity) {
			t.Errorf("GetKey(%q, missing) = %v, want ErrNoIdentity", account, err)
		}
	}
}
