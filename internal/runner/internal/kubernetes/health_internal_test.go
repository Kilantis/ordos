package kubernetes

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// Use list to check the permission required by reconciliation. Older roles may
// allow create/get/watch/delete while omitting list, which launch alone misses.
func TestCheckHealth_ChecksListPermission(t *testing.T) {
	client := fake.NewClientset()
	var verbs []string
	client.PrependReactor("*", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		verbs = append(verbs, action.GetVerb())
		return false, nil, nil
	})

	if err := newHealthCluster(client).CheckHealth(t.Context()); err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}

	const used = "list"
	if len(verbs) != 1 || verbs[0] != used {
		t.Errorf("health check used verbs %q, want [%s]", verbs, used)
	}
}

// Request at most one pod with ordos selector to avoid transferring a full
// workload listing on every health check. Inspect the serialized query parameters.
func TestCheckHealth_LimitsAndFiltersPodList(t *testing.T) {
	queries := make(chan url.Values, 1)
	cluster := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
		select {
		case queries <- request.URL.Query():
		default:
		}
		return listing()(request)
	})

	if err := cluster.CheckHealth(t.Context()); err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}

	sent := <-queries
	if got, want := sent.Get("limit"), "1"; got != want {
		t.Errorf("pod list limit = %q, want %q", got, want)
	}
	if got, want := sent.Get("labelSelector"), selector(testProjectID); got != want {
		t.Errorf("pod label selector = %q, want %q", got, want)
	}
}

// listing returns a valid empty PodList response.
func listing() roundTrip {
	return func(request *http.Request) (*http.Response, error) {
		body, err := json.Marshal(&corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}})
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    request,
		}, nil
	}
}

// Both authorization and transport failures identify cluster and namespace.
func TestCheckHealth_FailureNamesClusterAndNamespace(t *testing.T) {
	cases := []struct {
		name    string
		failure error
	}{
		{
			name:    "forbidden",
			failure: apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("no right to list pods")),
		},
		{
			name:    "connection refused",
			failure: errors.New("dial tcp 10.0.0.1:6443: connect: connection refused"),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := fake.NewClientset()
			client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, c.failure
			})

			err := newHealthCluster(client).CheckHealth(t.Context())

			if err == nil {
				t.Fatal("CheckHealth succeeded despite list failure")
			}
			for _, want := range []string{testClusterURL, testNamespace} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("health error %q does not identify %q", err, want)
				}
			}
		})
	}
}

func newHealthCluster(client *fake.Clientset) *Cluster {
	return &Cluster{
		log: slog.New(slog.DiscardHandler),
		config: clusterConfig{
			client:    client,
			namespace: testNamespace,
			project:   testProjectID,
			address:   testClusterURL,
		},
	}
}
