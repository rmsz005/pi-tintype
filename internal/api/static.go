package api

import (
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// staticFiles serves the dashboard's files. Each is gzipped once at startup
// (the Pi's uplink is the bottleneck, not its CPU) and revalidated with an
// ETag, so a reload costs one tiny 304 per file.
type staticFiles struct {
	byPath map[string]*staticFile // "/" and "/app.css", ...
}

type staticFile struct {
	body, gz    []byte
	etag, ctype string
}

func loadStatic(files fs.FS) (*staticFiles, error) {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	s := &staticFiles{byPath: map[string]*staticFile{}}
	err := fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".go") {
			return err
		}
		body, err := fs.ReadFile(files, p)
		if err != nil {
			return err
		}
		sum := sha1.Sum(body)
		ctype := mime.TypeByExtension(path.Ext(p))
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		f := &staticFile{body: body, gz: gzIfSmaller(body), etag: `"` + hex.EncodeToString(sum[:8]) + `"`, ctype: ctype}
		if p == "index.html" {
			s.byPath["/"] = f
		} else {
			s.byPath["/"+p] = f
		}
		return nil
	})
	return s, err
}

// appScreens are the dashboard's own addresses (web/js/url.js): /live,
// /photos/2026-10-03, /photo/<name>, /play/<range>, /settings/camera...
// They all get the page, which shows the screen.
var appScreens = map[string]bool{"live": true, "photos": true, "photo": true, "timelapse": true, "settings": true, "play": true}

func isAppScreen(p string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	return appScreens[first]
}

func (s *staticFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f, ok := s.byPath[r.URL.Path]
	if !ok && isAppScreen(r.URL.Path) {
		f, ok = s.byPath["/"]
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", f.etag)
	if r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if f.gz != nil && acceptsGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(f.gz)
		return
	}
	w.Write(f.body)
}

// gzIfSmaller is the gzipped body, or nil when gzip doesn't pay (fonts and
// other already-compressed files): no point keeping both in memory.
func gzIfSmaller(body []byte) []byte {
	z := gz(body)
	if len(z) > len(body)*9/10 {
		return nil
	}
	return z
}
