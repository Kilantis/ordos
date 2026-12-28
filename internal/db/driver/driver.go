// Package driver registers the database engine built into the server, with
// sqlite-vec's functions. The server and the tests that open a database import
// it for this effect; the client and the worker, which share packages with the
// server, do without its size.
package driver

import (
	_ "modernc.org/sqlite"     // registers the Go SQLite driver as "sqlite"
	_ "modernc.org/sqlite/vec" // adds sqlite-vec's functions to its connections
)
