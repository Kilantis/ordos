package kubernetes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

// podSettings configures pod and container fields using Kubernetes field names.
type podSettings struct {
	Spec      map[string]any `yaml:"spec"`
	Container map[string]any `yaml:"container"`
}

// tagSettings declares what a job's runner tag adds to its pod.
type tagSettings struct {
	Pod podSettings `yaml:"pod"`
}

// These fields control worker startup, retries, credentials and resource
// limits. Only the runner may set them.
var (
	reservedPodFields       = []string{"restartPolicy", "containers", "initContainers", "ephemeralContainers", "automountServiceAccountToken"}
	reservedContainerFields = []string{"name", "image", "command", "args", "env", "envFrom", "resources"}
)

// overlay is a validated pod setting, kept as strategic merge patches.
type overlay struct {
	spec      []byte
	container []byte
}

// overlays holds the default overlay and one per runner tag.
type overlays struct {
	pod  overlay
	tags map[string]overlay
}

func compileOverlays(pod podSettings, tags map[string]tagSettings) (overlays, error) {
	compiled := overlays{tags: make(map[string]overlay, len(tags))}
	var err error
	if compiled.pod, err = compileOverlay("pod", pod); err != nil {
		return overlays{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if name == "" {
			return overlays{}, fmt.Errorf("field tags: a tag name must not be empty")
		}
		if compiled.tags[name], err = compileOverlay("tags."+name+".pod", tags[name].Pod); err != nil {
			return overlays{}, err
		}
	}
	return compiled, nil
}

func compileOverlay(field string, settings podSettings) (overlay, error) {
	spec, err := compilePatch(field+".spec", settings.Spec, reservedPodFields, &corev1.PodSpec{})
	if err != nil {
		return overlay{}, err
	}
	container, err := compilePatch(field+".container", settings.Container, reservedContainerFields, &corev1.Container{})
	if err != nil {
		return overlay{}, err
	}
	return overlay{spec: spec, container: container}, nil
}

// compilePatch rejects reserved fields and fields unknown to the Kubernetes
// API version the runner is built with, which would otherwise be dropped.
func compilePatch(field string, fields map[string]any, reserved []string, target any) ([]byte, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	// encoding/json matches struct fields without regard to case. Reserve
	// those spellings too, or a patch could replace runner-owned values.
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		for _, protected := range reserved {
			if strings.EqualFold(name, protected) {
				return nil, fmt.Errorf("field %s.%s: set by the runner and cannot be overridden", field, name)
			}
		}
	}
	patch, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("field %s: %w", field, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(patch))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return nil, fmt.Errorf("field %s: %w", field, err)
	}
	return patch, nil
}

// layers selects the default overlay, then each requested tag's overlay in the
// job's order. Repeated tags apply once; an unknown tag is a configuration error.
func (o overlays) layers(tags []string) ([]overlay, error) {
	layers := []overlay{o.pod}
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		if seen[tag] {
			continue
		}
		seen[tag] = true
		layer, known := o.tags[tag]
		if !known {
			return nil, fmt.Errorf("field runnerTags: tag %q is not configured for Kubernetes", tag)
		}
		layers = append(layers, layer)
	}
	return layers, nil
}

// apply merges the selected overlays into the pod the runner built.
func apply(pod *corev1.Pod, layers []overlay) error {
	for _, layer := range layers {
		if err := merge(&pod.Spec, layer.spec); err != nil {
			return fmt.Errorf("applying pod settings: %w", err)
		}
		if err := merge(&pod.Spec.Containers[0], layer.container); err != nil {
			return fmt.Errorf("applying container settings: %w", err)
		}
	}
	return nil
}

// merge applies a strategic merge patch, as kubectl apply does: objects and
// maps merge by field, lists with a merge key merge by that key.
func merge[T any](target *T, patch []byte) error {
	if len(patch) == 0 {
		return nil
	}
	original, err := json.Marshal(target)
	if err != nil {
		return err
	}
	var schema T
	merged, err := strategicpatch.StrategicMergePatch(original, patch, schema)
	if err != nil {
		return err
	}
	var result T
	if err := json.Unmarshal(merged, &result); err != nil {
		return err
	}
	*target = result
	return nil
}
