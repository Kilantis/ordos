package kubernetes

import (
	"bytes"
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// pullSecretName is the secret one project maintains for its image pulls.
// Projects sharing a namespace keep separate secrets, as they do pods.
func pullSecretName(project string) string { return "ordos-registry-" + project }

// ensurePullSecret publishes the configured credentials as a dockerconfigjson
// secret and returns the reference a pod carries. It writes only when the
// content differs, so ordinary launches do not rewrite the secret.
//
// An empty configuration clears an existing secret but does not create one.
// New anonymous installations need no secret permissions.
func ensurePullSecret(ctx context.Context, secrets corev1client.SecretInterface, within time.Duration, project string, registries []contract.Registry) (string, error) {
	document, err := contract.DockerConfig(registries)
	if err != nil {
		return "", err
	}
	name := pullSecretName(project)
	wanted := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{projectLabel: project},
		},
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{corev1.DockerConfigJsonKey: document},
	}
	reference := name
	if len(registries) == 0 {
		reference = ""
	}
	// Each pass inspects the current secret and writes only that version, so a
	// concurrent replacement is inspected again rather than overwritten.
	for attempt := 1; ; attempt++ {
		existing, err := withRetries(ctx, within, func(ctx context.Context) (*corev1.Secret, error) {
			found, err := secrets.Get(ctx, name, metav1.GetOptions{})
			// Anonymous installations need no permission to read secrets.
			if apierrors.IsNotFound(err) || len(registries) == 0 && apierrors.IsForbidden(err) {
				return nil, nil
			}
			return found, err
		})
		if err != nil {
			return "", fmt.Errorf("reading the image pull secret %s: %w", name, err)
		}
		var written bool
		switch {
		case existing == nil && len(registries) == 0:
			return "", nil
		case existing == nil:
			written, err = withRetries(ctx, within, func(ctx context.Context) (bool, error) {
				_, err := secrets.Create(ctx, wanted, metav1.CreateOptions{})
				if apierrors.IsAlreadyExists(err) {
					return false, nil
				}
				return err == nil, err
			})
			if err != nil {
				return "", fmt.Errorf("creating the image pull secret %s: %w", name, err)
			}
		case existing.Labels[projectLabel] != project:
			return "", fmt.Errorf("image pull secret %s is not owned by project %s", name, project)
		case existing.Type == corev1.SecretTypeDockerConfigJson &&
			bytes.Equal(existing.Data[corev1.DockerConfigJsonKey], document):
			return reference, nil
		default:
			update := wanted.DeepCopy()
			update.ResourceVersion = existing.ResourceVersion
			written, err = withRetries(ctx, within, func(ctx context.Context) (bool, error) {
				_, err := secrets.Update(ctx, update, metav1.UpdateOptions{})
				if apierrors.IsConflict(err) {
					return false, nil
				}
				return err == nil, err
			})
			if err != nil {
				return "", fmt.Errorf("updating the image pull secret %s: %w", name, err)
			}
		}
		if written {
			return reference, nil
		}
		if attempt == maxTries {
			return "", fmt.Errorf("image pull secret %s changed during each of %d writes", name, maxTries)
		}
	}
}
