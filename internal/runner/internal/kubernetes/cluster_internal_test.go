package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Pin the response-reading limit independently of the production constant.
const expectedErrorBodyLimit = 1 << 20

func TestDial_RejectsUnknownConfigurationFields(t *testing.T) {
	for _, test := range []struct {
		name, config, field string
	}{
		{"namespace", "namesapce: jobs\n", "namesapce"},
		{"pod", "pod:\n  contianer: {}\n", "contianer"},
		{"tag", "tags:\n  cache:\n    pods: {}\n", "pods"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, _, err := dial([]byte(test.config))
			if err == nil || !strings.Contains(err.Error(), "field "+test.field+" not found") {
				t.Fatalf("unknown configuration field was not rejected before loading cluster credentials: %v", err)
			}
		})
	}
}

// Bound reads before client-go buffers the response, not merely the final error
// string. Replace oversized bodies with a valid Status so classification remains
// possible; a truncated JSON prefix would lose that information.
func TestBoundedTransport_LimitsErrorBodyReads(t *testing.T) {
	original := aStatus(t, http.StatusInternalServerError, metav1.StatusReasonInternalError,
		strings.Repeat("x", 4*expectedErrorBodyLimit))
	reader := &countingReader{reader: bytes.NewReader(original)}

	body := readBoundedResponse(t, http.StatusInternalServerError, reader)

	if reader.read > expectedErrorBodyLimit+1 {
		t.Errorf("read %d bytes from %d-byte error body, want at most %d including overflow check",
			reader.read, len(original), expectedErrorBodyLimit+1)
	}
	var status metav1.Status
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decoding replacement Status: %v", err)
	}
	if status.Code != http.StatusInternalServerError {
		t.Errorf("replacement Status code = %d, want original code %d",
			status.Code, http.StatusInternalServerError)
	}
	if !strings.Contains(status.Message, "omitted") {
		t.Errorf("replacement message does not explain omitted body: %q", status.Message)
	}
}

// countingReader measures bytes consumed from the original response body.
type countingReader struct {
	reader io.Reader
	read   int
}

func (c *countingReader) Read(into []byte) (int, error) {
	got, err := c.reader.Read(into)
	c.read += got
	return got, err
}

// Preserve complete error bodies, including reason fields used for recovery.
func TestBoundedTransport_SmallErrorBodyUnchanged(t *testing.T) {
	original := aStatus(t, http.StatusConflict, metav1.StatusReasonAlreadyExists, `pods "ordos-brest-build-44575cf5" already exists`)

	body := readBoundedResponse(t, http.StatusConflict, bytes.NewReader(original))

	if !bytes.Equal(body, original) {
		t.Errorf("error body = %q, want original %q", body, original)
	}
}

// Successful watch streams may outlive the error-body limit and must remain open.
func TestBoundedTransport_SuccessBodyNotLimited(t *testing.T) {
	original := bytes.Repeat([]byte("x"), expectedErrorBodyLimit+1)

	body := readBoundedResponse(t, http.StatusOK, bytes.NewReader(original))

	if len(body) != len(original) {
		t.Errorf("successful response length = %d, want all %d bytes", len(body), len(original))
	}
}

// Exercise the unlimited success body through Start's actual watch consumer.
func TestStart_WatchLargerThanErrorBodyLimit(t *testing.T) {
	runner := runnerWithTransport(t, largeWatchResponse(t))
	// Parsing thousands of events needs headroom under the race detector.
	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()

	handle, err := runner.Start(ctx, testJob())

	if err != nil {
		t.Fatalf("Start with watch larger than error body limit: %v", err)
	}
	if want := contract.Handle(testNamespace + "/" + podName(testProjectID, testJob().ExecutionID)); handle != want {
		t.Errorf("Start handle = %q, want %q", handle, want)
	}
}

// largeWatchResponse emits pending events beyond the error-body limit, then running.
func largeWatchResponse(t *testing.T) roundTrip {
	t.Helper()
	pendingPod := withOwnership(aPod())
	pendingPod.Name = podName(testProjectID, testJob().ExecutionID)
	pendingPod.ResourceVersion = testResourceVersion
	podJSON, err := json.Marshal(pendingPod)
	if err != nil {
		t.Fatalf("encoding create response pod: %v", err)
	}
	waiting := anEvent(t, pendingPod)
	runningPod := withOwnership(runs(aPod()))
	runningPod.Name = pendingPod.Name
	runningPod.ResourceVersion = testResourceVersion

	var stream []byte
	for len(stream) <= maxFailureBytes {
		stream = append(stream, waiting...)
	}
	stream = append(stream, anEvent(t, runningPod)...)

	// Simulate successful deletion so a failed test does not exhaust cleanup time.
	var mu sync.Mutex
	deleted := false
	gone := statusErrorResponse(http.StatusNotFound, metav1.StatusReasonNotFound, `pods "`+pendingPod.Name+`" not found`)
	return func(request *http.Request) (*http.Response, error) {
		mu.Lock()
		if request.Method == http.MethodDelete {
			deleted = true
		}
		isDeleted := deleted
		mu.Unlock()
		switch {
		case isDeleted && request.Method != http.MethodDelete:
			return gone(request)
		case request.URL.Query().Get("watch") == "true":
			return jsonResponse(http.StatusOK, stream)(request), nil
		}
		return jsonResponse(http.StatusOK, podJSON)(request), nil
	}
}

// jsonResponse creates an HTTP response with the supplied status and JSON body.
func jsonResponse(status int, body []byte) func(*http.Request) *http.Response {
	return func(request *http.Request) *http.Response {
		return &http.Response{
			Status:     http.StatusText(status),
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    request,
		}
	}
}

// anEvent creates a newline-delimited watch event. Embedded objects need TypeMeta
// so the watch decoder can identify their type independently of the endpoint.
func anEvent(t *testing.T, pod *corev1.Pod) []byte {
	t.Helper()
	pod.TypeMeta = metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}
	body, err := json.Marshal(pod)
	if err != nil {
		t.Fatalf("encoding watch event pod: %v", err)
	}
	event, err := json.Marshal(&metav1.WatchEvent{Type: "MODIFIED", Object: runtime.RawExtension{Raw: body}})
	if err != nil {
		t.Fatalf("writing a watch event: %v", err)
	}
	return append(event, '\n')
}

// aStatus encodes a Kubernetes failure response.
func aStatus(t *testing.T, code int, reason metav1.StatusReason, message string) []byte {
	t.Helper()
	body, err := json.Marshal(&metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Code:     int32(code),
		Reason:   reason,
		Message:  message,
	})
	if err != nil {
		t.Fatalf("encoding Status response: %v", err)
	}
	return body
}

// readBoundedResponse applies boundedTransport and reads the resulting body.
func readBoundedResponse(t *testing.T, status int, reader io.Reader) []byte {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, testClusterURL+"/api/v1/namespaces/"+testNamespace+"/pods", nil)
	if err != nil {
		t.Fatalf("creating pod request: %v", err)
	}
	response, err := boundedTransport{transport: roundTrip(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			Status:     http.StatusText(status),
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(reader),
			Request:    request,
		}, nil
	})}.RoundTrip(request)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("reading bounded response body: %v", err)
	}
	return body
}
