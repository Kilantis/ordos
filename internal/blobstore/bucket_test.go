//go:build integration

package blobstore_test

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
	"time"
)

// bucket is an in-memory S3 test server supporting object access, prefix
// listings, and deletion without external storage credentials.
type bucket struct {
	mu sync.Mutex
	// Check the bucket and access-key identity so misconfigured clients fail.
	name, accessKey                                 string
	objects                                         map[string]object
	uploads                                         map[string]*multipartUpload
	nextUpload                                      int
	uploadedParts, completedUploads, abortedUploads int
	// allowAnonymous tests that clients reject missing
	// credentials themselves, even when the backend would accept them.
	allowAnonymous bool
	// onList runs once when listing starts, allowing cancellation during a request.
	onList func()
	// errorCode applies to every object operation, not only writes.
	errorCode string
	// errorMessage and errorDescription exercise
	// all error-text sources consumed by the client.
	errorMessage, errorDescription string
	// statusOnly emits a valid empty Error element, leaving only the HTTP status.
	// An empty body would instead make the client synthesize a code and message.
	statusOnly bool
	// resetRead closes the connection after half the advertised object bytes.
	resetRead bool
	// contentLength overrides the header to test inconsistent backend size metadata.
	contentLength int64
	// ignorePrefix exercises Files' defensive filtering.
	ignorePrefix bool
	// failContinuation returns one listing page, then fails the continuation request.
	failContinuation bool
}

// object stores the bytes for one key.
type object struct {
	bytes []byte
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
		if int64(len(body)) < size+2 {
			return nil, fmt.Errorf("chunk size is %d but only %d bytes remain", size, len(body))
		}
		content = append(content, body[:size]...)
		body = body[size+2:]
	}
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if code := b.checkAuthorization(r); code != "" {
		// HEAD responses convey failure through status because they have no body.
		b.writeError(w, http.StatusForbidden, code)
		return
	}
	name, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if name != b.name {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if key == "" {
		switch {
		case r.Method == http.MethodHead:
		case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
			b.mu.Lock()
			onList := b.onList
			b.onList = nil
			failContinuation := b.failContinuation
			b.mu.Unlock()
			if onList != nil {
				onList()
			}
			if failContinuation && r.URL.Query().Get("continuation-token") != "" {
				b.writeError(w, http.StatusInternalServerError, "InternalError")
				return
			}
			prefix := r.URL.Query().Get("prefix")
			b.mu.Lock()
			ignorePrefix := b.ignorePrefix
			b.mu.Unlock()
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

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.errorCode != "" {
		b.writeBadRequest(w, b.errorCode)
		return
	}
	if r.URL.Query().Has("uploads") || r.URL.Query().Has("uploadId") {
		b.multipart(w, r, key)
		return
	}
	switch r.Method {
	case http.MethodPut:
		// Move's ComposeObject/CopyObject send a bodyless PUT naming the source
		// object in this header; UploadPartCopy is not modeled, since only a
		// whole-object copy is exercised (compose only falls back to multipart
		// copy above 5GiB).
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
		b.objects[key] = object{bytes: content}
		w.Header().Set("ETag", `"0f1e2d"`)
	case http.MethodHead, http.MethodGet:
		stored, found := b.objects[key]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"0f1e2d"`)
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		size := int64(len(stored.bytes))
		if b.contentLength != 0 {
			size = b.contentLength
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
		if !b.resetRead {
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
		delete(b.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// copyObject models a whole-object server-side copy (the x-amz-copy-source
// PUT that CopyObject, and ComposeObject's single-source fallback, send).
// ServeHTTP holds b.mu throughout this operation.
func (b *bucket) copyObject(w http.ResponseWriter, destinationKey, source string) {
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
	b.objects[destinationKey] = object{bytes: append([]byte(nil), stored.bytes...)}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, `<CopyObjectResult><ETag>"0f1e2d"</ETag><LastModified>%s</LastModified></CopyObjectResult>`,
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
}

// multipart models publication only after completion. Parts stay private until
// then; failed or aborted uploads cannot replace an existing object.
// ServeHTTP holds b.mu throughout this operation.
func (b *bucket) multipart(w http.ResponseWriter, r *http.Request, key string) {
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
		}{Bucket: b.name, Key: key, UploadID: id})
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
		b.objects[key] = object{bytes: content}
		delete(b.uploads, id)
		b.completedUploads++
		xml.NewEncoder(w).Encode(struct {
			XMLName           xml.Name `xml:"CompleteMultipartUploadResult"`
			Bucket, Key, ETag string
		}{Bucket: b.name, Key: key, ETag: `"complete"`})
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
func (b *bucket) checkAuthorization(r *http.Request) string {
	b.mu.Lock()
	allowAnonymous := b.allowAnonymous
	b.mu.Unlock()
	if allowAnonymous {
		return ""
	}
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		return "AccessDenied"
	}
	_, credential, _ := strings.Cut(authorization, "Credential=")
	accessKey, _, _ := strings.Cut(credential, "/")
	b.mu.Lock()
	want := b.accessKey
	b.mu.Unlock()
	if accessKey != want {
		return "InvalidAccessKeyId"
	}
	if !strings.Contains(r.Header.Get("Authorization"), "Signature=") {
		return "SignatureDoesNotMatch"
	}
	return ""
}

// writeBadRequest returns an S3 error with HTTP 400.
func (b *bucket) writeBadRequest(w http.ResponseWriter, code string) {
	b.writeError(w, http.StatusBadRequest, code)
}

// writeError writes a configured S3 error response.
func (b *bucket) writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	if b.errorDescription != "" {
		w.Header().Set("x-minio-error-desc", b.errorDescription)
	}
	w.WriteHeader(status)
	if b.statusOnly {
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error></Error>`)
		return
	}
	if b.errorMessage != "" {
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Message>%s</Message></Error>`, b.errorMessage)
		return
	}
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code></Error>`, code)
}

// listObjects returns lexically sorted matching keys. With a delimiter, deeper keys
// are grouped into unique CommonPrefixes, as in S3 single-level listings.
func (b *bucket) listObjects(w http.ResponseWriter, prefix, delimiter, after string, limit int, truncates bool) {
	b.mu.Lock()
	answer := listing{Name: b.name, Prefix: prefix, Delimiter: delimiter}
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
			Key: key, Size: len(stored.bytes), LastModified: time.Now().UTC(),
		})
	}
	b.mu.Unlock()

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

// newTestBucket starts an empty bucket using this package's test credentials.
func newTestBucket(name string) (*bucket, *httptest.Server) {
	backend := &bucket{name: name, accessKey: theKey, objects: map[string]object{}}
	return backend, httptest.NewServer(backend)
}
