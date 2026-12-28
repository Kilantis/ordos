package api

import (
	"context"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

type hookIdentity struct{ proof access.Proof }

func (h hookIdentity) Identify(context.Context, string, string) (access.Caller, error) {
	return access.Caller{ID: "sender", Proof: h.proof, Roles: access.Everywhere("ordos-board-hook")}, nil
}

func TestHookAcceptsOnlyMachineIdentities(t *testing.T) {
	for _, proof := range []access.Proof{access.ByServiceToken, access.ByWorkloadFederation, access.BySession, access.ByCLIToken, ""} {
		s := Server{opts: Options{Authenticator: hookIdentity{proof: proof}}}
		_, failure := s.AuthenticateHook(t.Context(), "Bearer credential")
		want := proof == access.ByServiceToken || proof == access.ByWorkloadFederation
		if (failure == nil) != want {
			t.Fatalf("proof %q: failure %v", proof, failure)
		}
	}
	s := Server{opts: Options{Authenticator: hookIdentity{proof: access.ByWorkloadFederation}}}
	if _, failure := s.AuthenticateHook(t.Context(), ""); failure == nil {
		t.Fatal("accepted missing bearer")
	}
}
