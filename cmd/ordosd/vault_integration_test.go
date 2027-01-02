//go:build integration

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// An operator replaces the key, restarts, removes the former key and restarts.
func TestStartupReplacesMasterKey(t *testing.T) {
	dir, config := startupFixture(t)
	ctx := t.Context()
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, nil))
	s, err := open(ctx, dir, config, log)
	if err != nil {
		t.Fatal(err)
	}
	err = s.vault.PutSecret(ctx, "deploy", "private-value", true)
	s.close()
	if err != nil {
		t.Fatal(err)
	}

	former := config.MasterKey
	config.MasterKey = bytes.Repeat([]byte{2}, 32)
	if s, err := open(ctx, dir, config, log); err == nil {
		s.close()
		t.Fatal("started with a key that does not decrypt the database")
	} else if !strings.Contains(err.Error(), "secrets.yaml: field master-key") || !strings.Contains(err.Error(), "previous-master-key") {
		t.Fatalf("error = %v, want both fields named", err)
	}

	config.PreviousMasterKey = bytes.Repeat([]byte{3}, 32)
	if s, err := open(ctx, dir, config, log); err == nil {
		s.close()
		t.Fatal("started with a wrong previous key")
	} else if !strings.Contains(err.Error(), "neither master-key nor previous-master-key") {
		t.Fatalf("error = %v, want both keys refused", err)
	}

	for _, previous := range [][]byte{former, former, nil} {
		config.PreviousMasterKey = previous
		output.Reset()
		s, err := open(ctx, dir, config, log)
		if err != nil {
			t.Fatal(err)
		}
		values, err := s.vault.ResolveSecrets(ctx)
		s.close()
		if err != nil || values["deploy"] != "private-value" {
			t.Fatalf("secret after replacement: %v", err)
		}
		if told := strings.Contains(output.String(), "remove previous-master-key"); told != (previous != nil) {
			t.Fatalf("previous key set: %t, log:\n%s", previous != nil, output.String())
		}
	}
}

// A later startup error does not undo a rotation already reported in the log.
func TestMasterKeyRotationSurvivesRunnerSetupFailure(t *testing.T) {
	dir, config := startupFixture(t)
	config.PreviousMasterKey = config.MasterKey
	config.MasterKey = bytes.Repeat([]byte{2}, 32)
	broken := config
	broken.Kubernetes = []byte("kubeconfig: " + dir + "/missing.yaml\n")
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, nil))
	if s, err := open(t.Context(), dir, broken, log); err == nil {
		s.close()
		t.Fatal("started without the configured kubeconfig")
	} else if !strings.Contains(err.Error(), "missing.yaml") || !strings.Contains(output.String(), "remove previous-master-key") {
		t.Fatalf("expected a kubeconfig error after rotation, got %v, log: %s", err, output.String())
	}

	config.PreviousMasterKey = nil
	s, err := open(t.Context(), dir, config, log)
	if err != nil {
		t.Fatalf("restart with the new key alone: %v", err)
	}
	s.close()
}
