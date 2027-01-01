//go:build integration

package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"github.com/go-jose/go-jose/v4"
)

// --- Custom roles ------------------------------------------------------

func TestCustomRoles_CRUDAndResolution(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	role := access.CustomRole{Name: "release-approver", Permissions: []access.Permission{access.RunsPause, access.RunsGet}}
	if err := s.PutRole(ctx, role, true); err != nil {
		t.Fatalf("PutRole: %v", err)
	}
	got, err := s.GetRole(ctx, "release-approver")
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if got.Builtin || len(got.Permissions) != 2 {
		t.Fatalf("GetRole = %+v", got)
	}
	resolve := func() access.Caller {
		t.Helper()
		grants, err := s.ResolveGrants(ctx, access.Everywhere("release-approver"))
		if err != nil {
			t.Fatal(err)
		}
		return access.Caller{Grants: grants}
	}
	if caller := resolve(); !caller.Holds(access.RunsPause) || caller.Holds(access.ProjectStandby) {
		t.Fatalf("resolved permissions = %v", caller.Permissions())
	}
	list, err := s.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundBuiltin, foundCustom := false, false
	for _, r := range list {
		if r.Name == "operator" && r.Builtin {
			foundBuiltin = true
		}
		if r.Name == "release-approver" && !r.Builtin {
			foundCustom = true
		}
	}
	if !foundBuiltin || !foundCustom {
		t.Fatalf("ListRoles missing entries: %+v", list)
	}
	if err := s.PutRole(ctx, access.CustomRole{Name: "operator", Permissions: nil}, true); !errors.Is(err, access.ErrBuiltinRole) {
		t.Fatalf("colliding with builtin name = %v, want ErrBuiltinRole", err)
	}

	// Editing the role to drop a permission takes effect on the very next
	// resolution -- no cached snapshot.
	if err := s.PutRole(ctx, access.CustomRole{Name: "release-approver", Permissions: []access.Permission{access.RunsGet}}, false); err != nil {
		t.Fatal(err)
	}
	if caller := resolve(); caller.Holds(access.RunsPause) {
		t.Fatalf("resolved permissions still include a dropped grant: %v", caller.Permissions())
	}
}

func TestCustomRoles_AllowMissing(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	role := access.CustomRole{Name: "new-role", Permissions: []access.Permission{access.RunsGet}}
	if err := s.PutRole(ctx, role, false); !errors.Is(err, access.ErrNoRole) {
		t.Fatalf("put without allowMissing = %v, want ErrNoRole", err)
	}
	if err := s.PutRole(ctx, role, true); err != nil {
		t.Fatalf("put with allowMissing: %v", err)
	}
	role.Permissions = []access.Permission{access.RunsPause}
	if err := s.PutRole(ctx, role, false); err != nil {
		t.Fatalf("put to an existing role without allowMissing: %v", err)
	}
}

func TestCustomRoles_DeleteRefusesWhenReferenced(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.PutRole(ctx, access.CustomRole{Name: "auditor", Permissions: []access.Permission{access.RunsGet}}, true); err != nil {
		t.Fatal(err)
	}
	saveIdentity(t, s, access.Identity{ID: "reader@example.com", Kind: "user", Roles: access.Everywhere("auditor")}, "correct horse battery")
	if err := s.DeleteRole(ctx, "auditor", access.RoleDescriptor{Name: "auditor", Permissions: []access.Permission{access.RunsGet}}.ETag()); !errors.Is(err, access.ErrRoleInUse) {
		t.Fatalf("delete referenced role = %v, want ErrRoleInUse", err)
	}
	if err := assign(t, s, "reader@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, "auditor", access.RoleDescriptor{Name: "auditor", Permissions: []access.Permission{access.RunsGet}}.ETag()); err != nil {
		t.Fatalf("delete unreferenced role: %v", err)
	}
}

func TestCustomRoleKeepsLastAdministrator(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.PutRole(ctx, access.CustomRole{Name: "admin-equivalent", Permissions: []access.Permission{access.IAMBindingsUpdate}}, true); err != nil {
		t.Fatal(err)
	}
	admin := access.Identity{ID: "admin@example.com", Kind: "user", Roles: access.Everywhere("admin-equivalent")}
	saveIdentity(t, s, admin, "correct horse battery")
	if err := s.DeleteIdentity(ctx, admin.ID, "user"); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("delete last admin (custom role) = %v, want ErrLastAdministrator", err)
	}
	if err := assign(t, s, admin.ID, access.Assignment{Role: access.RoleViewer}); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("demote last admin (custom role) = %v, want ErrLastAdministrator", err)
	}
}

