package main

import "io/fs"

// schema supplies a component's named SQL migrations.
type schema func() (string, fs.FS, error)
