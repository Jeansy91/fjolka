package api

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// static serves the built web app. Unknown paths get index.html so the
// client-side router can handle them; hashed assets are cached forever.
// Files are opened through os.Root, so nothing outside webDir is reachable.
func (s *Server) static() http.Handler {
	root, err := os.OpenRoot(s.webDir)
	if err != nil {
		s.log.Warn("web app not found; only the API is served", "dir", s.webDir, "err", err)
		return http.NotFoundHandler()
	}
	fsys := root.FS()
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if fi, err := fs.Stat(fsys, name); err == nil && !fi.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, "index.html")
	})
}
