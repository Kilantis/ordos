// Package storetest serves an in-memory S3 bucket, so tests exercise the real
// object store without external storage or credentials.
package storetest

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
)

// Distinctive values avoid false positives when tests check that errors hide
// them: ordinary words could also occur in harmless messages.
const (
	bucketName = "ordos-tests"
	region     = "us-east-1"
	accessKey  = "AKIAWHOEVERASKED"
	secretKey  = "wJalrXUtnFEMIproofOfIt"
)

// Open returns an empty store backed by its own bucket until the test ends.
func Open(t testing.TB) *blobstore.Store {
	t.Helper()
	return Start(t).Open(t)
}

// OpenFailing returns a store whose every object request is refused.
func OpenFailing(t testing.TB) *blobstore.Store {
	t.Helper()
	b := Start(t)
	b.ErrorCode = "AccessDenied"
	return b.Open(t)
}

// Start serves an empty bucket until the test ends.
func Start(t testing.TB) *Bucket {
	t.Helper()
	b := &Bucket{Name: bucketName, objects: map[string]object{}}
	b.server = httptest.NewServer(b)
	t.Cleanup(b.Close)
	return b
}

// Open connects a store to the bucket. Several stores may share one bucket.
func (b *Bucket) Open(t testing.TB) *blobstore.Store {
	t.Helper()
	store, err := blobstore.Open(t.Context(), b.Settings())
	if err != nil {
		t.Fatalf("opening the test bucket: %v", err)
	}
	return store
}

// Settings returns the connection settings of a correctly configured client.
func (b *Bucket) Settings() blobstore.S3 {
	return blobstore.S3{
		Endpoint: b.server.URL, Bucket: bucketName, Region: region,
		AccessKey: accessKey, SecretKey: secretKey,
	}
}

// Close stops the server, making the bucket unreachable. It may be called twice.
func (b *Bucket) Close() { b.server.Close() }

// SetModified changes an object's last-write time. The key must exist.
func (b *Bucket) SetModified(t testing.TB, key string, modified time.Time) {
	t.Helper()
	b.Lock()
	defer b.Unlock()
	stored, found := b.objects[key]
	if !found {
		t.Fatalf("no object %s in the test bucket", key)
	}
	stored.modified = modified
	b.objects[key] = stored
}

// Inject stores an object without the client's key validation.
func (b *Bucket) Inject(key, content string) {
	b.Lock()
	defer b.Unlock()
	b.objects[key] = object{bytes: []byte(content), modified: time.Now().UTC()}
}

// Uploads counts the multipart requests received so far.
type Uploads struct{ Parts, Completed, Aborted, Pending int }

// Uploads returns the multipart activity of the bucket.
func (b *Bucket) Uploads() Uploads {
	b.Lock()
	defer b.Unlock()
	return Uploads{Parts: b.uploadedParts, Completed: b.completedUploads, Aborted: b.abortedUploads, Pending: len(b.uploads)}
}

// Bucket is an in-memory S3 server supporting object access, multipart uploads,
// prefix listings and deletion. Hold its lock to change the exported fields,
// which make it misbehave on purpose.
type Bucket struct {
	sync.Mutex
	server  *httptest.Server
	objects map[string]object

	uploads                                         map[string]*multipartUpload
	nextUpload                                      int
	uploadedParts, completedUploads, abortedUploads int

	// Name is the only bucket that exists.
	Name string
	// AllowAnonymous tests that clients reject missing credentials themselves,
	// even when the backend would accept them.
	AllowAnonymous bool
	// OnList runs once when listing starts, allowing cancellation during a request.
	OnList func()
	// ErrorCode applies to every object operation, not only writes.
	ErrorCode string
	// Undeletable is a key whose deletion is refused.
	Undeletable string
	// ErrorMessage and ErrorDescription exercise all error-text sources consumed
	// by the client.
	ErrorMessage, ErrorDescription string
	// StatusOnly emits a valid empty Error element, leaving only the HTTP status.
	// An empty body would instead make the client synthesize a code and message.
	StatusOnly bool
	// ResetRead closes the connection after half the advertised object bytes.
	ResetRead bool
	// ContentLength overrides the header to test inconsistent size metadata.
	ContentLength int64
	// IgnorePrefix returns every key from a listing.
	IgnorePrefix bool
	// FailContinuation returns one listing page, then fails the continuation request.
	FailContinuation bool
}

// object stores the bytes for one key.
type object struct {
	bytes    []byte
	modified time.Time
}

type multipartUpload struct {
	key   string
	parts map[int][]byte
}

// chunked identifies AWS's signed streaming payload format used over HTTP.
const chunked = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD"

