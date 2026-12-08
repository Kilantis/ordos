package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

func TestPodFor_EscapesLiteralDollars(t *testing.T) {
	job := testJob()
	job.Environment = map[string]string{"A": "expanded", "TOKEN": "$(A):$$:$HOME:$"}
	job.Entrypoint = []string{"sh", "-c", `printf '%s' '$(A):$$'; echo "$HOME"`}
	wantCommand := []string{"sh", "-c", `printf '%s' '$$(A):$$$$'; echo "$$HOME"`}
	pod := podFor(job, testNamespace, testProjectID, "")
	container := pod.Spec.Containers[0]
	// Kubernetes reduces each $$ once before passing the value to the process.
	// Literal references must survive even when A is defined earlier in Env.
	wantEnv := []corev1.EnvVar{{Name: "A", Value: "expanded"}, {Name: "TOKEN", Value: "$$(A):$$$$:$$HOME:$$"}}
	if !slices.Equal(container.Env, wantEnv) || !slices.Equal(container.Command, wantCommand) {
		t.Fatalf("pod changed literal values: environment=%v command=%q", container.Env, container.Command)
	}
	if job.Environment["TOKEN"] != "$(A):$$:$HOME:$" || job.Entrypoint[2] != `printf '%s' '$(A):$$'; echo "$HOME"` {
		t.Fatal("pod construction mutated the caller's job")
	}
}

func TestHasStarted_RequiresOriginalPod(t *testing.T) {
	expected := aPod()
	expected.UID = "original"
	for _, tc := range []struct {
		name string
		uid  types.UID
		err  error
		want bool
	}{
		{name: "original running", uid: "original", want: true},
		{name: "replacement running", uid: "replacement"},
		{name: "removed", err: apierrors.NewNotFound(corev1.Resource("pods"), expected.Name)},
		{name: "inspection failed", err: errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := runs(expected.DeepCopy())
			current.UID = tc.uid
			started, err := hasStarted(t.Context(), podGetterStub{pod: current, err: tc.err}, noRetryBudget, expected)
			wantError := tc.err != nil && !apierrors.IsNotFound(tc.err)
			if started != tc.want || (err != nil) != wantError {
				t.Fatalf("started=%t error=%v, want started=%t error=%t", started, err, tc.want, wantError)
			}
		})
	}
}

func TestPodDeletion_BindsOriginalUIDAndIgnoresReplacement(t *testing.T) {
	for _, operation := range []string{"stop", "startup cleanup"} {
		t.Run(operation, func(t *testing.T) {
			original := withOwnership(runs(aPod()))
			original.UID = "original"
			replacement := original.DeepCopy()
			replacement.UID = "replacement"
			replacement.Labels[projectLabel] = "other"
			deleted := false
			encode := func(pod *corev1.Pod) []byte {
				body, err := json.Marshal(pod)
				if err != nil {
					t.Fatal(err)
				}
				return body
			}
			before, after := encode(original), encode(replacement)
			cluster := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.Method == http.MethodDelete {
					var options metav1.DeleteOptions
					body, err := io.ReadAll(request.Body)
					if err != nil {
						return nil, err
					}
					if err := runtime.DecodeInto(scheme.Codecs.UniversalDeserializer(), body, &options); err != nil {
						return nil, err
					}
					if options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != original.UID {
						t.Error("deletion can remove a replacement: original UID precondition missing")
					}
					deleted = true
					return jsonResponse(http.StatusOK, before)(request), nil
				}
				if deleted {
					return jsonResponse(http.StatusOK, after)(request), nil
				}
				return jsonResponse(http.StatusOK, before)(request), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			var err error
			if operation == "stop" {
				err = cluster.Stop(ctx, contract.Handle(original.Namespace+"/"+original.Name), time.Second)
			} else {
				err = deletePod(ctx, cluster.config.client.CoreV1().Pods(original.Namespace), noRetryBudget, original)
			}
			if err != nil || !deleted {
				t.Fatalf("deletion=%t error=%v; replacement must not delay original removal", deleted, err)
			}
		})
	}
}

func TestPodDeletion_ReplacedBeforeDeletionCountsAsGone(t *testing.T) {
	for _, operation := range []string{"stop", "startup cleanup"} {
		t.Run(operation, func(t *testing.T) {
			original := withOwnership(runs(aPod()))
			original.UID = "original"
			replacement := original.DeepCopy()
			replacement.UID = "replacement"
			before, err := json.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			after, err := json.Marshal(replacement)
			if err != nil {
				t.Fatal(err)
			}
			// The API server refuses a UID precondition that no longer matches.
			refusal, err := json.Marshal(&metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Code:     http.StatusConflict,
				Reason:   metav1.StatusReasonConflict,
				Message:  "Precondition failed: UID in precondition: original, UID in object meta: replacement",
			})
			if err != nil {
				t.Fatal(err)
			}
			deletes := 0
			cluster := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.Method == http.MethodDelete {
					deletes++
					return jsonResponse(http.StatusConflict, refusal)(request), nil
				}
				if deletes > 0 {
					return jsonResponse(http.StatusOK, after)(request), nil
				}
				return jsonResponse(http.StatusOK, before)(request), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if operation == "stop" {
				err = cluster.Stop(ctx, contract.Handle(original.Namespace+"/"+original.Name), time.Second)
			} else {
				err = deletePod(ctx, cluster.config.client.CoreV1().Pods(original.Namespace), noRetryBudget, original)
			}
			if err != nil || deletes != 1 {
				t.Fatalf("deletes=%d error=%v; a failed UID precondition means the inspected pod is gone", deletes, err)
			}
		})
	}
}

func TestStart_ExistingFailedPodDoesNotWaitForAnotherEvent(t *testing.T) {
	pod := failed(aPod(), "Evicted", "node pressure")
	runner := runnerWithTransport(t, existingPodTransport(t, pod, func(request *http.Request) *http.Response {
		t.Error("already failed pod opened a startup watch")
		return idleWatchResponse(request)
	}))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	handle, err := runner.Start(ctx, testJob())
	if handle != "" || err == nil || !strings.Contains(err.Error(), "Evicted") || errors.Is(err, context.DeadlineExceeded) || contract.FailureOf(err) != contract.StartError {
		t.Fatalf("failed pod recovery: handle=%q error=%v", handle, err)
	}
}

// A conflict can leave the original pod present; it is not proof of replacement.
func TestPodDeletion_ConflictWithOriginalPodIsRetried(t *testing.T) {
	original := aPod()
	original.UID = "original"
	pods := &conflictingPodDeletion{podGetterStub: podGetterStub{pod: original}}
	if err := requestDeletion(t.Context(), pods, runtimeRetryBudget, original, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if pods.deletes != 2 {
		t.Fatalf("delete calls = %d, want a retry after conflict with the original pod", pods.deletes)
	}
}

type conflictingPodDeletion struct {
	podGetterStub
	deletes int
}

func (s *conflictingPodDeletion) Delete(context.Context, string, metav1.DeleteOptions) error {
	s.deletes++
	if s.deletes == 1 {
		return apierrors.NewConflict(corev1.Resource("pods"), s.pod.Name, errors.New("concurrent update"))
	}
	return nil
}
