package hooks

import (
	"crypto/sha256"
	"encoding/base32"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// deliveryKey identifies a delivery for idempotent admission. Retained headers
// can affect expressions, and the name distinguishes identical triggers.
// Changing selection fields, trigger name, or the subscribing workflow
// changes the key — two workflows subscribing to the same trigger must not
// collide on the same delivery. Body selection is excluded so editing the
// forwarded content does not replay an old delivery.
func deliveryKey(path string, headers map[string]string, body []byte, name string, trigger Trigger, workflowID, step string) string {
	parts := []string{path, name, trigger.When, workflowID, trigger.Identifier, step, trigger.Event}
	// Sort headers to make the hash independent of map iteration order.
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		parts = append(parts, name, headers[name])
	}
	digest := sha256.New()
	for _, part := range parts {
		// Length prefixes distinguish field sequences such as ["ab", "c"] and ["a", "bc"].
		digest.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	// Frame the body too: otherwise its bytes could be mistaken for additional
	// header pairs, producing the same hash for different requests.
	digest.Write([]byte(strconv.Itoa(len(body)) + ":"))
	digest.Write(body)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest.Sum(nil)))[:deliveryKeyLength]
}

// selectedDeliveryKey scopes the sender's key without including expression text
// or payload data. Another trigger, or another workflow subscribing to the
// same trigger, may admit the same delivery independently.
func selectedDeliveryKey(path string, name string, value, workflowID string) string {
	digest := sha256.New()
	for _, part := range []string{"selected", path, name, value, workflowID} {
		digest.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest.Sum(nil)))[:deliveryKeyLength]
}

// deliveryKeyLength retains 130 digest bits in a compact lowercase identifier.
const deliveryKeyLength = 26
