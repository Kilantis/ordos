// Package pages serves the embedded operator interface.
package pages

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Direct Go builds serve instructions for building the operator interface.
const missing = `<!doctype html>
<meta charset="utf-8">
<title>ordos</title>
<p>This binary was built without the operator interface. Build it with
<code>./run.sh build</code>, which writes the pages into the binary.</p>
`

// Handler serves static assets and the SPA document for application routes.
func Handler() (http.Handler, error) {
	root, err := fs.Sub(built, "dist")
	if err != nil {
		return nil, err
	}
	return handler(root), nil
}

func handler(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "index.html" {
			w.Header().Set("Cache-Control", "no-store")
			document(w, r, root)
			return
		}
		if isFile(root, name) {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		document(w, r, root)
	})
}

func isFile(root fs.FS, name string) bool {
	if name == "" || name == "." {
		return false
	}
	info, err := fs.Stat(root, name)
	return err == nil && !info.IsDir()
}

// The entry document is never cached because it names the current asset hashes.
func document(w http.ResponseWriter, r *http.Request, root fs.FS) {
	page, err := fs.ReadFile(root, "index.html")
	if err != nil {
		page = []byte(missing)
	}
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
}
