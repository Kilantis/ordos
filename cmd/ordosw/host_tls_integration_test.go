//go:build integration

package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Verify real TLS connections with system trust, a supplied CA and an override.
func TestNewHost_Verification(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	unverified, err := newHost(environment{server: server.URL, token: "t", execution: "e"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unverified.client.Get(server.URL); err == nil {
		t.Fatal("a self-signed server was trusted without a configured CA")
	}

	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	values := map[string]string{serverVariable: server.URL, tokenVariable: "t", executionVariable: "e", caPEMVariable: string(encoded)}
	config, err := readEnvironment(func(name string) string { return values[name] })
	if err != nil {
		t.Fatal(err)
	}
	verified, err := newHost(config)
	if err != nil {
		t.Fatal(err)
	}
	response, err := verified.client.Get(server.URL)
	if err != nil {
		t.Fatalf("the server's own certificate, offered as its CA, was not trusted: %v", err)
	}
	response.Body.Close()

	insecure, err := newHost(environment{server: server.URL, token: "t", execution: "e", insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	response, err = insecure.client.Get(server.URL)
	if err != nil {
		t.Fatalf("ORDOS_INSECURE did not skip verification: %v", err)
	}
	response.Body.Close()
}

// Invalid PEM must fail before any request; there is no fallback to system trust.
func TestNewHost_RejectsAnUnusableCA(t *testing.T) {
	for _, ca := range []string{"not a certificate", " \n "} {
		values := map[string]string{serverVariable: "https://ordos.example", tokenVariable: "t", executionVariable: "e", caPEMVariable: ca}
		config, err := readEnvironment(func(name string) string { return values[name] })
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newHost(config); err == nil {
			t.Fatal("an unparsable CA was accepted")
		}
	}
}
