//go:build integration

package oidcclient

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

func TestAuthorizationCode(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	issuer := srv.URL + "/realms/test"
	mux.HandleFunc("/realms/test/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys", "end_session_endpoint": srv.URL + "/logout"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		client, secret, _ := r.BasicAuth()
		code, err := url.ParseQuery(r.FormValue("code"))
		if err != nil || client != "ordos" || secret != "test-secret" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != code.Get("code_challenge") || r.FormValue("redirect_uri") != "https://ordos.example"+Callback {
			http.Error(w, "invalid exchange", 400)
			return
		}
		now := time.Now()
		claims := map[string]any{"iss": issuer, "sub": "alice-id", "aud": "ordos", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "nonce": code.Get("nonce"), "roles": []string{"admin"}}
		if field := code.Get("change"); field != "" {
			claims[field] = "other"
		}
		body, _ := json.Marshal(claims)
		signed, err := signer.Sign(body)
		if err != nil {
			t.Error(err)
			return
		}
		raw, err := signed.CompactSerialize()
		if err != nil {
			t.Error(err)
			return
		}
		if code.Get("change") == "signature" {
			raw += "invalid"
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"access_token": "opaque", "id_token": raw, "token_type": "Bearer"})
	})
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := New(&Config{Issuer: issuer, ClientID: "ordos", Secret: "test-secret", CAFile: file, Users: map[string]string{"alice-id": "local-user"}}, "https://ordos.example")
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(c.LogoutURL(t.Context()))
	if err != nil || target.Scheme+"://"+target.Host+target.Path != srv.URL+"/logout" ||
		target.Query().Get("client_id") != "ordos" || target.Query().Get("post_logout_redirect_uri") != "https://ordos.example/sign-in" || len(target.Query()) != 2 {
		t.Fatalf("bad logout URL: %v, %v", target, err)
	}
	for _, change := range []string{"", "nonce", "aud", "azp", "iss", "sub", "signature", "state", "expired", "cookie", "issuer"} {
		t.Run("change-"+change, func(t *testing.T) {
			now := time.Now()
			target, cookie, err := c.Begin(t.Context(), "https://other.example", change == "nonce", now)
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(target)
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			if q.Get("code_challenge_method") != "S256" || q.Get("scope") != "openid" || q.Get("nonce") == "" {
				t.Fatal("missing OIDC parameters")
			}
			if (q.Get("prompt") == "login") != (change == "nonce") {
				t.Fatal("unexpected prompt")
			}
			state, iss := q.Get("state"), issuer
			switch change {
			case "state":
				state = "wrong"
			case "cookie":
				cookie = "wrong"
			case "expired":
				now = now.Add(Lifetime)
			case "issuer":
				iss = "https://other.example"
			default:
				q.Set("change", change)
			}
			user, next, err := c.Complete(t.Context(), cookie, state, q.Encode(), iss, now)
			if change != "" {
				if err == nil {
					t.Fatal("invalid response accepted")
				}
				return
			}
			if err != nil || user != "local-user" || next != "/" {
				t.Fatalf("login %q %q: %v", user, next, err)
			}
			if _, _, err = c.Complete(t.Context(), cookie, state, q.Encode(), issuer, now); err == nil {
				t.Fatal("replay accepted")
			}
		})
	}
}
