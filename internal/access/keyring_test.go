package access_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestKeyring_RotationRetainsThenRevokesOldKey(t *testing.T) {
	keys := map[string][]byte{"old": []byte("old secret"), "new": []byte("new secret")}
	old, err := access.NewKeyring(access.HS256, "old", keys)
	if err != nil {
		t.Fatal(err)
	}
	token, err := old.Issue(job(), now)
	if err != nil {
		t.Fatal(err)
	}
	current, err := access.NewKeyring(access.HS256, "new", keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := current.Parse(token, now); err != nil {
		t.Fatalf("retained verification key: %v", err)
	}
	next, err := current.Issue(job(), now)
	if err != nil {
		t.Fatal(err)
	}
	var head struct {
		KeyID string `json:"kid"`
	}
	if err := json.Unmarshal(part(t, next, 0), &head); err != nil {
		t.Fatal(err)
	}
	if head.KeyID != "new" {
		t.Fatalf("active key = %q", head.KeyID)
	}
	retired, err := access.NewKeyring(access.HS256, "new", map[string][]byte{"new": keys["new"]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retired.Parse(token, now); err == nil {
		t.Fatal("removed key still verifies")
	}
	if _, err := retired.Parse(next, now); err != nil {
		t.Fatal(err)
	}
	clear(keys["new"])
	if _, err := current.Parse(next, now); err != nil {
		t.Fatalf("caller mutated keyring: %v", err)
	}
}

func TestKeyring_AcceptsUnlabelledTokensOnlyWhileOldKeyIsRetained(t *testing.T) {
	_, token := issued(t)
	rotated, err := access.NewKeyring(access.HS256, "active", map[string][]byte{"previous": key, "active": []byte("new secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotated.Parse(token, now); err != nil {
		t.Fatalf("unlabelled token during rotation: %v", err)
	}
	if _, err := rotated.Parse(token, now.Add(access.JobTokenLifetime)); err == nil {
		t.Fatal("rotation extended the old token's lifetime")
	}
	forged := forge(t, `{"alg":"HS256","typ":"JWT","kid":"unknown"}`, fmt.Sprintf(`{"execution":"e-1","exp":%d}`, now.Add(time.Hour).Unix()), key)
	if _, err := rotated.Parse(forged, now); err == nil {
		t.Fatal("unknown kid accepted using a retained key")
	}
	retired, err := access.NewKeyring(access.HS256, "active", map[string][]byte{"active": []byte("new secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retired.Parse(token, now); err == nil {
		t.Fatal("unlabelled token accepted after removing its key")
	}
}
