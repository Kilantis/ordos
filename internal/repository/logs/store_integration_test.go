//go:build integration

package logs_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
)

func TestArchivedLogsPreserveAddressesAndIsolation(t *testing.T) {
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	files := disk.Files()
	old := `{"type":"job","attempt":1}` + "\n"
	if err = files.Write(t.Context(), "log/old", strings.NewReader(old), int64(len(old))); err != nil {
		t.Fatal(err)
	}
	reader, err := logfiles.NewStore(files, "old").ReadArchive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || string(data) != old {
		t.Fatalf("historical log %q %v", data, err)
	}
	if err = logfiles.NewStore(files, "new").Archive(t.Context(), strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}
	if remaining, err := logfiles.RemoveAttempts(t.Context(), files, []string{"new"}); err != nil || len(remaining) != 0 {
		t.Fatalf("cleanup %v %v", remaining, err)
	}
	if _, _, err = files.Read(t.Context(), "log/new"); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatal("deleted log remains", err)
	}
	reader, err = logfiles.NewStore(files, "old").ReadArchive(t.Context())
	if err != nil {
		t.Fatal("cleanup removed another attempt", err)
	}
	reader.Close()
	for _, attempt := range []string{"", "../old", "old/another"} {
		if err = logfiles.NewStore(files, attempt).Archive(t.Context(), strings.NewReader("bad"), 3); err == nil {
			t.Fatalf("accepted invalid attempt %q", attempt)
		}
	}
}
