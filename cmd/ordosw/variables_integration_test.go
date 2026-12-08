//go:build integration

package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestVariableGetWritesStandardOutputOrFile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var requested string
	to, _ := serving(t, func(c call) *http.Response {
		requested = c.path + "?" + c.query
		return jsonResponse(http.StatusOK, `{"value":"eu-west"}`)
	})
	var out, errs bytes.Buffer
	if code := runVariable(t.Context(), to, []string{"get", "region"}, &out, &errs); code != 0 {
		t.Fatalf("%d: %s", code, errs.String())
	}
	if out.String() != "eu-west" {
		t.Fatalf("stdout=%q", out.String())
	}
	if !bytes.Contains([]byte(requested), []byte("variable?name=region")) {
		t.Fatalf("request=%s", requested)
	}
	path := filepath.Join(root, "region")
	out.Reset()
	if code := runVariable(t.Context(), to, []string{"get", "region", "--out", path, "--mode", "0640"}, &out, &errs); code != 0 {
		t.Fatalf("%d: %s", code, errs.String())
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0640 || out.Len() != 0 {
		t.Fatalf("file=%v out=%q err=%v", info, out.String(), err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "eu-west" {
		t.Fatalf("content=%q %v", data, err)
	}
	for _, args := range [][]string{{}, {"file", "region"}, {"get"}, {"get", "region", "other"}, {"get", "region", "--mode", "outrageous"}} {
		errs.Reset()
		if code := runVariable(t.Context(), to, args, &out, &errs); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	denied, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusForbidden, `{"detail":"denied"}`) })
	missing := filepath.Join(root, "missing")
	if code := runVariable(t.Context(), denied, []string{"get", "private", "--out", missing}, &out, &errs); code == 0 {
		t.Fatal("ignored refusal")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("wrote refused variable")
	}
}
