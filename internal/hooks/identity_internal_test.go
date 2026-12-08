package hooks

import "testing"

func TestIdentityProofRequiresAllowedVerifiedRole(t *testing.T) {
	proof := Proof{Type: ProofIdentity, Roles: []string{"ordos-board-hook"}}
	for _, roles := range [][]string{nil, {}, {"operator"}, {"other"}} {
		if err := authenticateRequest(proof, map[string]string{"authorization": "Bearer unverified"}, nil, roles); err == nil {
			t.Fatalf("accepted unverified or unallowed roles %v", roles)
		}
	}
	if err := authenticateRequest(proof, nil, nil, []string{"other", "ordos-board-hook"}); err != nil {
		t.Fatal(err)
	}
	if err := authenticateRequest(Proof{Type: ProofIdentity}, nil, nil, []string{"ordos-board-hook"}); err == nil {
		t.Fatal("accepted an identity with no configured role")
	}
}

func TestIdentityProofValidation(t *testing.T) {
	for _, proof := range []Proof{
		{Type: ProofIdentity},
		{Type: ProofIdentity, Roles: []string{""}},
		{Type: ProofIdentity, Roles: []string{"operator "}},
		{Type: ProofIdentity, Roles: []string{"hook"}, Secret: "secret"},
		{Type: ProofIdentity, Roles: []string{"hook"}, Header: "Authorization"},
		{Type: ProofNone, Roles: []string{"hook"}},
	} {
		var refusal Refusal
		checkProof(&refusal, "proof", proof)
		if refusal.err() == nil {
			t.Fatalf("accepted invalid proof %+v", proof)
		}
	}
}
