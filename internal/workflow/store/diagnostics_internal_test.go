package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestReadJSON_DoesNotEchoStoredContent(t *testing.T) {
	_, err := readJSON[map[string]string](`{"payload":"private-event-value",`)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("expected JSON syntax error, got %v", err)
	}
	if strings.Contains(err.Error(), "private-event-value") {
		t.Fatalf("stored content leaked in diagnostic: %v", err)
	}
}
