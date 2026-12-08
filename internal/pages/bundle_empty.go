//go:build !ui

package pages

import "embed"

// Go-only builds work without Node or generated assets.
var built embed.FS
