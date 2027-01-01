//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestFederationRejectsConfigurationChangedDuringDiscovery(t *testing.T) {
	for _, change := range []string{"disable", "audience", "subject", "attribute", "replace", "delete", "database-error"} {
		t.Run(change, func(t *testing.T) {
			s, database := authStore(t)
			issuer := newTestIssuer(t)
			entered, resume := make(chan struct{}), make(chan struct{})
			var release sync.Once
			unblock := func() { release.Do(func() { close(resume) }) }
			discovery := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				select {
				case <-resume:
					issuer.server.Config.Handler.ServeHTTP(w, r)
				case <-r.Context().Done():
				}
			}))
			defer discovery.Close()
			defer unblock()
			federation := setupFederation(t, s, issuer, "https://ordos.example")
			federation.DiscoveryURL = discovery.URL + "/.well-known/openid-configuration"
			if err := s.PutFederation(t.Context(), federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
				t.Fatal(err)
			}
			principal := access.EncodeFederationPrincipal(federation.ID, "team", "core")
			if err := createBinding(s, t.Context(), principal, access.Everywhere(access.RoleViewer), "root"); err != nil {
				t.Fatal(err)
			}
			token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
			result := make(chan error, 1)
			go func() {
				_, err := s.Identify(t.Context(), token, "")
				result <- err
			}()
			select {
			case <-entered:
			case err := <-result:
				t.Fatalf("authentication ended before discovery: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("discovery did not start")
			}
			switch change {
			case "disable":
				federation.Enabled = false
			case "audience":
				federation.Audiences = []string{"https://different.example"}
			case "subject":
				federation.Subject.Value = "new:{{repo}}"
			case "attribute":
				federation.Attributes[0].Value = "new:{{team}}"
			case "replace", "delete":
				if err := s.DeleteFederation(t.Context(), federation.ID); err != nil {
					t.Fatal(err)
				}
			case "database-error":
				// Fail the recheck query after its read transaction begins.
				if err := database.Write(t.Context(), func(tx *sql.Tx) error {
					_, err := tx.ExecContext(t.Context(), "ALTER TABLE test_auth_federations RENAME TO unavailable_federations")
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if change != "delete" && change != "database-error" {
				if err := s.PutFederation(t.Context(), federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
					t.Fatal(err)
				}
			}
			if change == "replace" {
				if err := createBinding(s, t.Context(), principal, access.Everywhere(access.RoleOperator), "root"); err != nil {
					t.Fatal(err)
				}
			}
			unblock()
			select {
			case err := <-result:
				if change == "database-error" {
					if err == nil || errors.Is(err, access.ErrCredentials) {
						t.Fatalf("failed federation recheck = %v, want backend error", err)
					}
				} else if !errors.Is(err, access.ErrCredentials) {
					t.Fatalf("authentication after %s = %v, want ErrCredentials", change, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("authentication did not finish")
			}
		})
	}
}

func TestFederationIdentifyPreservesInitialDatabaseFailure(t *testing.T) {
	s, database := authStore(t)
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Identify(t.Context(), token, ""); err == nil || errors.Is(err, access.ErrCredentials) {
		t.Fatalf("failed initial federation lookup = %v, want backend error", err)
	}
}
