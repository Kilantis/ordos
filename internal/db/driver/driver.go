// Package driver registers SQLite and sqlite-vec for the server and database
// tests. Keeping registration separate lets the client and worker share
// server packages without linking the database engine.
package driver

import (
	_ "modernc.org/sqlite"     // registers the Go SQLite driver as "sqlite"
	_ "modernc.org/sqlite/vec" // adds sqlite-vec's functions to its connections
)
