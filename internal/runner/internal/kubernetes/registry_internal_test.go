package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	k8stesting "k8s.io/client-go/testing"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

func TestPullSecret_RemovesLastCredential(t *testing.T) {
	client := fake.NewClientset()
	secrets := client.CoreV1().Secrets("default")
	credentials := []contract.Registry{{Host: "registry.example", Username: "builder", Password: "token"}}
	name, err := ensurePullSecret(t.Context(), secrets, runtimeRetryBudget, "project", credentials)
	if err != nil {
		t.Fatal(err)
	}
	if name == "" {
		t.Fatal("configured credential has no pull secret")
	}
	ref, err := ensurePullSecret(t.Context(), secrets, runtimeRetryBudget, "project", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "" {
		t.Fatalf("anonymous job references secret %s", ref)
	}
	secret, err := secrets.Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Auths map[string]json.RawMessage `json:"auths"`
	}
	if err := json.Unmarshal(secret.Data[corev1.DockerConfigJsonKey], &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Auths) != 0 {
		t.Fatal("removed credentials remain in the pull secret")
	}
}

func TestPullSecret_AnonymousWithoutSecretPermission(t *testing.T) {
	client := fake.NewClientset()
	client.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "ordos-registry-project", nil)
	})
	ref, err := ensurePullSecret(t.Context(), client.CoreV1().Secrets("default"), runtimeRetryBudget, "project", nil)
	if err != nil || ref != "" {
		t.Fatalf("anonymous pull: reference=%q error=%v", ref, err)
	}
}

func TestPullSecret_RefusesForeignSecret(t *testing.T) {
	credentials := []contract.Registry{{Host: "registry.example", Username: "builder", Password: "token"}}
	for _, owner := range []string{"", "other"} {
		for _, tc := range []struct {
			name           string
			stored, wanted []contract.Registry
			race           bool
		}{
			{name: "reuse", stored: credentials, wanted: credentials},
			{name: "replace", wanted: credentials},
			{name: "clear", stored: credentials},
			{name: "create race", wanted: credentials, race: true},
		} {
			t.Run(fmt.Sprintf("owner=%s/%s", owner, tc.name), func(t *testing.T) {
				data, err := contract.DockerConfig(tc.stored)
				if err != nil {
					t.Fatal(err)
				}
				foreign := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: pullSecretName("mine"), Namespace: "default", Labels: map[string]string{projectLabel: owner}},
					Type:       corev1.SecretTypeDockerConfigJson,
					Data:       map[string][]byte{corev1.DockerConfigJsonKey: data},
				}
				client := fake.NewClientset(foreign)
				if tc.race {
					first := true
					client.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
						if first {
							first = false
							return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, foreign.Name)
						}
						return false, nil, nil
					})
				}
				ref, err := ensurePullSecret(t.Context(), client.CoreV1().Secrets("default"), runtimeRetryBudget, "mine", tc.wanted)
				if err == nil || ref != "" || !strings.Contains(err.Error(), "not owned") {
					t.Fatalf("foreign secret accepted: reference=%q error=%v", ref, err)
				}
				for _, action := range client.Actions() {
					if action.GetVerb() == "update" || action.GetVerb() == "delete" {
						t.Fatalf("foreign secret mutated: %s", action.GetVerb())
					}
				}
			})
		}
	}
}

// enforceResourceVersions makes the fake API server refuse an update whose
// resource version is stale, as a real one does.
func enforceResourceVersions(client *fake.Clientset) {
	gvr := corev1.SchemeGroupVersion.WithResource("secrets")
	client.PrependReactor("update", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		incoming := action.(k8stesting.UpdateAction).GetObject().(*corev1.Secret).DeepCopy()
		stored, err := client.Tracker().Get(gvr, action.GetNamespace(), incoming.Name)
		if err != nil {
			return true, nil, err
		}
		current := stored.(*corev1.Secret)
		if incoming.ResourceVersion != "" && incoming.ResourceVersion != current.ResourceVersion {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, incoming.Name, errors.New("stale resource version"))
		}
		version, _ := strconv.Atoi(current.ResourceVersion)
		incoming.ResourceVersion = strconv.Itoa(version + 1)
		incoming.Namespace = action.GetNamespace()
		return true, incoming, client.Tracker().Update(gvr, incoming, action.GetNamespace())
	})
}

