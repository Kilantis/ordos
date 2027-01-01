package ordoscli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func TestAuditList(t *testing.T) {
	const page = `{"items":[],"nextPageToken":"next"}`
	transport, out, err := callOrdos(t, []answer{{status: 200, body: page}}, "audit", "list", "--class", "refusals", "--principal", "a+b@example.com", "--job-run", "j", "--text", "/memory/", "--page-size", "5", "--page-token", "previous")
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, []byte(out)) != nil || compact.String() != page || len(transport.requests) != 1 {
		t.Fatalf("output %q, err %v, requests %d", out, err, len(transport.requests))
	}
	req := transport.requests[0]
	if req.Method != http.MethodGet || req.URL.RequestURI() != "/api/v1/audit?class=refusals&jobRun=j&pageSize=5&pageToken=previous&principal=a%2Bb%40example.com&text=%2Fmemory%2F" {
		t.Fatalf("%s %s", req.Method, req.URL)
	}
}