// unchunked strips length/signature framing; a zero-length chunk ends the body.
func unchunked(body []byte) ([]byte, error) {
	var content []byte
	for {
		headerEnd := bytes.Index(body, []byte("\r\n"))
		if headerEnd < 0 {
			return nil, fmt.Errorf("missing chunk header terminator in %d bytes", len(body))
		}
		hexSize, _, _ := strings.Cut(string(body[:headerEnd]), ";")
		size, err := strconv.ParseInt(hexSize, 16, 64)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("invalid chunk size %q", hexSize)
		}
		body = body[headerEnd+2:]
		if size == 0 {
			return content, nil
		}
		if size > int64(len(body))-2 {
			return nil, fmt.Errorf("chunk size is %d but only %d bytes remain", size, len(body))
		}
		content = append(content, body[:size]...)
		body = body[size+2:]
	}
}

func (b *Bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if code := b.checkAuthorization(r); code != "" {
		// HEAD responses convey failure through status because they have no body.
		b.writeError(w, http.StatusForbidden, code)
		return
	}
	name, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if name != b.Name {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if key == "" {
		switch {
		case r.Method == http.MethodHead:
		case r.Method == http.MethodGet && r.URL.Query().Has("uploads"):
			b.listUploads(w, r.URL.Query())
		case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
			b.Lock()
			onList := b.OnList
			b.OnList = nil
			failContinuation := b.FailContinuation
			b.Unlock()
			if onList != nil {
				onList()
			}
			if failContinuation && r.URL.Query().Get("continuation-token") != "" {
				b.writeError(w, http.StatusInternalServerError, "InternalError")
				return
			}
			prefix := r.URL.Query().Get("prefix")
			b.Lock()
			ignorePrefix := b.IgnorePrefix
			b.Unlock()
			if ignorePrefix {
				prefix = ""
			}
			// Honor delimiters so tests distinguish recursive and single-level lists.
			limit, _ := strconv.Atoi(r.URL.Query().Get("max-keys"))
			after := r.URL.Query().Get("start-after")
			if continuation := r.URL.Query().Get("continuation-token"); continuation != "" {
				after = continuation
			}
			b.listObjects(w, prefix, r.URL.Query().Get("delimiter"), after, limit, failContinuation)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
		return
	}

	b.Lock()
	defer b.Unlock()
	if b.ErrorCode != "" {
		b.writeBadRequest(w, b.ErrorCode)
		return
	}
	if r.URL.Query().Has("uploads") || r.URL.Query().Has("uploadId") {
		b.multipart(w, r, key)
		return
	}
	switch r.Method {
	case http.MethodPut:
		// CopyObject sends the source key in a header and no body.
		if source := r.Header.Get("X-Amz-Copy-Source"); source != "" {
			b.copyObject(w, key, source)
			return
		}
		content, err := io.ReadAll(r.Body)
		if err == nil && r.Header.Get("X-Amz-Content-Sha256") == chunked {
			content, err = unchunked(content)
		}
		if err != nil {
			// Incomplete uploads must not publish a partial object.
			b.writeBadRequest(w, "IncompleteBody")
			return
		}
		b.objects[key] = object{bytes: content, modified: time.Now().UTC()}
		w.Header().Set("ETag", `"0f1e2d"`)
	case http.MethodHead, http.MethodGet:
		stored, found := b.objects[key]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"0f1e2d"`)
		w.Header().Set("Last-Modified", stored.modified.Format(http.TimeFormat))
		size := int64(len(stored.bytes))
		if b.ContentLength != 0 {
			size = b.ContentLength
		}
		w.Header().Set("Content-Length", fmt.Sprint(size))
		if r.Method != http.MethodGet {
			return
		}
		if value := r.Header.Get("Range"); value != "" {
			bounds := strings.Split(strings.TrimPrefix(value, "bytes="), "-")
			start, err := strconv.ParseInt(bounds[0], 10, 64)
			end := int64(len(stored.bytes)) - 1
			if len(bounds) == 2 && bounds[1] != "" {
				end, _ = strconv.ParseInt(bounds[1], 10, 64)
			}
			if err != nil || start >= int64(len(stored.bytes)) {
				w.Header().Del("Content-Length")
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				fmt.Fprint(w, "<Error><Code>InvalidRange</Code></Error>")
				return
			}
			end = min(end, int64(len(stored.bytes))-1)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(stored.bytes)))
			w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(stored.bytes[start : end+1])
			return
		}
		if !b.ResetRead {
			w.Write(stored.bytes)
			return
		}
		w.Write(stored.bytes[:len(stored.bytes)/2])
		if connection, _, err := w.(http.Hijacker).Hijack(); err == nil {
			if tcpConnection, isTCP := connection.(*net.TCPConn); isTCP {
				tcpConnection.SetLinger(0)
			}
			connection.Close()
		}
	case http.MethodDelete:
		if key == b.Undeletable {
			b.writeError(w, http.StatusForbidden, "AccessDenied")
			return
		}
		delete(b.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// copyObject models a whole-object server-side copy (the x-amz-copy-source
// PUT that CopyObject, and ComposeObject's single-source fallback, send).
// ServeHTTP holds the lock throughout this operation.
func (b *Bucket) copyObject(w http.ResponseWriter, destinationKey, source string) {
	decoded, err := url.QueryUnescape(strings.TrimPrefix(source, "/"))
	if err != nil {
		b.writeBadRequest(w, "InvalidArgument")
		return
	}
	_, sourceKey, ok := strings.Cut(decoded, "/")
	if !ok {
		b.writeBadRequest(w, "InvalidArgument")
		return
	}
	stored, found := b.objects[sourceKey]
	if !found {
		b.writeError(w, http.StatusNotFound, "NoSuchKey")
		return
	}
	b.objects[destinationKey] = object{bytes: append([]byte(nil), stored.bytes...), modified: time.Now().UTC()}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, `<CopyObjectResult><ETag>"0f1e2d"</ETag><LastModified>%s</LastModified></CopyObjectResult>`,
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
}

// multipart models publication only after completion. Parts stay private until
// then; failed or aborted uploads cannot replace an existing object.
// ServeHTTP holds the lock throughout this operation.
func (b *Bucket) multipart(w http.ResponseWriter, r *http.Request, key string) {
	if r.Method == http.MethodPost && r.URL.Query().Has("uploads") {
		b.nextUpload++
		id := strconv.Itoa(b.nextUpload)
		if b.uploads == nil {
			b.uploads = make(map[string]*multipartUpload)
		}
		b.uploads[id] = &multipartUpload{key: key, parts: make(map[int][]byte)}
		xml.NewEncoder(w).Encode(struct {
			XMLName     xml.Name `xml:"InitiateMultipartUploadResult"`
			Bucket, Key string
			UploadID    string `xml:"UploadId"`
		}{Bucket: b.Name, Key: key, UploadID: id})
		return
	}
	id := r.URL.Query().Get("uploadId")
	upload := b.uploads[id]
	if upload == nil || upload.key != key {
		b.writeError(w, http.StatusNotFound, "NoSuchUpload")
		return
	}
	switch r.Method {
	case http.MethodPut:
		number, err := strconv.Atoi(r.URL.Query().Get("partNumber"))
		if err != nil || number < 1 {
			b.writeBadRequest(w, "InvalidArgument")
			return
		}
		content, err := io.ReadAll(r.Body)
		if err == nil && strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), chunked) {
			content, err = unchunked(content)
		}
		if err != nil {
			b.writeBadRequest(w, "IncompleteBody")
			return
		}
		upload.parts[number] = content
		b.uploadedParts++
		w.Header().Set("ETag", fmt.Sprintf(`"part-%d"`, number))
	case http.MethodPost:
		var completion struct {
			Parts []struct {
				PartNumber int
				ETag       string
			} `xml:"Part"`
		}
		if err := xml.NewDecoder(r.Body).Decode(&completion); err != nil || len(completion.Parts) == 0 {
			b.writeBadRequest(w, "MalformedXML")
			return
		}
		var content []byte
		for index, part := range completion.Parts {
			bytes, exists := upload.parts[part.PartNumber]
			if !exists || part.PartNumber != index+1 || strings.Trim(part.ETag, `"`) != fmt.Sprintf("part-%d", part.PartNumber) {
				b.writeBadRequest(w, "InvalidPart")
				return
			}
			if index < len(completion.Parts)-1 && len(bytes) < 5<<20 {
				b.writeBadRequest(w, "EntityTooSmall")
				return
			}
			content = append(content, bytes...)
		}
		b.objects[key] = object{bytes: content, modified: time.Now().UTC()}
		delete(b.uploads, id)
		b.completedUploads++
		xml.NewEncoder(w).Encode(struct {
			XMLName           xml.Name `xml:"CompleteMultipartUploadResult"`
			Bucket, Key, ETag string
		}{Bucket: b.Name, Key: key, ETag: `"complete"`})
	case http.MethodDelete:
		delete(b.uploads, id)
		b.abortedUploads++
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// checkAuthorization checks the access-key identity and presence of a signature, catching
// swapped credentials. It does not recompute or verify the signature itself.
func (b *Bucket) checkAuthorization(r *http.Request) string {
	b.Lock()
	allowAnonymous := b.AllowAnonymous
	b.Unlock()
	if allowAnonymous {
		return ""
	}
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		return "AccessDenied"
	}
	_, credential, _ := strings.Cut(authorization, "Credential=")
	identity, _, _ := strings.Cut(credential, "/")
	if identity != accessKey {
		return "InvalidAccessKeyId"
	}
	if !strings.Contains(r.Header.Get("Authorization"), "Signature=") {
		return "SignatureDoesNotMatch"
	}
	return ""
}

// writeBadRequest returns an S3 error with HTTP 400.
func (b *Bucket) writeBadRequest(w http.ResponseWriter, code string) {
	b.writeError(w, http.StatusBadRequest, code)
}

// writeError writes a configured S3 error response.
func (b *Bucket) writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	if b.ErrorDescription != "" {
		w.Header().Set("x-minio-error-desc", b.ErrorDescription)
	}
	w.WriteHeader(status)
	if b.StatusOnly {
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error></Error>`)
		return
	}
	if b.ErrorMessage != "" {
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Message>%s</Message></Error>`, b.ErrorMessage)
		return
	}
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code></Error>`, code)
}

// listObjects returns lexically sorted matching keys. With a delimiter, deeper keys
// are grouped into unique CommonPrefixes, as in S3 single-level listings.
func (b *Bucket) listObjects(w http.ResponseWriter, prefix, delimiter, after string, limit int, truncates bool) {
	b.Lock()
	answer := listing{Name: b.Name, Prefix: prefix, Delimiter: delimiter}
	commonPrefixes := map[string]bool{}
	for key, stored := range b.objects {
		if !strings.HasPrefix(key, prefix) || key <= after {
			continue
		}
		if delimiter != "" {
			if at := strings.Index(key[len(prefix):], delimiter); at >= 0 {
				commonPrefixes[key[:len(prefix)+at+len(delimiter)]] = true
				continue
			}
		}
		answer.Contents = append(answer.Contents, listedObject{
			Key: key, Size: len(stored.bytes), LastModified: stored.modified,
		})
	}
	b.Unlock()

	for prefix := range commonPrefixes {
		answer.CommonPrefixes = append(answer.CommonPrefixes, listedPrefix{Prefix: prefix})
	}
	slices.SortFunc(answer.CommonPrefixes, func(a, b listedPrefix) int { return cmp.Compare(a.Prefix, b.Prefix) })
	slices.SortFunc(answer.Contents, func(a, b listedObject) int { return cmp.Compare(a.Key, b.Key) })
	if limit > 0 && len(answer.Contents) > limit {
		answer.Contents = answer.Contents[:limit]
		answer.IsTruncated = true
		answer.NextContinuationToken = answer.Contents[len(answer.Contents)-1].Key
	}
	if truncates && len(answer.Contents) > 1 {
		answer.Contents = answer.Contents[:1]
		answer.IsTruncated = true
		answer.NextContinuationToken = "the-rest"
	}
	answer.KeyCount = len(answer.Contents) + len(answer.CommonPrefixes)
	w.Header().Set("Content-Type", "application/xml")
	xml.NewEncoder(w).Encode(answer)
}

// listUploads returns the unfinished multipart uploads after a key marker,
// sorted by key. Listing never splits the uploads of one key across pages.
func (b *Bucket) listUploads(w http.ResponseWriter, query url.Values) {
	type upload struct{ Key, UploadId string }
	var answer struct {
		XMLName       xml.Name `xml:"ListMultipartUploadsResult"`
		IsTruncated   bool
		NextKeyMarker string `xml:",omitempty"`
		Upload        []upload
	}
	b.Lock()
	for id, pending := range b.uploads {
		if strings.HasPrefix(pending.key, query.Get("prefix")) && pending.key > query.Get("key-marker") {
			answer.Upload = append(answer.Upload, upload{pending.key, id})
		}
	}
	b.Unlock()
	slices.SortFunc(answer.Upload, func(a, b upload) int {
		return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.UploadId, b.UploadId))
	})
	if limit, _ := strconv.Atoi(query.Get("max-uploads")); limit > 0 && len(answer.Upload) > limit {
		end := limit
		for end < len(answer.Upload) && answer.Upload[end].Key == answer.Upload[limit-1].Key {
			end++
		}
		answer.IsTruncated = end < len(answer.Upload)
		answer.Upload = answer.Upload[:end]
		answer.NextKeyMarker = answer.Upload[end-1].Key
	}
	w.Header().Set("Content-Type", "application/xml")
	xml.NewEncoder(w).Encode(answer)
}

// listing is the S3 list response format.
type listing struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Name                  string
	Prefix                string
	Delimiter             string
	KeyCount              int
	MaxKeys               int
	IsTruncated           bool
	NextContinuationToken string `xml:",omitempty"`
	Contents              []listedObject
	CommonPrefixes        []listedPrefix
}

// listedPrefix groups descendant keys in a delimited listing.
type listedPrefix struct {
	XMLName xml.Name `xml:"CommonPrefixes"`
	Prefix  string
}

// listedObject contains object metadata in an S3 list response.
type listedObject struct {
	XMLName      xml.Name `xml:"Contents"`
	Key          string
	LastModified time.Time
	ETag         string
	Size         int
}
