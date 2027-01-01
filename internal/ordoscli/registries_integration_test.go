//go:build integration

package ordoscli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestRegistryPasswordRejectsTruncatedInput(t *testing.T) {
	password := strings.Repeat("x", maxRegistryFieldBytes)
	for _, suffix := range []string{"", "\n", "\r\n", "\nextra", "\r\nextra"} {
		t.Run(suffix, func(t *testing.T) {
			file := writeDraftFile(t, t.TempDir(), "password", password+suffix)
			transport, _, err := callOrdos(t, []answer{{status: 204}}, "registry", "put", "registry.example", "--username", "builder", "--password-file", file)
			if strings.Contains(suffix, "extra") {
				if err == nil || len(transport.requests) != 0 {
					t.Fatalf("truncated password accepted: err=%v requests=%d", err, len(transport.requests))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var sent map[string]string
			if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil || sent["password"] != password {
				t.Fatalf("password changed: %v", err)
			}
		})
	}
}

func TestRegistryPutAllowsCreation(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "password", "token")
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "registry", "put", "registry.example", "--username", "builder", "--password-file", file)
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodPut || request.URL.Query().Get("allowMissing") != "true" {
		t.Fatalf("request=%s %s", request.Method, request.URL)
	}
}
