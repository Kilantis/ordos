package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// maxPage mirrors the engine's unexported page limit so API errors can identify
// the request field before invoking the engine. Keep it aligned with both the
// engine and literal schema tags, which also declare the default page size of 50.
const maxPage = 200

// cursor binds a backend position to its query. Changing filters or ordering
// during pagination could otherwise skip or repeat rows silently. Position remains
// opaque to the API and is passed back to the backend unchanged.
type cursor struct {
	// Query must uniquely encode the query: distinct queries must not produce
	// the same string and accidentally accept each other's cursors.
	Query string `json:"query"`
	// Position is the backend continuation cursor.
	Position string `json:"position"`
}

// cursorEncoding avoids padding and characters requiring query-string escaping.
var cursorEncoding = base64.RawURLEncoding

// encodeCursor encodes a continuation for clients to return unchanged. Empty backend
// positions indicate the final page. This encoding is not an authentication signature.
func encodeCursor(query, position string) string {
	if position == "" {
		return ""
	}
	encoded, err := json.Marshal(cursor{Query: query, Position: position})
	if err != nil {
		// Two string fields cannot currently fail JSON encoding. If that changes,
		// omit continuation rather than return an unreadable position.
		return ""
	}
	return cursorEncoding.EncodeToString(encoded)
}

// decodeCursor decodes the backend position and checks that the query still matches.
func decodeCursor(encoded, query string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := cursorEncoding.DecodeString(encoded)
	if err != nil {
		return "", Refusef(InvalidArgument,
			"field cursor: invalid encoding %q", cutForMessage(encoded))
	}
	var decoded cursor
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", Refusef(InvalidArgument,
			"field cursor: invalid content %q", cutForMessage(encoded))
	}
	if decoded.Query != query {
		return "", Refuse(InvalidArgument, fmt.Sprintf(
			"field cursor: query mismatch; cursor belongs to %s, request uses %s",
			cutForMessage(decoded.Query), cutForMessage(query)))
	}
	return decoded.Position, nil
}
