//go:build integration

package store_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"sync"
	"testing"
	"testing/iotest"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

// The small threshold keeps activation-boundary fixtures cheap. Tests of
// chunk sizes use the production defaults.
const chunkThreshold = 64 << 10

// Match the production defaults when sizing fixtures in this external package.
const defaultChunkThreshold = 8 << 20 // chunks.go: defaultChunkThreshold
const chunkAverageTarget = 2 << 20    // chunks.go: nominal 2^chunkAverageBits

func blobKeyFor(etag string) string { return "resources/blob/sha256/" + etag }

func blobKeySet(t *testing.T, files *blobstore.Files) map[string]bool {
	t.Helper()
	keys, err := files.List(t.Context(), "resources/blob/sha256")
	if err != nil {
		t.Fatal(err)
	}
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		set[key] = true
	}
	return set
}

type chunkRow struct {
	blob   string
	length int64
}

func chunkRows(t *testing.T, database *db.Database, manifest string) []chunkRow {
	t.Helper()
	var out []chunkRow
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(t.Context(), "SELECT chunk, length FROM ordos_resource_chunks WHERE manifest = ? ORDER BY ordinal", manifest)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row chunkRow
			if err := rows.Scan(&row.blob, &row.length); err != nil {
				return err
			}
			out = append(out, row)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func putBytes(t *testing.T, s *store.Store, address objects.Address, content []byte, condition objects.Condition) objects.Object {
	t.Helper()
	object, err := s.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, bytes.NewReader(content), int64(len(content)), condition)
	if err != nil {
		t.Fatal(err)
	}
	return object
}

func TestSmallFileUsesSingleBlob(t *testing.T) {
	s, database, files := setupFiles(t)
	chunked := s.WithChunkThreshold(chunkThreshold)
	address := objects.Address{Namespace: "project", Key: "small"}
	content := make([]byte, chunkThreshold-1)
	rand.New(rand.NewSource(1)).Read(content)

	before := blobKeySet(t, files)
	object := putBytes(t, chunked, address, content, objects.Condition{})
	after := blobKeySet(t, files)

	if object.Kind != objects.File {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.File)
	}
	if object.Size != int64(len(content)) {
		t.Fatalf("size = %d, want %d", object.Size, len(content))
	}
	added := 0
	for key := range after {
		if !before[key] {
			added++
		}
	}
	if added != 1 {
		t.Fatalf("new blobs published = %d, want exactly 1 (the whole object)", added)
	}
	if rows := chunkRows(t, database, blobKeyFor(object.ETag)); len(rows) != 0 {
		t.Fatalf("unexpected manifest rows for a below-threshold object: %+v", rows)
	}
	if got := read(t, chunked, address.Namespace, address.Key); got != string(content) {
		t.Fatal("read-back content mismatch")
	}
}

// Check the single-blob boundary at the production threshold.
func TestFileJustUnderDefaultThresholdUsesSingleBlob(t *testing.T) {
	s, database, files := setupFiles(t)
	address := objects.Address{Namespace: "project", Key: "just-under"}
	content := make([]byte, defaultChunkThreshold-1)
	rand.New(rand.NewSource(2)).Read(content)

	before := blobKeySet(t, files)
	object := putBytes(t, s, address, content, objects.Condition{})
	after := blobKeySet(t, files)

	if object.Kind != objects.File {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.File)
	}
	added := 0
	for key := range after {
		if !before[key] {
			added++
		}
	}
	if added != 1 {
		t.Fatalf("new blobs published = %d, want exactly 1 (the whole object)", added)
	}
	if rows := chunkRows(t, database, blobKeyFor(object.ETag)); len(rows) != 0 {
		t.Fatalf("unexpected manifest rows for a below-threshold object: %+v", rows)
	}
}

