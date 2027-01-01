// Package bucket stores one object per key in an existing S3-compatible bucket.
// Keys are used directly without a namespace prefix, so the bucket must be
// dedicated to this store. Listings use S3 rather than a separate key index.
//
// Object writes are atomic, but a failed response does not prove publication
// failed and no previous version is restored. Runtime errors hide endpoint,
// bucket, and credentials so callers can safely report them to jobs.
package bucket

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// streamPartBytes bounds the sequential multipart buffer. S3 requires
// at least 5 MiB per part except the last; this is not an artifact size limit.
const streamPartBytes = 5 << 20

// Store provides concurrent access to one project's bucket.
type Store struct {
	// Startup errors identify endpoint and bucket; runtime errors omit them.
	endpoint, name string
	client         *minio.Client
}

// Access contains the bucket location and static authentication credentials.
type Access struct {
	Endpoint, Name, Region, Key, Secret string
}

// Open validates connection settings and checks that the bucket exists before
// startup completes. Configuration and connection errors identify the field or
// location for operators, instead of delaying failure until the first write.
func Open(ctx context.Context, access Access) (*Store, error) {
	address, secure, err := addressOf(access.Endpoint)
	if err != nil {
		return nil, err
	}
	if access.Name == "" {
		return nil, errors.New("field bucket: bucket name is required")
	}
	// Incomplete static credentials would select unsigned requests, which a
	// public bucket might accept. Require both and name the configuration fields
	// access-key and secret-key so the operator can find them directly.
	if access.Key == "" {
		return nil, errors.New("field access-key: credential is required")
	}
	if access.Secret == "" {
		return nil, errors.New("field secret-key: credential is required")
	}
	client, err := minio.New(address, &minio.Options{
		Creds:  credentials.NewStaticV4(access.Key, access.Secret, ""),
		Secure: secure,
		Region: access.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("the store at %s: %w", access.Endpoint, err)
	}
	store := &Store{endpoint: access.Endpoint, name: access.Name, client: client}
	if err := store.checkBucket(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

// checkBucket verifies startup connectivity and includes the configured location
// in errors so operators can correct it.
func (s *Store) checkBucket(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.name)
	if err != nil {
		return fmt.Errorf("checking bucket %s at %s: %w", s.name, s.endpoint, startupProblem(err))
	}
	if !exists {
		return fmt.Errorf("bucket %s does not exist at %s", s.name, s.endpoint)
	}
	return nil
}

// startupProblem keeps the network cause of a failed startup check, such as an
// untrusted certificate or an unknown host, without the request URL. Only the
// operator sees it; response text stays hidden as in other storage errors.
func startupProblem(err error) error {
	if cause, ok := networkCause(err); ok {
		return cause
	}
	return storeRefusal(err)
}

// networkCause returns the failure of an HTTP exchange when it carries no
// response text: certificate, connection and transport errors. HTTP parsing
// errors are excluded because they can quote the bytes the server sent.
func networkCause(err error) (error, bool) {
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return certificate, true
	}
	for _, known := range []error{http.ErrSchemeMismatch, io.ErrUnexpectedEOF, io.EOF} {
		if errors.Is(err, known) {
			return known, true
		}
	}
	var connection *net.OpError
	if errors.As(err, &connection) {
		switch connection.Op {
		case "dial", "read", "write":
			return connection, true
		case "proxyconnect":
			// The proxy's own answer can be quoted inside; keep only safe causes.
			if inner, ok := networkCause(connection.Err); ok {
				return &net.OpError{Op: connection.Op, Net: connection.Net, Err: inner}, true
			}
		}
	}
	return nil, false
}

// CheckHealth verifies bucket availability without exposing its location on the
// public health endpoint.
func (s *Store) CheckHealth(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.name)
	if err != nil {
		return fmt.Errorf("checking bucket: %w", storeRefusal(err))
	}
	if !exists {
		return errors.New("storage bucket does not exist")
	}
	return nil
}

