//go:build integration

package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSecretFileModesAndRefusal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	to, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{"value":"private-content"}`) })
	path := filepath.Join(root, "token")
	for _, mode := range []string{"0600", "0400"} {
		var errs bytes.Buffer
		if code := runSecret(t.Context(), to, []string{"file", "gitlab-token", path, "--mode", mode}, &errs); code != 0 {
			t.Fatalf("%d: %s", code, errs.String())
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "private-content" {
			t.Fatalf("content: %q, %v", data, err)
		}
		info, err := os.Stat(path)
		want := os.FileMode(0600)
		if mode == "0400" {
			want = 0400
		}
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("mode: %v, %v", info, err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	var errs bytes.Buffer
	if code := runSecret(t.Context(), to, []string{"file", "gitlab-token", link}, &errs); code == 0 {
		t.Fatal("followed a link")
	}
	if bytes.Contains(errs.Bytes(), []byte("private-content")) {
		t.Fatal("diagnostic exposed secret")
	}
	denied, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusForbidden, `{"detail":"denied"}`) })
	missing := filepath.Join(root, "missing")
	if code := runSecret(t.Context(), denied, []string{"file", "private", missing}, &errs); code == 0 {
		t.Fatal("ignored refusal")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("wrote refused secret")
	}
}

func TestSecretFileKeepsExistingValueWithoutANewOne(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "token")
	for _, reply := range []string{"{}", `{"value":null}`} {
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		to, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, reply) })
		var errs bytes.Buffer
		if runSecret(t.Context(), to, []string{"file", "private", path}, &errs) == 0 {
			t.Error("accepted a response without a value")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
			t.Errorf("original file lost: %v", err)
		}
	}
}
