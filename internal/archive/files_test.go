package archive_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/archive"
)

// entry describes one member of an archive built in memory by a test.
type entry struct {
	name, body string
	mode       fs.FileMode
}

func regular(name, body string) entry { return entry{name: name, body: body, mode: 0o644} }

func zipped(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var content bytes.Buffer
	writer := zip.NewWriter(&content)
	for _, member := range entries {
		header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
		header.SetMode(member.mode)
		target, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := target.Write([]byte(member.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func tarred(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var content bytes.Buffer
	compressor := gzip.NewWriter(&content)
	writer := tar.NewWriter(compressor)
	for _, member := range entries {
		header := &tar.Header{Name: member.name, Mode: int64(member.mode.Perm()), Typeflag: tar.TypeReg, Size: int64(len(member.body))}
		switch {
		case member.mode.IsDir():
			header.Typeflag, header.Size = tar.TypeDir, 0
		case member.mode&fs.ModeSymlink != 0:
			header.Typeflag, header.Size, header.Linkname = tar.TypeSymlink, 0, member.body
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := writer.Write([]byte(member.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

var generous = archive.Limits{Bytes: 1 << 20, Entries: 64}

func TestReadFiles_ReadsZipAndGzippedTar(t *testing.T) {
	entries := []entry{
		{name: "project/", mode: fs.ModeDir | 0o755},
		regular("project/workflow.yaml", "type: workflow\n"),
		regular("./project/jobs/build.yaml", "jobs: {}\n"),
		regular("project/empty.json", ""),
		{name: "project/assets/run.sh", body: "exit 0", mode: 0o751},
	}
	want := map[string]archive.File{
		"project/workflow.yaml":   {Data: []byte("type: workflow\n"), Mode: 0o644},
		"project/jobs/build.yaml": {Data: []byte("jobs: {}\n"), Mode: 0o644},
		"project/empty.json":      {Data: []byte{}, Mode: 0o644},
		"project/assets/run.sh":   {Data: []byte("exit 0"), Mode: 0o751},
	}
	for format, content := range map[string][]byte{"zip": zipped(t, entries...), "tar.gz": tarred(t, entries...)} {
		files, err := archive.ReadFiles(context.Background(), content, generous)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if !reflect.DeepEqual(files, want) {
			t.Errorf("%s: files = %q", format, files)
		}
	}
}

func TestReadFiles_RefusesUnsafeMembers(t *testing.T) {
	for _, test := range []struct {
		name   string
		member entry
		want   string
	}{
		{"absolute", regular("/etc/passwd", "x"), "must be relative"},
		{"parent", regular("project/../../escape.yaml", "x"), "relative component"},
		{"backslash", regular(`project\workflow.yaml`, "x"), "separated by /"},
		{"drive", regular("C:/workflow.yaml", "x"), "must be relative"},
		{"drive with dot prefix", regular("./C:/workflow.yaml", "x"), "must be relative"},
		{"symbolic link", entry{name: "project/link.yaml", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}, "symbolic link"},
	} {
		for format, build := range map[string]func(*testing.T, ...entry) []byte{"zip": zipped, "tar.gz": tarred} {
			_, err := archive.ReadFiles(context.Background(), build(t, regular("project/ok.yaml", "x"), test.member), generous)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("%s %s: error %v, want %q", format, test.name, err, test.want)
			}
		}
	}
	for format, build := range map[string]func(*testing.T, ...entry) []byte{"zip": zipped, "tar.gz": tarred} {
		_, err := archive.ReadFiles(context.Background(), build(t, regular("a.yaml", "x"), regular("./a.yaml", "y")), generous)
		if err == nil || !strings.Contains(err.Error(), "twice") {
			t.Errorf("%s duplicate: error %v", format, err)
		}
	}
}

func TestReadFiles_EnforcesLimits(t *testing.T) {
	large := strings.Repeat("a", 4096)
	for format, build := range map[string]func(*testing.T, ...entry) []byte{"zip": zipped, "tar.gz": tarred} {
		content := build(t, regular("one", large), regular("two", large))
		if _, err := archive.ReadFiles(context.Background(), content, archive.Limits{Bytes: 6000, Entries: 8}); !errors.Is(err, archive.ErrLimit) {
			t.Errorf("%s content over the limit: %v", format, err)
		}
		if _, err := archive.ReadFiles(context.Background(), content, archive.Limits{Bytes: 1 << 20, Entries: 1}); !errors.Is(err, archive.ErrLimit) {
			t.Errorf("%s entries over the limit: %v", format, err)
		}
	}
}

func TestReadFiles_RefusesOtherFormats(t *testing.T) {
	var plain bytes.Buffer
	writer := tar.NewWriter(&plain)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"text": []byte("type: workflow\n"), "plain tar": plain.Bytes(), "empty": nil} {
		if _, err := archive.ReadFiles(context.Background(), content, generous); err == nil || !strings.Contains(err.Error(), "ZIP file or a gzip-compressed tar file") {
			t.Errorf("%s: error %v", name, err)
		}
	}
	corrupt := zipped(t, regular("a.yaml", strings.Repeat("x", 100)))
	corrupt[len(corrupt)/3] ^= 0xff
	if _, err := archive.ReadFiles(context.Background(), corrupt, generous); err == nil {
		t.Error("accepted a corrupted ZIP archive")
	}
}
