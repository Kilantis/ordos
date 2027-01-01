package configfiles

import (
	"context"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

type timestampedSecrets struct {
	*memory
	updatedAt time.Time
}

func (s *timestampedSecrets) ListSecrets(ctx context.Context, query access.CredentialQuery) ([]access.SecretMetadata, error) {
	entries, err := s.memory.ListSecrets(ctx, query)
	for index := range entries {
		entries[index].UpdatedAt = s.updatedAt
	}
	return entries, err
}

func TestRevisionDetectsCredentialRotationWithoutReadingItsValue(t *testing.T) {
	m := newMemory()
	m.secrets["token"] = "private"
	secrets := &timestampedSecrets{memory: m, updatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	store := m.store()
	store.Secrets = secrets
	before, err := Revision(t.Context(), store, []string{SecretsKind})
	if err != nil {
		t.Fatal(err)
	}
	m.parameters["unrelated"] = "new"
	unchanged, err := Revision(t.Context(), store, []string{SecretsKind})
	if err != nil || before != unchanged {
		t.Fatalf("unselected subject changed revision: %v", err)
	}
	secrets.updatedAt = secrets.updatedAt.Add(time.Second)
	after, err := Revision(t.Context(), store, []string{SecretsKind})
	if err != nil || before == after {
		t.Fatalf("rotation did not change revision: %v", err)
	}
}
