package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// SetWebFS attaches the embedded built frontend. Unknown, non-API routes fall
// back to index.html so client-side routing works.
func (s *Server) SetWebFS(webFS fs.FS) {
	s.web = &webAssets{fs: webFS, files: map[string]*webAsset{}}
}

// webAssets serves the frontend build. Files are read, hashed and compressed
// once, on first request: they are part of the binary and never change while
// it runs.
type webAssets struct {
	fs    fs.FS
	mu    sync.Mutex
	files map[string]*webAsset
}

type webAsset struct {
	plain, gzipped []byte // gzipped is nil when compressing isn't worthwhile
	etag           string
}

// compressible lists the text formats in a build; images and fonts are
// already compressed.
var compressible = map[string]bool{".js": true, ".css": true, ".html": true, ".svg": true, ".json": true, ".webmanifest": true, ".txt": true, ".map": true}

func (a *webAssets) get(name string) (*webAsset, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f, ok := a.files[name]; ok {
		return f, true
	}
	data, err := fs.ReadFile(a.fs, name) // fails for a directory, too
	if err != nil {
		return nil, false // not remembered: the names are the client's to invent
	}
	sum := sha256.Sum256(data)
	f := &webAsset{plain: data, etag: hex.EncodeToString(sum[:12])}
	if compressible[path.Ext(name)] && len(data) > 1024 {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression) // the level is valid
		if _, err := zw.Write(data); err == nil && zw.Close() == nil && buf.Len() < len(data) {
			f.gzipped = buf.Bytes()
		}
	}
	a.files[name] = f
	return f, true
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if s.web == nil || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
		http.NotFound(w, r)
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	hashed := strings.HasPrefix(name, "assets/") // Vite puts a content hash in these names
	file, ok := s.web.get(name)
	if !ok {
		if hashed || name == "assets" {
			// A tab left open across an upgrade asks for scripts that no
			// longer exist. Answering with the HTML shell made that a
			// baffling syntax error instead of a failed load.
			http.NotFound(w, r)
			return
		}
		// Client-side route (e.g. /dashboard) — serve the SPA shell.
		name = "index.html"
		if file, ok = s.web.get(name); !ok {
			http.NotFound(w, r)
			return
		}
	}

	h := w.Header()
	if hashed {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		// index.html names the current scripts, so it must be revalidated
		// every time; the ETag makes that a 304.
		h.Set("Cache-Control", "no-cache")
	}
	body, etag := file.plain, file.etag
	if file.gzipped != nil {
		h.Add("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			body, etag = file.gzipped, etag+"-gz"
		}
	}
	h.Set("ETag", `"`+etag+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body)) // sets Content-Type from the name
}
