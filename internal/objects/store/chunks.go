package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/restic/chunker"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects"
)

// errShortChunkedContent reports an upload shorter than its declared size.
var errShortChunkedContent = errors.New("content is shorter than the declared size")

// boundedContent enforces the declared upload size and checks cancellation.
type boundedContent struct {
	ctx     context.Context
	source  io.Reader
	size    int64
	read    int64
	failure error
}

func (c *boundedContent) Read(buffer []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	if c.failure != nil {
		return 0, c.failure
	}
	if c.size >= 0 {
		if c.read >= c.size {
			return 0, io.EOF
		}
		if left := c.size - c.read; int64(len(buffer)) > left {
			buffer = buffer[:left]
		}
	}
	n, err := c.source.Read(buffer)
	c.read += int64(n)
	if c.size >= 0 && c.read >= c.size {
		return n, nil
	}
	if err == io.EOF && c.size >= 0 {
		err = errShortChunkedContent
	}
	if err != nil && err != io.EOF {
		// ReadFull and the chunker interpret the bare ErrUnexpectedEOF as a
		// normal final partial buffer. Preserve source failures across reads,
		// including when ReadFull consumes a full buffer and drops its error.
		c.failure = fmt.Errorf("read object content: %w", err)
		return n, c.failure
	}
	return n, err
}

// Files below 8 MiB stay in one blob. This activation threshold is
// independent of the chunk-size parameters below: it only decides whether an
// object is chunked at all, not how big its chunks are once it is.
// objects.ContentETag computes the ETag of content stored with it.
const defaultChunkThreshold = objects.ChunkThreshold

// Floor for a configured chunk threshold: below this, the peek buffer and the
// chunking decision add more overhead than they save.
const minChunkThreshold = 64 << 10

// Use restic's example Rabin polynomial for stable chunk boundaries.
const chunkPolynomial = objects.ChunkPolynomial

// Chunks average about 2 MiB, balancing deduplication against storage requests.
const (
	chunkMinSize     = objects.ChunkMinSize     // 1 MiB
	chunkMaxSize     = objects.ChunkMaxSize     // 8 MiB; must not exceed defaultChunkThreshold
	chunkAverageBits = objects.ChunkAverageBits // 2^21 = 2 MiB nominal average
)

// manifestEntry keeps a chunk protected until its manifest is committed.
type manifestEntry struct {
	blob   string
	length int64
	lease  *transfer
}

// putContent streams small uploads and chunks larger ones. Unknown sizes need
// a threshold-sized lookahead. Keep the returned leases until publication commits.
func (s *Store) putContent(ctx context.Context, content io.Reader, size int64) (blob string, total int64, etag string, kind string, lease *transfer, chunks []manifestEntry, err error) {
	bounded := &boundedContent{ctx: ctx, source: content, size: size}
	threshold := s.chunkThresholdOrDefault()
	if size >= 0 && size < int64(threshold) {
		blob, total, etag, lease, err = s.putBlob(ctx, bounded, size)
		return blob, total, etag, objects.File, lease, nil, err
	}
	peek := make([]byte, threshold)
	n, peekErr := io.ReadFull(bounded, peek)
	if bounded.failure != nil {
		return "", 0, "", "", nil, nil, bounded.failure
	}
	switch {
	case peekErr == nil:
		// Filled the whole peek buffer without hitting EOF: at least
		// threshold bytes exist, so the object is chunked.
	case errors.Is(peekErr, io.EOF), errors.Is(peekErr, io.ErrUnexpectedEOF):
		blob, total, etag, lease, err = s.putBlob(ctx, bytes.NewReader(peek[:n]), int64(n))
		return blob, total, etag, objects.File, lease, nil, err
	default:
		return "", 0, "", "", nil, nil, peekErr
	}

	combined := io.MultiReader(bytes.NewReader(peek), bounded)
	split := chunker.New(combined, chunkPolynomial, chunker.WithBoundaries(chunkMinSize, chunkMaxSize), chunker.WithAverageBits(chunkAverageBits))
	buf := make([]byte, chunkMaxSize)

	var pieces []manifestEntry
	release := func() {
		for _, piece := range pieces {
			piece.lease.close()
		}
	}
	for {
		part, err := split.Next(buf)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			release()
			return "", 0, "", "", nil, nil, err
		}
		// part.Data aliases buf, which Next overwrites on its next call:
		// putBlob must fully consume it (it does, staging and hashing the
		// bytes synchronously) before this loop asks split for another chunk.
		pieceBlob, pieceSize, _, pieceLease, err := s.putBlob(ctx, bytes.NewReader(part.Data), int64(len(part.Data)))
		if err != nil {
			release()
			return "", 0, "", "", nil, nil, err
		}
		pieces = append(pieces, manifestEntry{blob: pieceBlob, length: pieceSize, lease: pieceLease})
	}

	if len(pieces) == 1 {
		return pieces[0].blob, pieces[0].length, blobEtag(pieces[0].blob), objects.File, pieces[0].lease, nil, nil
	}

	var manifest bytes.Buffer
	for _, piece := range pieces {
		hash, err := hex.DecodeString(blobEtag(piece.blob))
		if err != nil {
			release()
			return "", 0, "", "", nil, nil, err
		}
		manifest.Write(hash)
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(piece.length))
		manifest.Write(length[:])
		total += piece.length
	}
	manifestBlob, _, manifestEtag, manifestLease, err := s.putBlob(ctx, bytes.NewReader(manifest.Bytes()), int64(manifest.Len()))
	if err != nil {
		release()
		return "", 0, "", "", nil, nil, err
	}
	return manifestBlob, total, manifestEtag, objects.Chunked, manifestLease, pieces, nil
}

