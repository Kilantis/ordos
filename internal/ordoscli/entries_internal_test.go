package ordoscli

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
)

func TestEntries_PutSendsOnlyGivenAndClearedFields(t *testing.T) {
	transport, _, err := callOrdos(t, nil, "entries", "put", "intent/acme-123", "recette-client",
		"--title", "Recette client", "--state", "open", "--clear", "detail")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodPut || request.URL.EscapedPath() != "/api/v1/elements/intent/acme-123/entries/recette-client" {
		t.Fatalf("request = %s %s", request.Method, request.URL.EscapedPath())
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"title": "Recette client", "state": "open", "detail": nil}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("body = %v, want %v", sent, want)
	}
}

func TestEntries_ReadsAndDeletionsNameTheEntry(t *testing.T) {
	for _, test := range []struct {
		args       []string
		method     string
		path, body string
	}{
		{[]string{"entries", "history", "intent/acme-123", "recette-client"}, http.MethodGet, "/api/v1/elements/intent/acme-123/entries/recette-client/history", ""},
		{[]string{"entries", "delete", "intent/acme-123", "recette-client"}, http.MethodDelete, "/api/v1/elements/intent/acme-123/entries/recette-client", ""},
		{[]string{"entries", "list", "intent/acme-123"}, http.MethodGet, "/api/v1/elements/intent/acme-123/entries", ""},
	} {
		transport, _, err := callOrdos(t, nil, test.args...)
		if err != nil {
			t.Fatalf("%v: %v", test.args, err)
		}
		request := transport.requests[0]
		if request.Method != test.method || request.URL.EscapedPath() != test.path || transport.bodies[0] != test.body {
			t.Errorf("%v: sent %s %s %q", test.args, request.Method, request.URL.EscapedPath(), transport.bodies[0])
		}
	}
}

func TestEntries_SendsADecision(t *testing.T) {
	for _, test := range []struct {
		args       []string
		path, body string
	}{
		{[]string{"entries", "approve", "intent/acme-123", "recette-client", "--comment", "OK"}, "/api/v1/elements/intent/acme-123/entries/recette-client:approve", `{"comment":"OK"}`},
		{[]string{"entries", "refuse", "intent/acme-123", "recette-client"}, "/api/v1/elements/intent/acme-123/entries/recette-client:refuse", `{}`},
	} {
		transport, _, err := callOrdos(t, nil, test.args...)
		if err != nil || len(transport.requests) != 1 {
			t.Fatalf("%v: %v after %q", test.args, err, calls(transport))
		}
		if request := transport.requests[0]; request.Method != http.MethodPost || request.URL.EscapedPath() != test.path || transport.bodies[0] != test.body {
			t.Errorf("%v: sent %s %s %q", test.args, request.Method, request.URL.EscapedPath(), transport.bodies[0])
		}
	}
}

func TestEntries_RefusesMalformedCommands(t *testing.T) {
	for _, args := range [][]string{
		{"entries", "list", "acme-123"},
		{"entries", "put", "intent/acme-123", "recette-client"},
		{"entries", "put", "intent/acme-123", "recette-client", "--title", "Recette", "--clear", "title"},
		{"entries", "put", "intent/acme-123", "recette-client", "--clear", "owner"},
	} {
		transport, _, err := callOrdos(t, nil, args...)
		var wrong *mistyped
		if !errors.As(err, &wrong) || len(transport.requests) != 0 {
			t.Errorf("%v: error %v after %d requests, want a usage error before any request", args, err, len(transport.requests))
		}
	}
}
