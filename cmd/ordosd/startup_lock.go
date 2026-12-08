package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// A kernel lock is released on crash. Keep the file: unlinking a locked inode
// would allow another process to lock a different file at the same path.
func lockStartup(database string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(database), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(database+".startup.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("another startup or recovery owns the database initialization lock: %w", err)
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}
