package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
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

type failingHookIdentity struct{}

func (failingHookIdentity) Identify(context.Context, string, string) (access.Caller, error) {
	return access.Caller{}, errors.New("backend connection failed: private-value")
}
func TestHookAuthenticationHidesTheCauseFromTheCaller(t *testing.T) {
	var output bytes.Buffer
	s := Server{opts: Options{Authenticator: failingHookIdentity{}, Log: slog.New(slog.NewTextHandler(&output, nil))}}
	_, failure := s.AuthenticateHook(t.Context(), "Bearer credential")
	if failure == nil || failure.ErrorCode != Internal || strings.Contains(failure.Message, "private-value") || !strings.Contains(output.String(), "private-value") {
		t.Fatalf("failure=%v, log=%s", failure, output.String())
	}
}