func TestChunkDeduplication(t *testing.T) {
	s, database, files := setupFiles(t)
	address := objects.Address{Namespace: "project", Key: "large"}

	// Well above the default threshold, and large enough that the fixed
	// chunk-size parameters (independent of any threshold override) split it
	// into several real chunks.
	content := make([]byte, 24<<20)
	rand.New(rand.NewSource(7)).Read(content)
	first := putBytes(t, s, address, content, objects.Condition{})
	if first.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", first.Kind, objects.Chunked)
	}
	original := chunkRows(t, database, blobKeyFor(first.ETag))
	if len(original) < 4 {
		t.Fatalf("expected several chunks from %d bytes, got %d", len(content), len(original))
	}

	// A small, fixed-length, in-place change well clear of both ends: content
	// outside its immediate neighborhood — and every chunk boundary the
	// rolling hash found there — is untouched.
	edited := append([]byte(nil), content...)
	region := edited[len(edited)/2 : len(edited)/2+256]
	rand.New(rand.NewSource(99)).Read(region)

	before := blobKeySet(t, files)
	second := putBytes(t, s, address, edited, objects.Condition{Force: true})
	after := blobKeySet(t, files)
	if second.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", second.Kind, objects.Chunked)
	}

	added := 0
	for key := range after {
		if !before[key] {
			added++
		}
	}
	// The edit can affect at most the one or two chunks it falls in or
	// straddles, plus the manifest itself (always new: its content is the
	// hash sequence, which changed). Every other chunk's bytes, and hence its
	// hash, is identical to the first version and so writes no new blob.
	if added == 0 {
		t.Fatal("edit published no new blob at all")
	}
	if added > 4 {
		t.Fatalf("edit published %d new blobs, expected a small handful at most", added)
	}
	if added >= len(original)+1 {
		t.Fatalf("edit shared no chunks: %d new blobs out of %d original chunks", added, len(original))
	}

	if got := read(t, s, address.Namespace, address.Key); got != string(edited) {
		t.Fatal("read-back content mismatch after edit")
	}
}

// A large deterministic input gives enough chunks to check the size distribution.
func TestChunkSizeDistribution(t *testing.T) {
	s, database, _ := setupFiles(t)
	address := objects.Address{Namespace: "project", Key: "distribution"}
	content := make([]byte, 64<<20)
	rand.New(rand.NewSource(42)).Read(content)
	object := putBytes(t, s, address, content, objects.Condition{})
	if object.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.Chunked)
	}

	rows := chunkRows(t, database, blobKeyFor(object.ETag))
	if len(rows) < 10 {
		t.Fatalf("expected a large sample of chunks from %d bytes, got %d", len(content), len(rows))
	}
	var total, max int64
	for _, row := range rows {
		total += row.length
		if row.length > max {
			max = row.length
		}
	}
	average := total / int64(len(rows))
	// A generous band around chunkAverageTarget: content-defined chunking's
	// right-skew puts the realized average somewhat above the nominal 2 MiB,
	// but this must stay comfortably above the 1 MiB restic's own defaults
	// would give (too many PUTs for a large upload) and comfortably below
	// the ~8+ MiB the old MinSize=threshold design forced.
	low, high := int64(chunkAverageTarget)/2, int64(chunkAverageTarget)*5/2
	if average < low || average > high {
		t.Fatalf("average chunk size = %d bytes (%.1f MiB), want %d-%d MiB", average, float64(average)/(1<<20), low>>20, high>>20)
	}
	if max > defaultChunkThreshold {
		t.Fatalf("chunk of %d bytes exceeds the default activation threshold, breaking its memory bound", max)
	}
}

func TestChunkedRangeReads(t *testing.T) {
	s, database, _ := setupFiles(t)
	address := objects.Address{Namespace: "project", Key: "large"}
	content := make([]byte, 16<<20)
	rand.New(rand.NewSource(3)).Read(content)
	object := putBytes(t, s, address, content, objects.Condition{})
	if object.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.Chunked)
	}
	rows := chunkRows(t, database, blobKeyFor(object.ETag))
	if len(rows) < 3 {
		t.Fatalf("need at least 3 chunks for this test, got %d", len(rows))
	}

	boundary := rows[0].length // cumulative offset where chunk 0 ends and chunk 1 begins
	cases := []struct {
		name  string
		rng   objects.Range
		wants []byte
	}{
		{
			name:  "spans a chunk boundary",
			rng:   objects.Range{Offset: boundary - 50, Length: 100},
			wants: content[boundary-50 : boundary-50+100],
		},
		{
			name:  "within a single interior chunk",
			rng:   objects.Range{Offset: boundary + rows[1].length/2, Length: 40},
			wants: content[boundary+rows[1].length/2 : boundary+rows[1].length/2+40],
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			body, _, err := s.Open(t.Context(), address, "", testCase.rng)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(body)
			body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, testCase.wants) {
				t.Fatalf("range mismatch: got %d bytes, want %d bytes", len(got), len(testCase.wants))
			}
		})
	}
}

