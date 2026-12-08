//go:build integration

package worker

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestSecretFilesReplaceWithoutFollowingLinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	const value = "exact\nsecret\x00bytes"
	path := filepath.Join(root, ".ssh", "key")
	if err := WriteFile("~/.ssh/key", value, 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != value {
		t.Fatalf("content mismatch: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	backup := filepath.Join(root, "original")
	if err := os.Link(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, "replacement", 0600); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(backup)
	if string(data) != value {
		t.Fatal("changed hardlink target")
	}
	for _, link := range []string{filepath.Join(root, "link"), filepath.Join(root, "dir")} {
		target := path
		destination := link
		if filepath.Base(link) == "dir" {
			target = filepath.Dir(path)
			destination = filepath.Join(link, "key")
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(destination, "must-not-write", 0600); err == nil {
			t.Fatal("accepted symlink")
		}
	}
	data, _ = os.ReadFile(path)
	if string(data) != "replacement" {
		t.Fatal("symlink target changed")
	}
}

func TestRunSecretFileFailureWarnsAndContinues(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("HOME", root)
	if err := os.Mkdir("blocked", 0700); err != nil {
		t.Fatal(err)
	}
	job := testJob(`test "$(cat "$HOME/key")" = credential; cat "$HOME/key"; cat "$HOME/region"; cat "$HOME/.gitconfig"; printf continued`)
	job.SecretFiles = []protocol.SecretFileValue{{Path: "blocked", Value: "credential"}, {Path: "~/key", Value: "credential"}}
	// Variable files share the writer but are not secret: mode 0644, unmasked.
	job.VariableFiles = []protocol.VariableFileValue{{Path: "blocked", Value: "eu-west"}, {Path: "~/region", Value: "eu-west"}}
	job.Files = map[string]string{"blocked": "literal", "~/.gitconfig": "[user]\n  name = Demo\n", "~/empty": ""}
	job.MaskValues = []string{"credential"}
	var out, errs bytes.Buffer
	job.Out, job.Errs = &out, &errs
	host := &testHost{}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if commandStatus(t, host) != 0 || out.String() != "credentialeu-west[user]\n  name = Demo\ncontinued" {
		t.Fatalf("job did not continue: %s", out.String())
	}
	for _, file := range []struct {
		name string
		mode os.FileMode
	}{{"key", 0600}, {"region", 0644}, {".gitconfig", 0644}, {"empty", 0644}} {
		info, err := os.Stat(filepath.Join(root, file.name))
		if err != nil || info.Mode().Perm() != file.mode {
			t.Fatalf("%s mode = %v, want %v (%v)", file.name, info.Mode().Perm(), file.mode, err)
		}
	}
	warnings := map[string]bool{}
	visible := false
	for _, record := range host.records() {
		if record.Type != protocol.OutputRecord {
			continue
		}
		if strings.Contains(record.Text, "credential") {
			t.Fatal("secret in server log")
		}
		if strings.Contains(record.Text, "eu-west") {
			visible = true
		}
		for _, kind := range []string{"secret", "variable", "literal"} {
			if strings.Contains(record.Text, "warning: cannot write "+kind+" file") {
				warnings[kind] = true
			}
		}
	}
	if !warnings["secret"] || !warnings["variable"] || !warnings["literal"] {
		t.Fatalf("warnings absent from run log: %v", warnings)
	}
	if !visible {
		t.Fatal("variable content masked in the run log")
	}
	if !strings.Contains(errs.String(), "warning: cannot write secret file") || strings.Contains(errs.String(), "credential") {
		t.Fatalf("unexpected diagnostic: %s", errs.String())
	}
}

func TestRunVariableFileCannotReplaceSecretThroughPathAlias(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	job := testJob(`test "$(cat "$HOME/key")" = credential`)
	job.SecretFiles = []protocol.SecretFileValue{{Path: "~/key", Value: "credential"}}
	job.Files = map[string]string{"~/././key": "replacement"}
	job.VariableFiles = []protocol.VariableFileValue{
		{Path: filepath.Join(root, "key"), Value: "replacement"},
		{Path: "~/./key", Value: "replacement"},
	}
	var errs bytes.Buffer
	job.Errs = &errs
	host := &testHost{}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "key"))
	if err != nil {
		t.Fatal(err)
	}
	if commandStatus(t, host) != 0 || info.Mode().Perm() != 0600 {
		t.Fatal("variable replaced secret content or permissions")
	}
	if strings.Count(errs.String(), "destination already used") != 3 {
		t.Fatalf("missing alias warnings: %s", errs.String())
	}
}