// --- Zero-role accounts and IAM bindings --------------------------------

func TestCreateIdentity_HasNoRole(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	saveIdentity(t, s, access.Identity{ID: "nobody@example.com", Kind: "user"}, "correct horse battery")
	items, err := s.ListIdentities(ctx, "user", "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || len(items[0].Roles) != 0 {
		t.Fatalf("ListIdentities = %+v", items)
	}
}

// --- Federations: CRUD, verification success and failure modes ----------

// testIssuer runs a discovery+JWKS server and signs tokens with an RSA key.
type testIssuer struct {
	server   *httptest.Server
	url      string
	caBundle string
	key      *rsa.PrivateKey
	kid      string
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer := &testIssuer{key: key, kid: "test-key-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":   issuer.url,
			"jwks_uri": issuer.url + "/jwks.json",
		})
	})
	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		jwk := jose.JSONWebKey{Key: &issuer.key.PublicKey, KeyID: issuer.kid, Use: "sig", Algorithm: "RS256"}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk}})
	})
	issuer.server = httptest.NewTLSServer(mux)
	issuer.url = issuer.server.URL
	issuer.caBundle = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issuer.server.Certificate().Raw}))
	t.Cleanup(issuer.server.Close)
	return issuer
}

// sign builds a compact RS256 JWS. Use signRaw for duplicate claim keys.
func (i *testIssuer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return i.signRaw(t, payload)
}

func (i *testIssuer) signRaw(t *testing.T, payload []byte) string {
	t.Helper()
	signingKey := jose.JSONWebKey{Key: i.key, KeyID: i.kid, Algorithm: "RS256", Use: "sig"}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: signingKey}, nil)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return compact
}

func baseClaims(issuer, audience string, now time.Time) map[string]any {
	return map[string]any{
		"iss":  issuer,
		"aud":  audience,
		"exp":  now.Add(5 * time.Minute).Unix(),
		"iat":  now.Unix(),
		"repo": "org/name",
		"team": "core",
	}
}

func setupFederation(t *testing.T, s *authstore.Store, issuer *testIssuer, audience string) access.Federation {
	t.Helper()
	federation := access.Federation{
		ID: "test-federation", Name: "Test Federation", Issuer: issuer.url,
		Audiences:  []string{audience},
		CABundle:   issuer.caBundle,
		Attributes: []access.Attribute{{Name: "team", Value: "{{team}}"}, {Name: "repo", Value: "{{repo}}"}},
		Subject:    access.Subject{Value: "{{repo}}:{{team}}"},
		Enabled:    true,
	}
	if err := s.PutFederation(t.Context(), federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatalf("PutFederation: %v", err)
	}
	return federation
}

func TestFederation_VerificationSuccessAndGrantUnion(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")

	principal := access.EncodeFederationPrincipal("test-federation", "team", "core")
	if err := createBinding(s, ctx, principal, access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatalf("CreateBinding team grant: %v", err)
	}
	second := access.EncodeFederationPrincipal("test-federation", "repo", "org/name")
	if err := createBinding(s, ctx, second, access.Everywhere(access.RoleViewer), "root"); err != nil {
		t.Fatalf("CreateBinding repo grant: %v", err)
	}

	token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
	caller, err := s.Identify(ctx, token, "")
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if caller.Proof != access.ByWorkloadFederation {
		t.Fatalf("Proof = %s", caller.Proof)
	}
	// Union of both matched grants (team and repo).
	if !slices.Equal(caller.Roles, access.Everywhere(access.RoleUser, access.RoleViewer)) {
		t.Fatalf("caller roles = %v, want union of both matched grants", caller.Roles)
	}
	// Caller.ID derives from the federation and the rendered subject, not
	// from the matched criterion.
	if caller.ID == principal {
		t.Fatalf("Caller.ID equals the coarse grant-matching principal %s; must derive from subject alone", principal)
	}
}

