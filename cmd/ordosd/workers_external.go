package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Workers are supplied alongside ordosd in the distribution.
func loadWorkers() (*workers, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	directory := os.Getenv("ORDOS_WORKERS_DIR")
	if directory == "" {
		executable, err = filepath.EvalSymlinks(executable)
		if err != nil {
			return nil, err
		}
		directory = filepath.Join(filepath.Dir(executable), "..", "workers")
	}
	return readWorkers(directory)
}

// readWorkers loads worker binaries from dir. A missing directory is allowed:
// downloads then fail with an explicit refusal without affecting server health.
func readWorkers(dir string) (*workers, error) {
	workers := &workers{binaries: map[string][]byte{}}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return workers, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing worker binaries in %s: %w", dir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		var arch string
		if entry.IsDir() && (name == "linux-amd64" || name == "linux-arm64" || name == "darwin-arm64") {
			arch = strings.TrimPrefix(name, "linux-")
			path = filepath.Join(path, "ordosw")
		} else {
			continue
		}
		binary, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading the worker %s: %w", entry.Name(), err)
		}
		workers.binaries[arch] = binary
		workers.names = append(workers.names, arch)
	}
	sort.Strings(workers.names)
	return workers, nil
}
