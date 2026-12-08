package disk

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Called only during Open, after obtaining the exclusive index lock and before
// accepting writes. No other process can still own these temporary files.
func (s *Store) removeTemporaryFiles() error {
	folder, err := os.Open(s.objects)
	if err != nil {
		return err
	}
	defer folder.Close()
	for {
		entries, err := folder.ReadDir(100)
		for _, entry := range entries {
			name := entry.Name()
			if entry.Type().IsRegular() && temporaryName(name) {
				if err := os.Remove(filepath.Join(s.objects, name)); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func temporaryName(name string) bool {
	if strings.HasPrefix(name, ".upload-") {
		return true
	}
	// Older writers used os.CreateTemp with an empty pattern (decimal uint32).
	if len(name) == 0 || len(name) > 10 {
		return false
	}
	for _, char := range name {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}