func TestFederation_DistinctSubjectsWithSameTeamGetDistinctCallerIDs(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	principal := access.EncodeFederationPrincipal("test-federation", "team", "core")
	if err := createBinding(s, ctx, principal, access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatal(err)
	}

	claimsA := baseClaims(issuer.url, "https://ordos.example", time.Now())
	claimsA["repo"] = "org/repo-a"
	claimsB := baseClaims(issuer.url, "https://ordos.example", time.Now())
	claimsB["repo"] = "org/repo-b"

	callerA, err := s.Identify(ctx, issuer.sign(t, claimsA), "")
	if err != nil {
		t.Fatal(err)
	}
	callerB, err := s.Identify(ctx, issuer.sign(t, claimsB), "")
	if err != nil {
		t.Fatal(err)
	}
	if callerA.ID == callerB.ID {
		t.Fatalf("distinct subjects produced the same Caller.ID: %s", callerA.ID)
	}
	if len(callerA.Roles) == 0 || len(callerB.Roles) == 0 {
		t.Fatal("both callers should still match the team=core grant despite distinct identities")
	}
}

// Give the otherwise valid token a matching grant so a missing binding
// cannot mask a failure to reject invalid credentials.
func grantTestTeam(t *testing.T, s *authstore.Store) {
	t.Helper()
	if err := assign(t, s, "fed:test-federation:team:core", access.Assignment{Role: access.RoleViewer}); err != nil {
		t.Fatal(err)
	}
}

func TestFederation_RejectsWrongAudience(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	token := issuer.sign(t, baseClaims(issuer.url, "https://someone-else.example", time.Now()))
	if _, err := s.Identify(ctx, token, ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("wrong audience = %v, want ErrCredentials", err)
	}
}

func TestFederation_RejectsWrongIssuer(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	claims := baseClaims(issuer.url, "https://ordos.example", time.Now())
	claims["iss"] = "https://not-configured.example"
	if _, err := s.Identify(ctx, issuer.sign(t, claims), ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("wrong issuer = %v, want ErrCredentials", err)
	}
}

func TestFederation_RejectsExpiredToken(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	claims := baseClaims(issuer.url, "https://ordos.example", time.Now().Add(-time.Hour))
	if _, err := s.Identify(ctx, issuer.sign(t, claims), ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("expired token = %v, want ErrCredentials", err)
	}
}

func TestFederation_RejectsDisabledFederation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	federation := setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	federation.Enabled = false
	if err := s.PutFederation(ctx, federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatal(err)
	}
	token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
	if _, err := s.Identify(ctx, token, ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("disabled federation = %v, want ErrCredentials", err)
	}
}

func TestFederation_RejectsNoMatchingGrant(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	// No grants created at all.
	token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
	if _, err := s.Identify(ctx, token, ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("no matching grant = %v, want ErrCredentials", err)
	}
}

func TestFederation_RejectsATokenMissingAMappedClaim(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	if err := createBinding(s, ctx, access.EncodeFederationPrincipal("test-federation", "team", "core"), access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatal(err)
	}
	claims := baseClaims(issuer.url, "https://ordos.example", time.Now())
	delete(claims, "repo")
	if _, err := s.Identify(ctx, issuer.sign(t, claims), ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("token missing a mapped claim = %v, want ErrCredentials", err)
	}
}

func TestFederation_RefusesAnUnscopedBinding(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	for _, principal := range []string{"fed:test-federation", "fed:test-federation:team", "fed:test-federation:team:"} {
		if err := createBinding(s, ctx, principal, access.Everywhere(access.RoleUser), "root"); !errors.Is(err, access.ErrInvalidPrincipal) {
			t.Errorf("CreateBinding(%q) = %v, want ErrInvalidPrincipal", principal, err)
		}
	}
}

// A subject binding applies only to the named identity, even within a team.
func TestFederation_SubjectBindingGrantsOneExactIdentity(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	identity := access.EncodeFederationPrincipal("test-federation", access.SubjectAttribute, "org/name:core")
	if err := createBinding(s, ctx, identity, access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatalf("CreateBinding subject grant: %v", err)
	}
	binding, err := s.ReadBindingSet(ctx, access.BindingScope{Principal: identity}, "", 1)
	if err != nil || len(binding.Items) != 1 || binding.Items[0].Principal != identity {
		t.Fatalf("GetBinding = %+v, %v", binding, err)
	}

	caller, err := s.Identify(ctx, issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now())), "")
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if caller.ID != identity || !slices.Equal(caller.Roles, access.Everywhere(access.RoleUser)) {
		t.Fatalf("caller = %+v, want the bound identity holding user", caller)
	}

	other := baseClaims(issuer.url, "https://ordos.example", time.Now())
	other["repo"] = "org/other"
	if _, err := s.Identify(ctx, issuer.sign(t, other), ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("another identity on the same team = %v, want ErrCredentials", err)
	}
}

