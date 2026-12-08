package objects

import (
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// TransferGroup identifies the requests made by one recursive CLI command.
type TransferGroup struct {
	ID        string
	Operation string
	Root      string
}

func (g TransferGroup) Valid() bool {
	if g.ID == "" {
		return g.Operation == "" && g.Root == ""
	}
	if len(g.ID) != 32 || len(g.Root) > 2048 || !utf8.ValidString(g.Root) || strings.ContainsRune(g.Root, 0) {
		return false
	}
	if _, err := hex.DecodeString(g.ID); err != nil {
		return false
	}
	switch g.Operation {
	case "get", "put", "sync":
		return true
	default:
		return false
	}
}