// blobEtag extracts the hash from a key produced by blobKey.
func blobEtag(blob string) string {
	return blob[len(blobPrefix):]
}

// publishChunks records chunk order in the same transaction as the object.
// Identical manifests reuse their existing rows.
func publishChunks(ctx context.Context, tx *sql.Tx, manifest string, chunks []manifestEntry) error {
	for ordinal, chunk := range chunks {
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_chunks(manifest,ordinal,chunk,length) VALUES(?,?,?,?) ON CONFLICT(manifest,ordinal) DO NOTHING",
			manifest, ordinal, chunk.blob, chunk.length); err != nil {
			return err
		}
	}
	return nil
}

// chunkSpan selects a byte range within one chunk.
type chunkSpan struct {
	blob           string
	offset, length int64
}

// openChunked maps an object range to chunk ranges, opened one at a time.
func (s *Store) openChunked(ctx context.Context, manifest string, offset, length int64) (io.ReadCloser, error) {
	var spans []chunkSpan
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT chunk, length FROM ordos_resource_chunks WHERE manifest = ? ORDER BY ordinal", manifest)
		if err != nil {
			return err
		}
		defer rows.Close()
		end := offset + length
		var cursor, covered int64
		for rows.Next() {
			var blob string
			var chunkLength int64
			if err := rows.Scan(&blob, &chunkLength); err != nil {
				return err
			}
			chunkStart, chunkEnd := cursor, cursor+chunkLength
			cursor = chunkEnd
			if chunkEnd <= offset {
				continue
			}
			if chunkStart >= end {
				break
			}
			spanStart := max(int64(0), offset-chunkStart)
			spanStop := min(chunkLength, end-chunkStart)
			if spanStop > spanStart {
				spans = append(spans, chunkSpan{blob: blob, offset: spanStart, length: spanStop - spanStart})
				covered += spanStop - spanStart
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if covered != length {
			return objects.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &chunkedRange{ctx: ctx, files: s.files, spans: spans}, nil
}

// chunkedRange reads consecutive chunk spans with one open reader at a time.
type chunkedRange struct {
	ctx     context.Context
	files   *blobstore.Files
	spans   []chunkSpan
	current io.ReadCloser
}

func (r *chunkedRange) Read(data []byte) (int, error) {
	for r.current == nil {
		if len(r.spans) == 0 {
			return 0, io.EOF
		}
		next := r.spans[0]
		r.spans = r.spans[1:]
		body, _, err := r.files.ReadRange(r.ctx, next.blob, next.offset, next.length)
		if err != nil {
			return 0, err
		}
		r.current = body
	}
	n, err := r.current.Read(data)
	if errors.Is(err, io.EOF) {
		closeErr := r.current.Close()
		r.current = nil
		if n > 0 {
			return n, nil
		}
		if closeErr != nil {
			return 0, closeErr
		}
		return r.Read(data)
	}
	return n, err
}

func (r *chunkedRange) Close() error {
	r.spans = nil
	if r.current == nil {
		return nil
	}
	err := r.current.Close()
	r.current = nil
	return err
}
