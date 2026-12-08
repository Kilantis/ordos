//go:build integration

package archive_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"

	"code.kilantis.com/ordos/internal/archive"
)

// member describes one entry of a test archive.
type member struct {
	name, body, target string
	kind               byte
	mode               int64
}

func file(name, body string) member {
	return member{name: name, body: body, kind: tar.TypeReg, mode: 0o644}
}

func directory(name string) member {
	return member{name: name, kind: tar.TypeDir, mode: 0o755}
}

func link(name, target string) member {
	return member{name: name, target: target, kind: tar.TypeSymlink, mode: 0o777}
}

// archiveOf writes members as an uncompressed tar stream, without the checks
// the package applies, so that invalid archives can be built.
func archiveOf(t *testing.T, members ...member) []byte {
	t.Helper()
	var content bytes.Buffer
	writer := tar.NewWriter(&content)
	for _, entry := range members {
		header := &tar.Header{Name: entry.name, Typeflag: entry.kind, Linkname: entry.target, Mode: entry.mode, Size: int64(len(entry.body))}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatalf("write header %q: %v", entry.name, err)
		}
		if _, err := writer.Write([]byte(entry.body)); err != nil {
			t.Fatalf("write body %q: %v", entry.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return content.Bytes()
}

func gzipOf(t *testing.T, content []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(content); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close compressor: %v", err)
	}
	return compressed.Bytes()
}

func limits() archive.Limits { return archive.Limits{Bytes: 1 << 20, Entries: 64} }