// An identity grant survives dropping a mapped attribute: it never referred
// to the mapping in the first place.
func TestFederation_SubjectBindingDoesNotOrphanOnMappingEdits(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	federation := setupFederation(t, s, issuer, "https://ordos.example")
	identity := access.EncodeFederationPrincipal("test-federation", access.SubjectAttribute, "org/name:core")
	if err := createBinding(s, ctx, identity, access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatal(err)
	}
	federation.Attributes = nil
	if err := s.PutFederation(ctx, federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatalf("dropping every attribute with only an identity grant: %v", err)
	}
}

func TestFederation_RejectsHS256Token(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: bytes.Repeat([]byte{7}, 32)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(baseClaims(issuer.url, "https://ordos.example", time.Now()))
	signed, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Identify(ctx, compact, ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("HS256 token accepted as a federation candidate: %v", err)
	}
}

func TestFederation_RejectsDuplicateJSONClaimKey(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	grantTestTeam(t, s)
	now := time.Now()
	raw := []byte(`{"iss":"` + issuer.url + `","iss":"` + issuer.url + `","aud":"https://ordos.example","exp":` +
		jsonInt(now.Add(5*time.Minute).Unix()) + `,"iat":` + jsonInt(now.Unix()) + `,"team":"core","repo":"org/name"}`)
	token := issuer.signRaw(t, raw)
	if _, err := s.Identify(ctx, token, ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("duplicate iss claim accepted: %v", err)
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestFederation_AttributeMappingEditRefusesOrphaningAGrant(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	federation := setupFederation(t, s, issuer, "https://ordos.example")
	principal := access.EncodeFederationPrincipal("test-federation", "team", "core")
	if err := createBinding(s, ctx, principal, access.Everywhere(access.RoleUser), "root"); err != nil {
		t.Fatal(err)
	}
	federation.Attributes = federation.Attributes[1:] // drop "team", still required by the grant above
	if err := s.PutFederation(ctx, federation, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); !errors.Is(err, access.ErrAttributeOrphaned) {
		t.Fatalf("dropping a referenced attribute = %v, want ErrAttributeOrphaned", err)
	}
}

func TestFederation_UnknownAttributeRejectedAtGrantCreation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	principal := access.EncodeFederationPrincipal("test-federation", "undeclared", "x")
	if err := createBinding(s, ctx, principal, access.Everywhere(access.RoleUser), "root"); !errors.Is(err, access.ErrUnknownAttribute) {
		t.Fatalf("undeclared attribute = %v, want ErrUnknownAttribute", err)
	}
}

// --- Workload identity tokens --------------------------------------------

func TestWorkloadKeys_IssueAndVerifyRoundtrip(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureWorkloadKey(ctx); err != nil {
		t.Fatal(err)
	}
	job := access.Job{Execution: "e-1", Run: "r-1", Workflow: "w-1", Element: "issue/1", Step: "build", Name: "compile"}
	now := time.Now()
	token, expiresAt, err := v.IssueIdentityToken(ctx, "https://ordos.example", job, "sts.amazonaws.com", now)
	if err != nil {
		t.Fatalf("IssueIdentityToken: %v", err)
	}
	if !expiresAt.Equal(now.Add(access.WorkloadTokenLifetime)) {
		t.Fatalf("expiresAt = %v, want now+%s", expiresAt, access.WorkloadTokenLifetime)
	}
	set, err := v.WorkloadJWKS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 1 {
		t.Fatalf("JWKS keys = %d, want 1", len(set.Keys))
	}
	parsed, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatalf("ParseSigned: %v", err)
	}
	payload, err := parsed.Verify(set.Keys[0])
	if err != nil {
		t.Fatalf("verify with published JWKS: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"run": "r-1", "workflow": "w-1", "element": "issue/1", "step": "build", "job": "compile", "execution": "e-1", "aud": "sts.amazonaws.com", "iss": "https://ordos.example", "sub": "ordos:execution:e-1"} {
		if claims[field] != want {
			t.Errorf("claim %s = %v, want %s", field, claims[field], want)
		}
	}

	// The same issuer and audience can serve different executions.
	other := access.Job{Execution: "e-2", Run: "r-2", Workflow: "w-2", Element: "issue/2", Step: "test", Name: "run"}
	tokenOther, _, err := v.IssueIdentityToken(ctx, "https://ordos.example", other, "sts.amazonaws.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if tokenOther == token {
		t.Fatal("two different jobs produced the same token")
	}
}

func TestWorkloadKeys_RetiredKeyStillVerifiesWithinLifetime(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureWorkloadKey(ctx); err != nil {
		t.Fatal(err)
	}
	job := access.Job{Execution: "e-1", Run: "r-1", Workflow: "w-1", Element: "issue/1", Step: "build", Name: "compile"}
	now := time.Now()
	token, _, err := v.IssueIdentityToken(ctx, "https://ordos.example", job, "aud", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.RotateWorkloadKey(ctx); err != nil {
		t.Fatal(err)
	}
	set, err := v.WorkloadJWKS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 2 {
		t.Fatalf("JWKS after rotation = %d keys, want 2 (active + retained retired)", len(set.Keys))
	}
	parsed, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatal(err)
	}
	var verified bool
	for _, key := range set.Keys {
		if _, err := parsed.Verify(key); err == nil {
			verified = true
		}
	}
	if !verified {
		t.Fatal("token signed by the retired key no longer verifies against published JWKS")
	}
}

func TestFederationMatchesOneOfManyBindings(t *testing.T) {
	s, _ := authStore(t)
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	for i := 0; i < 201; i++ {
		principal := access.EncodeFederationPrincipal("test-federation", "team", fmt.Sprint(i))
		if err := createBinding(s, t.Context(), principal, access.Everywhere(access.RoleViewer), "root"); err != nil {
			t.Fatal(err)
		}
	}
	claims := baseClaims(issuer.url, "https://ordos.example", time.Now())
	claims["team"] = "200"
	caller, err := s.Identify(t.Context(), issuer.sign(t, claims), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(caller.Roles, access.Everywhere(access.RoleViewer)) {
		t.Fatalf("roles: %v", caller.Roles)
	}
}

func TestFederationPreservesNumericSubjects(t *testing.T) {
	s, _ := authStore(t)
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	if err := createBinding(s, t.Context(), access.EncodeFederationPrincipal("test-federation", "team", "core"), access.Everywhere(access.RoleViewer), "root"); err != nil {
		t.Fatal(err)
	}
	var previous string
	for _, value := range []json.Number{"9007199254740992", "9007199254740993"} {
		claims := baseClaims(issuer.url, "https://ordos.example", time.Now())
		claims["repo"] = value
		caller, err := s.Identify(t.Context(), issuer.sign(t, claims), "")
		if err != nil {
			t.Fatal(err)
		}
		if caller.ID == previous {
			t.Fatal("distinct numeric subjects share an identity")
		}
		previous = caller.ID
	}
	for _, name := range []string{"iat", "nbf"} {
		claims := baseClaims(issuer.url, "https://ordos.example", time.Now())
		claims[name] = "invalid date"
		if _, err := s.Identify(t.Context(), issuer.sign(t, claims), ""); !errors.Is(err, access.ErrCredentials) {
			t.Fatalf("invalid %s: %v", name, err)
		}
	}
}

func TestFederationKeysAreIsolatedBetweenStores(t *testing.T) {
	firstStore, _ := authStore(t)
	secondStore, _ := authStore(t)
	firstIssuer, secondIssuer := newTestIssuer(t), newTestIssuer(t)
	setupFederation(t, firstStore, firstIssuer, "https://ordos.example")
	setupFederation(t, secondStore, secondIssuer, "https://ordos.example")
	principal := access.EncodeFederationPrincipal("test-federation", "team", "core")
	for _, store := range []*authstore.Store{firstStore, secondStore} {
		if err := createBinding(store, t.Context(), principal, access.Everywhere(access.RoleViewer), "root"); err != nil {
			t.Fatal(err)
		}
	}
	claims := baseClaims(firstIssuer.url, "https://ordos.example", time.Now())
	if _, err := firstStore.Identify(t.Context(), firstIssuer.sign(t, claims), ""); err != nil {
		t.Fatal(err)
	}
	claims["iss"] = secondIssuer.url
	if _, err := secondStore.Identify(t.Context(), firstIssuer.sign(t, claims), ""); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("key from another store accepted: %v", err)
	}
	if _, err := secondStore.Identify(t.Context(), secondIssuer.sign(t, claims), ""); err != nil {
		t.Fatalf("own issuer rejected: %v", err)
	}
}

func TestRoleEditKeepsLastAdministrator(t *testing.T) {
	s, _ := authStore(t)
	role := access.CustomRole{Name: "account-admin", Permissions: []access.Permission{access.IAMBindingsUpdate}}
	if err := s.PutRole(t.Context(), role, true); err != nil {
		t.Fatal(err)
	}
	saveIdentity(t, s, access.Identity{ID: "admin", Kind: "user", Roles: access.Everywhere("account-admin")}, "administrator password")
	role.Permissions = []access.Permission{access.IAMUsersList}
	if err := s.PutRole(t.Context(), role, false); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("removed last administrator through role edit: %v", err)
	}
	remains, err := s.HasAdministrator(t.Context())
	if err != nil || !remains {
		t.Fatalf("administrator after refused edit: %v, %v", remains, err)
	}
}