// Close is a no-op; individual HTTP requests release their own resources.
func (s *Store) Close() error { return nil }

// Put replaces key with size bytes, or reads until EOF when size is -1.
// For a known size, short input fails and excess input is ignored.
// A failure may occur after publication, so it does not imply rollback.
func (s *Store) Put(ctx context.Context, key string, content io.Reader, size int64) error {
	if size == -1 {
		if err := s.putStream(ctx, key, content); err != nil {
			return fmt.Errorf("writing %s: %w", key, err)
		}
		return nil
	}
	options := minio.PutObjectOptions{
		DisableMultipart: size >= 0 && size <= 5<<30,
		NumThreads:       1,
	}
	input := &inputReader{Reader: content}
	if _, err := s.client.PutObject(ctx, s.name, key, input, size, options); err != nil {
		if input.err == nil {
			err = storeRefusal(err)
		} else {
			err = input.err
		}
		return fmt.Errorf("writing %s: %w", key, err)
	}
	return nil
}

// inputReader keeps the first error from the caller's content. That error
// describes local input, not the storage service, so it keeps its message.
type inputReader struct {
	io.Reader
	err error
}

func (r *inputReader) Read(buffer []byte) (int, error) {
	n, err := r.Reader.Read(buffer)
	if err != nil && err != io.EOF && r.err == nil {
		r.err = err
	}
	return n, err
}

// Move copies within the bucket, then deletes the source. CopyObject supports
// objects up to 5 GiB. Resource chunks stay below this limit.
func (s *Store) Move(ctx context.Context, from, to string) error {
	if from == to {
		_, _, err := s.Stat(ctx, from)
		return err
	}
	destination := minio.CopyDestOptions{Bucket: s.name, Object: to}
	source := minio.CopySrcOptions{Bucket: s.name, Object: from}
	if _, err := s.client.CopyObject(ctx, destination, source); err != nil {
		return fmt.Errorf("moving %s to %s: %w", from, to, storeRefusal(err))
	}
	if err := s.client.RemoveObject(ctx, s.name, from, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("moving %s to %s: %w", from, to, storeRefusal(err))
	}
	return nil
}

// Get returns an object and its size from one request. Separate stat and get
// requests could observe different versions during replacement and produce a
// false size mismatch. The caller must close the reader. Missing objects return
// an error matching fs.ErrNotExist.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	content, info, _, err := minio.Core{Client: s.client}.GetObject(ctx, s.name, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	return hidingReader{content}, info.Size, nil
}

// hidingReader sanitizes streaming errors as well as the initial Get response,
// because transport errors can expose the backend address after Get succeeds.
type hidingReader struct{ io.ReadCloser }

func (s hidingReader) Read(buffer []byte) (int, error) {
	read, err := s.ReadCloser.Read(buffer)
	return read, storeRefusal(err)
}

// Close applies the same error boundary as Read, including for future client
// implementations that might expose transport details while closing.
func (s hidingReader) Close() error { return storeRefusal(s.ReadCloser.Close()) }

// Delete removes one object and succeeds if it is already absent.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := s.client.RemoveObject(ctx, s.name, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("deleting %s: %w", key, storeRefusal(err))
	}
	return nil
}

// Keys returns the requested key and slash-delimited descendants, sorted.
// It stats the key separately from listing prefix+"/" so similarly named
// neighbors do not increase listing traffic and charges before being filtered.
func (s *Store) Keys(ctx context.Context, prefix string) ([]string, error) {
	found := []string{}
	if _, err := s.client.StatObject(ctx, s.name, prefix, minio.StatObjectOptions{}); err == nil {
		found = append(found, prefix)
	} else if cause := storeRefusal(err); !errors.Is(cause, fs.ErrNotExist) {
		return nil, fmt.Errorf("listing prefix %s: %w", prefix, cause)
	}
	for object := range s.client.ListObjectsIter(ctx, s.name, minio.ListObjectsOptions{
		Prefix:    prefix + "/",
		Recursive: true,
	}) {
		if object.Err != nil {
			return nil, fmt.Errorf("listing prefix %s: %w", prefix, storeRefusal(object.Err))
		}
		found = append(found, object.Key)
	}
	return found, nil
}

