package store

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// Lowercase ASCII avoids both SQL injection and case-insensitive SQLite names
// that would collide despite having distinct migration namespaces.
func checkPrefix(prefix string) error {
	for i, c := range prefix {
		if c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return fmt.Errorf("execution store prefix must contain lowercase ASCII letters, underscores and non-leading digits")
	}
	return nil
}

// schemaFS substitutes only the explicit prefix marker in embedded SQL.
type schemaFS struct {
	fs.FS
	prefix string
}

func (s schemaFS) Open(name string) (fs.File, error) {
	file, err := s.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.IsDir() {
		return file, nil
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	rendered := []byte(strings.ReplaceAll(string(content), "{{prefix}}", s.prefix))
	return &schemaFile{Reader: bytes.NewReader(rendered), info: schemaInfo{FileInfo: info, size: int64(len(rendered))}}, nil
}

type schemaFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f *schemaFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *schemaFile) Close() error               { return nil }

type schemaInfo struct {
	fs.FileInfo
	size int64
}

func (i schemaInfo) Size() int64 { return i.size }
