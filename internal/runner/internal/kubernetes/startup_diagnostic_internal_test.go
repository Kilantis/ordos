package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestStart_CancellationPreservesObservedImageFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watchReached := false
	pod := waiting(aPod(), jobContainer, "ImagePullBackOff")
	runner := runnerWithTransport(t, existingPodTransport(t, pod, func(request *http.Request) *http.Response {
		watchReached = true
		cancel()
		return idleWatchResponse(request)
	}))
	_, err := runner.Start(ctx, testJob())
	if !watchReached || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "ImagePullBackOff") {
		t.Fatalf("startup cancellation = %v, watch reached %t; want original image diagnostic and cancellation", err, watchReached)
	}
}

func TestListContainers_ProvidesCurrentStartupDiagnostic(t *testing.T) {
	cluster := newTestCluster(t)
	pod := waiting(named("build"), jobContainer, "ImagePullBackOff")
	cluster.createPod(t, pod)
	containers, err := cluster.ListContainers(t.Context())
	if err != nil || len(containers) != 1 || !strings.Contains(containers[0].Diagnostic, "ImagePullBackOff") {
		t.Fatalf("startup state = %+v, %v", containers, err)
	}
	cluster.moves(t, runs(pod))
	containers, err = cluster.ListContainers(t.Context())
	if err != nil || len(containers) != 1 || containers[0].Diagnostic != "" {
		t.Fatalf("running container retained outdated image diagnostic = %+v, %v", containers, err)
	}
}
