// Command ordos is the client of the standard API for people and service
// accounts.
package main

import (
	"os"

	"code.kilantis.com/ordos/internal/ordoscli"
)

// version is set by the build script; plain go builds report dev.
var version = "dev"

func main() { os.Exit(ordoscli.Main(version, os.Args[1:])) }