func TestChunkRetention(t *testing.T) {
	s, database, files := setupFiles(t)
	address := objects.Address{Namespace: "project", Key: "large"}
	content := make([]byte, 16<<20)
	rand.New(rand.NewSource(11)).Read(content)
	object := putBytes(t, s, address, content, objects.Condition{})
	if object.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.Chunked)
	}
	manifest := blobKeyFor(object.ETag)
	rows := chunkRows(t, database, manifest)
	if len(rows) < 3 {
		t.Fatalf("need at least 3 chunks for this test, got %d", len(rows))
	}

	if n := collect(t, s); n != 0 {
		t.Fatalf("collected a referenced chunked object: %d", n)
	}
	if _, _, err := files.Read(t.Context(), manifest); err != nil {
		t.Fatalf("manifest missing while referenced: %v", err)
	}
	for _, row := range rows {
		if _, _, err := files.Read(t.Context(), row.blob); err != nil {
			t.Fatalf("chunk %s missing while referenced: %v", row.blob, err)
		}
	}

	if err := s.Delete(t.Context(), address, objects.Condition{ETag: object.ETag}); err != nil {
		t.Fatal(err)
	}
	want := 1 + len(rows) // the manifest, plus every one of its chunks
	if removed := collect(t, s); removed != want {
		t.Fatalf("removed = %d, want %d (manifest + %d chunks)", removed, want, len(rows))
	}
	if _, _, err := files.Read(t.Context(), manifest); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("manifest survived GC: %v", err)
	}
	for _, row := range rows {
		if _, _, err := files.Read(t.Context(), row.blob); !errors.Is(err, blobstore.ErrNotFound) {
			t.Fatalf("chunk %s survived GC: %v", row.blob, err)
		}
	}
	var remaining int
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT count(*) FROM ordos_resource_chunks WHERE manifest = ?", manifest).Scan(&remaining)
	}); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("ordos_resource_chunks rows survived their manifest's GC: %d", remaining)
	}
}

// pauseAfter blocks any Read once at least `at` bytes have already been
// delivered, until resume is closed, then behaves like source again. It lets
// a test observe state while a multi-chunk upload is genuinely in flight,
// mid-stream, rather than only before the first byte or after the last.
type pauseAfter struct {
	source          io.Reader
	pos, at         int64
	once            sync.Once
	started, resume chan struct{}
}

func (r *pauseAfter) Read(p []byte) (int, error) {
	if r.pos >= r.at {
		r.once.Do(func() { close(r.started) })
		<-r.resume
	}
	n, err := r.source.Read(p)
	r.pos += int64(n)
	return n, err
}

func TestCleanupDuringChunkedUpload(t *testing.T) {
	s, _, files := setupFiles(t)
	chunked := s.WithChunkThreshold(chunkThreshold)
	address := objects.Address{Namespace: "project", Key: "large"}

	// Comfortably more than one chunk's worth of content on either side of
	// the pause point (chunkAverageTarget), so chunks are published (and more
	// remain) whichever side of it we land on.
	content := make([]byte, 32<<20)
	rand.New(rand.NewSource(5)).Read(content)
	reader := &pauseAfter{source: bytes.NewReader(content), at: int64(len(content)) / 2, started: make(chan struct{}), resume: make(chan struct{})}

	result := make(chan error, 1)
	go func() {
		_, err := chunked.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, reader, int64(len(content)), objects.Condition{})
		result <- err
	}()
	<-reader.started

	published := blobKeySet(t, files)
	if len(published) == 0 {
		t.Fatal("no chunk published before later chunks blocked")
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("collected a published chunk from an in-flight upload: %d", n)
	}
	// Every blob published before the pause must still be exactly as
	// published: an in-flight upload's own chunk leases are what protect
	// them, with no catalog row or attribution yet to do it instead.
	for key := range published {
		if _, _, err := files.Read(t.Context(), key); err != nil {
			t.Fatalf("published chunk %s did not survive: %v", key, err)
		}
	}

	close(reader.resume)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	object, err := s.Head(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	if object.Kind != objects.Chunked {
		t.Fatalf("kind = %q, want %q", object.Kind, objects.Chunked)
	}
	if got := read(t, s, address.Namespace, address.Key); got != string(content) {
		t.Fatal("read-back content mismatch")
	}
}

