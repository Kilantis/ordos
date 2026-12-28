//go:build integration

package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValueGetWritesStandardOutputOrFile(t *testing.T) {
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
	if code := runValue(t.Context(), to, "variable", []string{"get", "region"}, &out, &errs); code != 0 {
		t.Fatalf("%d: %s", code, errs.String())
	}
	if out.String() != "eu-west" {
		t.Fatalf("stdout=%q", out.String())
	}
	if !strings.Contains(requested, "variable?name=region") {
		t.Fatalf("request=%s", requested)
	}
	if code := runValue(t.Context(), to, "parameter", []string{"get", "region"}, &out, &errs); code != 0 || !strings.Contains(requested, "parameter?name=region") {
		t.Fatalf("%d: request=%s, %s", code, requested, errs.String())
	}
	path := filepath.Join(root, "region")
	out.Reset()
	if code := runValue(t.Context(), to, "variable", []string{"get", "region", "--out", path, "--mode", "0640"}, &out, &errs); code != 0 {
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
		if code := runValue(t.Context(), to, "variable", args, &out, &errs); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	denied, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusForbidden, `{"detail":"denied"}`) })
	missing := filepath.Join(root, "missing")
	if code := runValue(t.Context(), denied, "variable", []string{"get", "private", "--out", missing}, &out, &errs); code == 0 {
		t.Fatal("ignored refusal")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("wrote refused variable")
	}
}

func TestParameterResponseRequiresAValue(t *testing.T) {
	for _, body := range []string{"{}", `{"value":null}`} {
		host, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, body) })
		var out, errs bytes.Buffer
		if code := runValue(t.Context(), host, "parameter", []string{"get", "region"}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "decode parameter") {
			t.Fatalf("response %s: exit %d, error %s", body, code, errs.String())
		}
	}
}
