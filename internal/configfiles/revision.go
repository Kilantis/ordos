package configfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// Revision fingerprints the selected configuration, including credential update
// times because secret values are never read back. The caller must prevent
// concurrent writes while reading the revision and applying a conditional change.
func Revision(ctx context.Context, store Store, subjects []string) (string, error) {
	documents := map[string][]byte{}
	if len(subjects) > 0 {
		var err error
		documents, err = configurationDocuments(ctx, store, subjects)
		if err != nil {
			return "", err
		}
	}
	credentials := map[string]map[string]time.Time{}
	for _, kind := range []string{SecretsKind, RegistriesKind} {
		if !slices.Contains(subjects, kind) {
			continue
		}
		entries, err := listEntries(ctx, store, kind)
		if err != nil {
			return "", err
		}
		timestamps := map[string]time.Time{}
		for name, entry := range entries {
			timestamps[name] = entry.updatedAt
		}
		credentials[kind] = timestamps
	}
	encoded, err := json.Marshal(struct {
		Files       map[string][]byte
		Credentials map[string]map[string]time.Time
	}{documents, credentials})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