func TestActivityDistinguishesFileFromManifest(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job").WithChunkThreshold(chunkThreshold)
	data := make([]byte, 16<<20)
	object := putBytes(t, worker, objects.Address{Namespace: "project", Key: "large"}, data, objects.Condition{})
	if object.Kind != objects.Chunked {
		t.Fatalf("expected chunked object, got %s", object.Kind)
	}
	body, _, err := s.OpenBlob(t.Context(), object.ETag)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := io.ReadAll(body)
	body.Close()
	if err != nil {
		t.Fatal(err)
	}
	putBytes(t, worker, objects.Address{Namespace: "project", Key: "manifest-copy"}, manifest, objects.Condition{})
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Key: "manifest-copy", Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("activity: %+v %v", page, err)
	}
	content, recorded, err := s.OpenActivityVersion(t.Context(), "run", page.Items[0].ObjectID, page.Items[0].Revision, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer content.Close()
	got, err := io.ReadAll(content)
	if err != nil || !bytes.Equal(got, manifest) || recorded.Kind != objects.File {
		t.Fatalf("plain manifest file read as chunked content: kind=%s bytes=%d err=%v", recorded.Kind, len(got), err)
	}
}

func TestContentETagMatchesStoredETag(t *testing.T) {
	s, _, _ := setupFiles(t)
	random := rand.New(rand.NewSource(7))
	for _, size := range []int{0, 5, defaultChunkThreshold - 1, defaultChunkThreshold, 3 * defaultChunkThreshold} {
		content := make([]byte, size)
		random.Read(content)
		stored := putBytes(t, s, objects.Address{Namespace: "project", Key: "etag"}, content, objects.Condition{Force: true})
		computed, err := objects.ContentETag(bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		if computed != stored.ETag {
			t.Fatalf("%d bytes: ContentETag = %s, stored ETag %s (%s)", size, computed, stored.ETag, stored.Kind)
		}
	}
}

func TestInterruptedUploadDoesNotReplaceObject(t *testing.T) {
	for _, size := range []int64{-1, 2 * chunkThreshold} {
		for _, received := range []int{5, chunkThreshold, chunkThreshold + 1} {
			t.Run(fmt.Sprintf("size=%d/received=%d", size, received), func(t *testing.T) {
				s, _ := setup(t)
				s = s.WithChunkThreshold(chunkThreshold)
				address := objects.Address{Namespace: "project", Key: "upload"}
				original := putBytes(t, s, address, []byte("original"), objects.Condition{})
				body := io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("x"), received)), iotest.ErrReader(io.ErrUnexpectedEOF))
				_, err := s.Put(t.Context(), address, objects.Object{}, body, size, objects.Condition{ETag: original.ETag})
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("interrupted upload: got %v, want unexpected EOF", err)
				}
				if got := read(t, s, address.Namespace, address.Key); got != "original" {
					t.Fatalf("failed upload replaced original: %q", got)
				}
			})
		}
	}
}

type finalErrorReader struct{ *bytes.Reader }

func (r finalErrorReader) Read(buffer []byte) (int, error) {
	n, err := r.Reader.Read(buffer)
	if n > 0 && r.Len() == 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestUploadErrorWithFullBufferRespectsDeclaredSize(t *testing.T) {
	for _, declared := range []int64{-1, chunkThreshold, 2 * chunkThreshold} {
		t.Run(fmt.Sprint(declared), func(t *testing.T) {
			s, _ := setup(t)
			s = s.WithChunkThreshold(chunkThreshold)
			address := objects.Address{Namespace: "project", Key: "upload"}
			body := finalErrorReader{bytes.NewReader(make([]byte, chunkThreshold))}
			_, err := s.Put(t.Context(), address, objects.Object{}, body, declared, objects.Condition{})
			if declared == chunkThreshold {
				if err != nil {
					t.Fatalf("complete declared content: %v", err)
				}
				if got := read(t, s, address.Namespace, address.Key); len(got) != chunkThreshold {
					t.Fatalf("stored %d bytes, want %d", len(got), chunkThreshold)
				}
			} else {
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("incomplete content: %v", err)
				}
				if _, err := s.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
					t.Fatalf("incomplete object published: %v", err)
				}
			}
		})
	}
}