// readTogether holds the first two Gets until both have read, so both callers
// inspect the same version before either writes.
type readTogether struct {
	corev1client.SecretInterface
	reads   *atomic.Int64
	arrived *sync.WaitGroup
}

func (r readTogether) Get(ctx context.Context, name string, options metav1.GetOptions) (*corev1.Secret, error) {
	secret, err := r.SecretInterface.Get(ctx, name, options)
	if r.reads.Add(1) <= 2 {
		r.arrived.Done()
	}
	r.arrived.Wait()
	return secret, err
}

func TestPullSecret_ConcurrentLaunchesAfterRotation(t *testing.T) {
	old, err := contract.DockerConfig([]contract.Registry{{Host: "registry.example", Username: "builder", Password: "old"}})
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: pullSecretName("mine"), Namespace: "default", ResourceVersion: "1", Labels: map[string]string{projectLabel: "mine"}},
		Type:       corev1.SecretTypeDockerConfigJson,
		Data:       map[string][]byte{corev1.DockerConfigJsonKey: old},
	})
	enforceResourceVersions(client)
	rotated := []contract.Registry{{Host: "registry.example", Username: "builder", Password: "new"}}
	var arrived sync.WaitGroup
	arrived.Add(2)
	secrets := readTogether{SecretInterface: client.CoreV1().Secrets("default"), reads: new(atomic.Int64), arrived: &arrived}
	var launches sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		launches.Go(func() {
			_, errs[i] = ensurePullSecret(t.Context(), secrets, runtimeRetryBudget, "mine", rotated)
		})
	}
	launches.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("launch %d: %v", i, err)
		}
	}
	stored, err := client.CoreV1().Secrets("default").Get(t.Context(), pullSecretName("mine"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want, err := contract.DockerConfig(rotated)
	if err != nil {
		t.Fatal(err)
	}
	if string(stored.Data[corev1.DockerConfigJsonKey]) != string(want) {
		t.Fatal("the pull secret does not hold the rotated credential")
	}
}

func TestPullSecret_ReinspectsOwnershipAfterConflict(t *testing.T) {
	gvr := corev1.SchemeGroupVersion.WithResource("secrets")
	client := fake.NewClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: pullSecretName("mine"), Namespace: "default", ResourceVersion: "42", Labels: map[string]string{projectLabel: "mine"}},
		Type:       corev1.SecretTypeDockerConfigJson,
		Data:       map[string][]byte{corev1.DockerConfigJsonKey: []byte(`{"auths":{}}`)},
	})
	updates := 0
	client.PrependReactor("update", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		updates++
		got := action.(k8stesting.UpdateAction).GetObject().(*corev1.Secret)
		if got.ResourceVersion != "42" {
			t.Errorf("update resource version = %q, want inspected version 42", got.ResourceVersion)
		}
		// Another project replaced the secret after it was inspected.
		foreign := got.DeepCopy()
		foreign.Namespace = "default"
		foreign.ResourceVersion = "43"
		foreign.Labels = map[string]string{projectLabel: "other"}
		if err := client.Tracker().Update(gvr, foreign, "default"); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, got.Name, errors.New("changed concurrently"))
	})
	_, err := ensurePullSecret(t.Context(), client.CoreV1().Secrets("default"), runtimeRetryBudget, "mine", []contract.Registry{{Host: "registry.example", Username: "builder", Password: "token"}})
	if updates != 1 || err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("replacement after inspection: updates=%d error=%v", updates, err)
	}
}