func TestSessionManagerCannotReplaceAdministrator(t *testing.T) {
	s, _ := authStore(t)
	role := access.CustomRole{Name: "session-manager", Permissions: []access.Permission{access.IAMUsersSessionsRevoke}}
	if err := s.PutRole(t.Context(), role, true); err != nil {
		t.Fatal(err)
	}
	for _, identity := range []access.Identity{
		{ID: "admin", Kind: "user", Roles: access.Everywhere(access.RoleOperator)},
		{ID: "support", Kind: "user", Roles: access.Everywhere("session-manager")},
	} {
		saveIdentity(t, s, identity, "administrator password")
	}
	if err := s.DeleteIdentity(t.Context(), "admin", "user"); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("deleted the only user able to restore permissions: %v", err)
	}
}

func createBinding(s *authstore.Store, ctx context.Context, principal string, roles []access.Assignment, actor string) error {
	items := []access.Binding{{Principal: principal, Roles: roles}}
	err := s.EditBindingSet(ctx, access.BindingScope{Principal: principal}, access.BindingEdit{Replace: &items, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true}}, access.Caller{ID: actor, Roles: access.Everywhere(access.RoleOperator)})
	return err
}

func TestFederationCombinesConditionsWithoutWideningThem(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	issuer := newTestIssuer(t)
	setupFederation(t, s, issuer, "https://ordos.example")
	role := access.CustomRole{Name: "reader", Permissions: []access.Permission{access.KnowledgeGet, access.RunsGet}}
	if err := s.PutRole(ctx, role, true); err != nil {
		t.Fatal(err)
	}
	docs := access.Assignment{Role: "reader", Condition: access.Condition{Prefix: "docs/"}}
	plans := access.Assignment{Role: "reader", Condition: access.Condition{Prefix: "plans/"}}
	if err := assign(t, s, "fed:test-federation:team:core", docs); err != nil {
		t.Fatal(err)
	}
	if err := assign(t, s, "fed:test-federation:repo:org/name", docs, plans); err != nil {
		t.Fatal(err)
	}
	token := issuer.sign(t, baseClaims(issuer.url, "https://ordos.example", time.Now()))
	caller, err := s.Identify(ctx, token, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(caller.Roles, []access.Assignment{docs, plans}) || caller.Holds(access.RunsGet) {
		t.Fatalf("unexpected grants %v", caller.Grants)
	}
	for _, assignment := range caller.Roles {
		if err := caller.Allow(access.KnowledgeGet, assignment.Condition); err != nil {
			t.Fatal(err)
		}
	}
	if caller.Allow(access.KnowledgeGet, access.Condition{}) == nil {
		t.Fatal("unrestricted read granted")
	}
}

func TestFederationRejectsMalformedTrust(t *testing.T) {
	s, _ := authStore(t)
	f := setupFederation(t, s, newTestIssuer(t), "ordos")
	f.CABundle += "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----\n"
	if err := s.PutFederation(t.Context(), f, operator); !errors.Is(err, access.ErrInvalidFederation) {
		t.Errorf("accepted private material: %v", err)
	}
	for _, u := range []string{"https://:443", "https://example.org/#", "https://example.org/a b"} {
		if access.CheckIssuer(u) == nil || access.CheckDiscoveryURL(u) == nil {
			t.Errorf("accepted invalid URL %q", u)
		}
	}
}
