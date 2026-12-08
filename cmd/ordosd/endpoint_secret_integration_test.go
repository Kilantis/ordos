//go:build integration

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/hooks"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestStoredWebhook_SecretResolution(t *testing.T) {
	const secretName = "delivery-key"
	const secretValue = "configured-private-value"
	const body = `{"event":"ignored"}`
	for _, proofType := range []string{"token", "hmac"} {
		t.Run(proofType, func(t *testing.T) {
			database, err := db.Memory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			for _, schema := range []schema{workflowSchema, repositoryhooks.Schema, definitionsSchema} {
				name, files, err := schema()
				if err != nil {
					t.Fatal(err)
				}
				if err := database.Migrate(t.Context(), name, files); err != nil {
					t.Fatal(err)
				}
			}
			store := repositoryhooks.NewStore(database)
			workflowStore, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
			if err != nil {
				t.Fatal(err)
			}
			s := &server{
				database: database,
				log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
				engine:   workflow.New[definitions.Job](nil, workflowStore, workflow.Config{}),
				// The false trigger isolates authentication and hook call persistence.
				receiver: hooks.New(nil, store),
			}
			putTestSecrets(t, s, map[string]string{secretName: secretValue})
			s.definitionsStore, err = definitionsstore.New(database, workflowTablePrefix, func(ctx context.Context, tx *sql.Tx, snapshot definitionsstore.Snapshot) error {
				values, err := s.vault.ResolveSecretsTx(ctx, tx)
				if err != nil {
					return err
				}
				_, err = compileHookEndpoints(snapshot, values)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			s.definitionsStore.SetWorkflowPublisher(workflowStore.ReplaceDefinitionsTx)
			draft, err := s.definitionsStore.CreateDraft(t.Context(), definitions.DraftEdit{})
			if err != nil {
				t.Fatal(err)
			}
			draft.Definitions.Endpoints["test"] = definitions.EndpointDeclaration{Path: "/api/v1/hooks/test", Proof: definitions.ProofDeclaration{Type: hooks.ProofType(proofType), Header: "x-proof", SecretRef: secretName}, Triggers: map[string]hooks.Trigger{"push": {When: "false", Identifier: `"repo/test"`}}}
			if draft, err = s.definitionsStore.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.definitionsStore.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				credential string
				status     int
			}{{secretValue, http.StatusAccepted}, {secretName, http.StatusForbidden}} {
				credential := tc.credential
				if proofType == "hmac" {
					mac := hmac.New(sha256.New, []byte(credential))
					_, _ = mac.Write([]byte(body))
					credential = hex.EncodeToString(mac.Sum(nil))
				}
				request := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/test", strings.NewReader(body))
				request.Header.Set("x-proof", credential)
				response := httptest.NewRecorder()
				s.receive(response, request)
				if response.Code != tc.status {
					t.Errorf("hook status = %d, want %d: %s", response.Code, tc.status, response.Body.String())
				}
			}
			page, err := store.ListReceived(t.Context(), hooks.ReceivedQuery{Limit: 10})
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("want only authenticated request persisted, got %d hook calls, error %v", len(page.Items), err)
			}
		})
	}
}
