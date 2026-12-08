package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestReadWorker_UnsupportedArchitecture(t *testing.T) {
	workers := &workers{binaries: map[string][]byte{"amd64": {1}}, names: []string{"amd64"}}
	_, err := workers.ReadWorker(context.Background(), "riscv64")
	var refusal *api.Failure
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.InvalidArgument {
		t.Fatalf("unsupported architecture: got %v, want a field refusal", err)
	}
	if len(refusal.Details) != 1 || len(refusal.Details[0].Violations) != 1 || refusal.Details[0].Violations[0].Field != "arch" {
		t.Fatalf("unsupported architecture details = %+v", refusal.Details)
	}
	if !strings.Contains(refusal.Error(), "amd64") {
		t.Errorf("refusal = %q, want available architecture amd64", refusal.Error())
	}
}

func TestReadWorker_NoBinaries(t *testing.T) {
	_, err := (&workers{binaries: map[string][]byte{}}).ReadWorker(context.Background(), "amd64")
	if err == nil {
		t.Fatal("missing binary: want a refusal")
	}
	if !strings.Contains(err.Error(), "no worker binaries loaded") {
		t.Errorf("refusal = %q, want an explicit empty-list description", err)
	}
}

func TestReadWorker_RepeatedDownloads(t *testing.T) {
	workers := &workers{binaries: map[string][]byte{"arm64": []byte("a worker")}, names: []string{"arm64"}}
	first, err := workers.ReadWorker(context.Background(), "arm64")
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	second, _ := workers.ReadWorker(context.Background(), "arm64")
	if string(first) != "a worker" || string(second) != string(first) {
		t.Errorf("downloads = %q and %q, want the configured binary", first, second)
	}
}
