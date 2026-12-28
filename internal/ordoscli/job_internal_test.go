//go:build integration

package ordoscli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func jobClient(transport http.RoundTripper) *client {
	return &client{server: "https://project.example", web: &http.Client{Transport: transport}, jobToken: func(context.Context) (string, error) { return "renewed", nil }}
}

func TestJob_ActsWithItsTokenOnItsServer(t *testing.T) {
	// A connection saved in the image does not replace the job's.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := saveProfiles(profileConfig{Default: "other", Profiles: map[string]connectionProfile{"other": {Server: "https://other.example", RefreshToken: "saved"}}}); err != nil {
		t.Fatal(err)
	}
	transport := &recorder{answers: []answer{{status: http.StatusOK, body: `{"items":[]}`}}}
	if err := run(t.Context(), jobClient(transport), []string{"run", "list"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.URL.Host != "project.example" || request.Header.Get("Authorization") != "Bearer renewed" {
		t.Errorf("sent %s with %q", request.URL, request.Header.Get("Authorization"))
	}

	for _, args := range [][]string{
		{"run", "list", "--server", "https://other.example"},
		{"--credentials", "key.json", "run", "list"},
		{"login"},
		{"profile", "list"},
		{"auth", "token"},
	} {
		transport := &recorder{}
		if err := run(t.Context(), jobClient(transport), args, io.Discard, io.Discard); err == nil || len(transport.requests) != 0 {
			t.Errorf("%v: %v after %d requests", args, err, len(transport.requests))
		}
	}

	var help strings.Builder
	if err := run(t.Context(), jobClient(&recorder{}), []string{"--help"}, &help, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"login", "profile", "--server", tokenEnv} {
		if strings.Contains(help.String(), absent) {
			t.Errorf("the help of a job mentions %s", absent)
		}
	}
	if !strings.Contains(help.String(), "knowledge") {
		t.Errorf("the help omits the commands: %s", help.String())
	}
}
