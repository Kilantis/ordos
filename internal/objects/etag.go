package objects

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/restic/chunker"
)

// Content of ChunkThreshold bytes or more is stored as content-defined
// chunks of ChunkMinSize to ChunkMaxSize bytes, about 2^ChunkAverageBits on
// average, cut with restic's example Rabin polynomial so boundaries are
// stable across uploads. Smaller content stays in one blob.
const (
	ChunkThreshold   = 8 << 20
	ChunkMinSize     = 1 << 20
	ChunkMaxSize     = 8 << 20
	ChunkAverageBits = 21

	ChunkPolynomial chunker.Pol = 0x3DA3358B4DC173
)

// ContentETag returns the ETag the object store records for content stored
// with the default threshold: the SHA-256 of content below ChunkThreshold or
// cut into one chunk, otherwise the SHA-256 of its chunk list, each chunk's
// SHA-256 followed by its length as a big-endian 64-bit integer.
func ContentETag(content io.Reader) (string, error) {
	source := &contentErrors{Reader: content}
	peek := make([]byte, ChunkThreshold)
	n, err := io.ReadFull(source, peek)
	if source.err != nil {
		return "", source.err
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		sum := sha256.Sum256(peek[:n])
		return hex.EncodeToString(sum[:]), nil
	}
	if err != nil {
		return "", err
	}
	split := chunker.New(io.MultiReader(bytes.NewReader(peek), source), ChunkPolynomial, chunker.WithBoundaries(ChunkMinSize, ChunkMaxSize), chunker.WithAverageBits(ChunkAverageBits))
	buffer := make([]byte, ChunkMaxSize)
	var manifest bytes.Buffer
	var first [sha256.Size]byte
	chunks := 0
	for {
		part, err := split.Next(buffer)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(part.Data)
		if chunks == 0 {
			first = sum
		}
		chunks++
		manifest.Write(sum[:])
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part.Data)))
		manifest.Write(length[:])
	}
	if chunks == 1 {
		return hex.EncodeToString(first[:]), nil
	}
	sum := sha256.Sum256(manifest.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

// contentErrors keeps source errors distinct from ReadFull's normal short
// final buffer, including errors returned alongside a complete buffer.
type contentErrors struct {
	io.Reader
	err error
}

func (r *contentErrors) Read(buffer []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.Reader.Read(buffer)
	if err != nil && err != io.EOF {
		r.err = fmt.Errorf("read content for ETag: %w", err)
		return n, r.err
	}
	return n, err
}

// FilesETag identifies the same set of files during planning and publication.
func FilesETag(files map[string]FileState) (string, error) {
	// JSON sorts the keys. Each file state includes content, kind and mode.
	data, err := json.Marshal(files)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
