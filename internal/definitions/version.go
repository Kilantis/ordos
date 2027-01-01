package definitions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Version records the definitions in effect after one publication. Versions are
// numbered from 1 in publication order and never change once recorded.
type Version struct {
	Number      int64
	PublishedAt time.Time
	// Author identifies the caller that published, or "migration" for the
	// version an upgrade recorded from definitions published before versions existed.
	Author string
	// Name is the short name given at publication; empty when none was given.
	Name     string
	Metadata map[string]string
	// Definitions is empty in listings.
	Definitions Definitions
}

// Publication describes the version a successful publication records.
type Publication struct {
	AssetsETag string
	Author     string
	Name       string
	Metadata   map[string]string
	At         time.Time
	// AsIs publishes a draft that started from an earlier version without
	// updating it: its contents replace the current version's.
	AsIs bool
	PublicationChecks
}

// Candidate is a set of definitions to check before a draft holds them.
type Candidate struct {
	Definitions Definitions
	// Resources are the keys of the files published with the definitions, and
	// Changed those that differ from the current version.
	Resources, Changed []string
}

// PublicationChecks are what publishing and checking a draft ask of the caller.
type PublicationChecks struct {
	Allow AllowPaths
	// Roles gives workflows and jobs the roles their definitions declare. Nil
	// leaves the bindings as they are.
	Roles SettleRoles
}

// SettleRoles receives the definitions, whose DeclaredRoles it settles, in the
// transaction that publishes or checks them. An error refuses the publication.
type SettleRoles func(ctx context.Context, tx *sql.Tx, published Definitions) error

// VersionQuery pages versions from the most recent. Cursor is the position
// returned with the previous page.
type VersionQuery struct {
	Limit  int
	Cursor string
}

type VersionPage struct {
	Items []Version
	Next  string
}

var ErrNoVersion = errors.New("definitions version does not exist")

// Metadata bounds keep a version's description small enough to list with every
// version and to show on one line.
const (
	MaxVersionMetadataEntries    = 32
	MaxVersionMetadataKeyBytes   = 64
	MaxVersionMetadataValueBytes = 512
)

// MaxVersionNameRunes keeps a version's name short enough to show beside its
// number in a selector.
const MaxVersionNameRunes = 24

// CheckVersionName accepts an empty name or up to MaxVersionNameRunes
// characters of UTF-8 text without control characters, nor leading or trailing
// spaces.
func CheckVersionName(name string) error {
	var refusal Refusal
	switch {
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		refusal.refuse("name", "UTF-8 text without control characters", quote(name))
	case utf8.RuneCountInString(name) > MaxVersionNameRunes:
		refusal.refuse("name", fmt.Sprintf("at most %d characters", MaxVersionNameRunes), fmt.Sprintf("%d characters", utf8.RuneCountInString(name)))
	case strings.TrimSpace(name) != name:
		refusal.refuse("name", "no leading or trailing spaces", quote(name))
	}
	return refusal.err()
}

// CheckVersionMetadata accepts at most MaxVersionMetadataEntries entries. A key
// has 1 to MaxVersionMetadataKeyBytes characters among a–z, 0–9, '.', '-' and
// '_', starting with a letter or digit. A value has 1 to
// MaxVersionMetadataValueBytes bytes of UTF-8 text without control characters.
func CheckVersionMetadata(metadata map[string]string) error {
	var refusal Refusal
	if len(metadata) > MaxVersionMetadataEntries {
		refusal.refuse("metadata", fmt.Sprintf("at most %d entries", MaxVersionMetadataEntries), fmt.Sprintf("%d entries", len(metadata)))
	}
	for _, key := range slices.Sorted(maps.Keys(metadata)) {
		if !versionMetadataKey(key) {
			refusal.refuse("metadata", fmt.Sprintf("keys of 1 to %d characters among a-z, 0-9, '.', '-' and '_', starting with a letter or digit", MaxVersionMetadataKeyBytes), quote(key))
			continue
		}
		value := metadata[key]
		switch {
		case value == "" || len(value) > MaxVersionMetadataValueBytes:
			refusal.refuse("metadata."+key, fmt.Sprintf("a value of 1 to %d bytes", MaxVersionMetadataValueBytes), fmt.Sprintf("%d bytes", len(value)))
		case !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl):
			refusal.refuse("metadata."+key, "UTF-8 text without control characters", quote(value))
		}
	}
	return refusal.err()
}

func versionMetadataKey(key string) bool {
	if key == "" || len(key) > MaxVersionMetadataKeyBytes {
		return false
	}
	for i := range len(key) {
		c := key[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '.' || c == '-' || c == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}
