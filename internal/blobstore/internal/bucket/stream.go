package bucket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/minio/minio-go/v7"
)

// S3 accepts at most 10,000 parts. Fixed 5 MiB parts bound one streamed object
// to about 49 GiB without allocating a buffer proportional to its total size.
const maxStreamParts = 10000

// Cleanup gets a separate, bounded request budget after upload cancellation.
const abortTimeout = 30 * time.Second

// putStream owns the upload ID so cancellation can abort this upload even when
// the caller's context is already done. The SDK's high-level streaming upload
// reuses that cancelled context for its abort request.
func (s *Store) putStream(ctx context.Context, key string, content io.Reader) (err error) {
	core := minio.Core{Client: s.client}
	uploadID, err := core.NewMultipartUpload(ctx, s.name, key, minio.PutObjectOptions{})
	if err != nil {
		return storeRefusal(err)
	}
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
		defer cancel()
		if abortErr := core.AbortMultipartUpload(cleanup, s.name, key, uploadID); abortErr != nil {
			// The SDK recognizes only direct S3 errors, so sanitize the abort
			// error before joining it; err is already sanitized or local.
			err = errors.Join(err, fmt.Errorf("aborting incomplete upload: %w", storeRefusal(abortErr)))
		}
	}()
	buffer := make([]byte, streamPartBytes)
	var parts []minio.CompletePart
	for number := 1; ; number++ {
		size, readErr := readStreamPart(ctx, content, buffer)
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if size == 0 && len(parts) > 0 {
			break
		}
		if number > maxStreamParts {
			return fmt.Errorf("stream exceeds %d multipart parts of %d bytes", maxStreamParts, streamPartBytes)
		}
		part, err := core.PutObjectPart(ctx, s.name, key, uploadID, number,
			bytes.NewReader(buffer[:size]), int64(size), minio.PutObjectPartOptions{})
		if err != nil {
			return storeRefusal(err)
		}
		parts = append(parts, minio.CompletePart{PartNumber: number, ETag: part.ETag})
		if readErr == io.EOF {
			break
		}
	}
	_, err = core.CompleteMultipartUpload(ctx, s.name, key, uploadID, parts, minio.PutObjectOptions{})
	return storeRefusal(err)
}

// readStreamPart preserves errors returned alongside a full buffer. ReadFull
// would discard such an error, potentially publishing an incomplete source.
func readStreamPart(ctx context.Context, source io.Reader, buffer []byte) (int, error) {
	read := 0
	for read < len(buffer) {
		if err := ctx.Err(); err != nil {
			return read, err
		}
		n, err := source.Read(buffer[read:])
		read += n
		if err != nil {
			return read, err
		}
	}
	return read, nil
}
