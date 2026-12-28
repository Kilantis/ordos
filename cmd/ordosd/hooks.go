package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/hooks"
)

// Hook authentication belongs to hooks, so these routes sit outside operator
// and worker guards but inside router-level panic recovery. The realm lives
// under /api/v1 for consistency with the rest of the API, even though it
// keeps its own authentication model.
const hookRealm = "/api/v1/hooks/"

// maxHookBytes bounds request buffering and persisted input. The 1 MiB limit is
// a fixed transport policy; configuration does not currently expose it.
const maxHookBytes = 1 << 20

// receive uses one declaration snapshot for path selection and evaluation.
// Acknowledgments expose only the call ID; operators read trigger details
// through the authenticated API.
func (s *server) receive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRefusal(w, api.Refuse(api.MethodNotAllowed, "hook endpoints require POST"))
		return
	}
	snapshot, err := s.definitionsStore.SnapshotForHookPath(r.Context(), r.URL.Path)
	if err != nil {
		s.log.Error("reading hook definitions failed", "reason", err)
		writeRefusal(w, api.Refuse(api.Internal, "could not read hook definitions; check the server log"))
		return
	}
	if len(snapshot.Endpoints) == 0 {
		writeRefusal(w, api.Refuse(api.NotFound, "hook endpoint not found"))
		return
	}
	var roles []string
	for _, endpoint := range snapshot.Endpoints {
		if endpoint.Definition.Proof.Type == hooks.ProofIdentity {
			caller, err := s.api.AuthenticateHook(r.Context(), r.Header.Get("Authorization"))
			if err != nil {
				writeRefusal(w, err)
				return
			}
			// A role held under a condition does not cover a hook.
			for _, assignment := range caller.Roles {
				if assignment.Condition == (access.Condition{}) {
					roles = append(roles, string(assignment.Role))
				}
			}
			break
		}
	}
	var values map[string]string
	if s.vault != nil {
		names := make([]string, 0, len(snapshot.Endpoints))
		for _, endpoint := range snapshot.Endpoints {
			if name := endpoint.Definition.Proof.SecretRef; name != "" {
				names = append(names, name)
			}
		}
		values, err = s.vault.ResolveSecretNames(r.Context(), names)
	}
	if err != nil {
		s.log.Error("resolving hook secrets failed", "reason", err)
		writeRefusal(w, api.Refuse(api.Internal, "could not prepare hook authentication; check the server log"))
		return
	}
	endpoints, err := compileHookEndpoints(snapshot, values)
	if err != nil {
		s.log.Error("compiling hook definitions failed", "reason", err)
		writeRefusal(w, api.Refuse(api.Internal, "could not prepare hook definitions; check the server log"))
		return
	}
	if !endpoints.Covers(r.URL.Path) {
		writeRefusal(w, api.Refuse(api.NotFound, "hook endpoint not found"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBytes+1))
	if err != nil {
		writeRefusal(w, api.Refuse(api.InvalidArgument, "could not read the complete request body"))
		return
	}
	if len(body) > maxHookBytes {
		writeRefusal(w, api.Refusef(api.InvalidArgument,
			"request body exceeds the %d-byte limit", maxHookBytes))
		return
	}
	received, err := s.receiver.Receive(r.Context(), endpoints, hooks.Request{
		Path:    r.URL.Path,
		Roles:   roles,
		Headers: r.Header,
		Body:    body,
	})
	switch {
	case errors.Is(err, hooks.ErrNoEndpoint):
		writeRefusal(w, api.Refuse(api.NotFound, "hook endpoint not found"))
		return
	case errors.Is(err, hooks.ErrUnproved):
		// Do not disclose which part of the authentication check failed.
		writeRefusal(w, api.Refuse(api.Forbidden, hooks.ErrUnproved.Error()))
		return
	case errors.Is(err, hooks.ErrCallNotStored), errors.Is(err, hooks.ErrAdmissionFailed), err != nil && received.ID == "":
		s.log.Error("persisting hook request failed", "path", diagnosticPrefix(r.URL.Path, 64), "reason", diagnosticPrefix(err.Error(), 250))
		writeRefusal(w, api.Refuse(api.Internal, "could not accept hook request; check the server log"))
		return
	case err != nil:
		// Processing errors in a stored call remain available to operators.
		s.log.Error("hook request processing failed; call stored",
			"path", diagnosticPrefix(r.URL.Path, 64), "hook", received.ID, "reason", diagnosticPrefix(err.Error(), 250))
	}
	write(w, http.StatusAccepted, hookAcknowledgment{ID: received.ID})
}

type hookAcknowledgment struct {
	ID string `json:"id"`
}

func writeRefusal(w http.ResponseWriter, failure *api.Failure) {
	write(w, failure.GetStatus(), failure)
}

// write cannot replace a response after its status has been sent.
func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