// storeRefusal removes storage locations and credentials from errors returned by
// the S3 client; callers apply it to those errors only. It preserves
// missing-object identity and errors.Is matching for transport errors, including
// cancellation versus connection loss. Plain SDK parsing errors can quote
// untrusted response text, so their messages are hidden.
func storeRefusal(err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	response := minio.ToErrorResponse(err)
	switch {
	case response.Code == minio.NoSuchKey:
		return fs.ErrNotExist
	case isIdentifier(response.Code):
		return fmt.Errorf("storage error: %s", response.Code)
	case response.StatusCode != 0:
		return fmt.Errorf("storage request failed with HTTP status %d", response.StatusCode)
	case response.Code != "" || response.Message != "":
		// Untrusted response text may include addresses or credentials. Only
		// bounded identifier-shaped codes are safe to repeat under this policy.
		return errors.New("storage request failed")
	}
	// url.Error can wrap net.OpError; check it first to distinguish request
	// failures from errors received while streaming the response.
	var requestError *url.Error
	if errors.As(err, &requestError) {
		return hiddenRefusal{message: "storage request failed", cause: err}
	}
	var networkError *net.OpError
	if errors.As(err, &networkError) {
		return hiddenRefusal{message: "storage connection failed", cause: err}
	}
	return hiddenRefusal{message: "storage request failed", cause: err}
}

// maxCodeLength bounds error codes copied from untrusted responses. The 64-byte
// limit accommodates normal S3 codes while preventing unbounded diagnostic text;
// it is application policy. Tests enforce bounded output rather than this number.
const maxCodeLength = 64

// isIdentifier permits bounded ASCII alphanumeric error codes. Both limits
// prevent copying arbitrary response text into errors returned to jobs.
func isIdentifier(code string) bool {
	if code == "" || len(code) > maxCodeLength {
		return false
	}
	for index := 0; index < len(code); index++ {
		if character := code[index]; !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9') {
			return false
		}
	}
	return true
}

// hiddenRefusal exposes a safe message while preserving errors.Is checks.
// It deliberately omits Unwrap, which would let callers recover and print the
// original endpoint, bucket, or object location.
type hiddenRefusal struct {
	message string
	cause   error
}

func (s hiddenRefusal) Error() string { return s.message }

func (s hiddenRefusal) Is(target error) bool { return errors.Is(s.cause, target) }

// addressOf extracts the endpoint host and TLS setting. Require an explicit
// HTTP(S) scheme so omission cannot silently select unencrypted transport.
func addressOf(endpoint string) (string, bool, error) {
	const example = "expected an HTTP(S) endpoint such as https://s3.eu-west-3.amazonaws.com"
	address, err := url.Parse(endpoint)
	if err != nil {
		return "", false, fmt.Errorf("field endpoint: %s; invalid URL", example)
	}
	if address.User != nil {
		return "", false, fmt.Errorf("field endpoint: %s; must not contain credentials", example)
	}
	if address.RawQuery != "" || address.Fragment != "" {
		return "", false, fmt.Errorf("field endpoint: %s; must not contain query parameters or a fragment", example)
	}
	if address.Host == "" || (address.Scheme != "http" && address.Scheme != "https") {
		return "", false, fmt.Errorf("field endpoint: %s, got %q", example, endpoint)
	}
	if strings.Trim(address.Path, "/") != "" {
		return "", false, fmt.Errorf("field endpoint: %s without a path, got %q", example, endpoint)
	}
	return address.Host, address.Scheme == "https", nil
}
