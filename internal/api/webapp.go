package api

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
)

// The Android app keeps a copy of the web app for offline use and asks here
// which files there are (docs/android.md, "Offline"). It fetches them from
// their normal paths, except index.html: the file server redirects
// /index.html to /, so the app has to fetch "/" for it.

type webFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type webManifest struct {
	// Version changes exactly when a path or content changes.
	Version string    `json:"version"`
	Files   []webFile `json:"files"`
}

// webManifestCache keeps the manifest for as long as names, sizes and
// modification times stay the same, so a new build is noticed.
type webManifestCache struct {
	mu       sync.Mutex
	stamp    string
	manifest webManifest
}

func (s *Server) webAppRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/web", s.authed(s.webAppManifest))
}

func (s *Server) webAppManifest(w http.ResponseWriter, r *http.Request) {
	m, err := s.web.load(s.webDir)
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, r, m)
}

// load returns the manifest of the web app in dir, or fs.ErrNotExist when
// there is none. Dot files and anything but regular files are left out.
func (c *webManifestCache) load(dir string) (webManifest, error) {
	var none webManifest
	if dir == "" {
		return none, fs.ErrNotExist
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return none, err
	}
	defer root.Close()
	fsys := root.FS()

	c.mu.Lock()
	defer c.mu.Unlock()

	var files []webFile
	var stamps []string
	hasIndex := false
	err = fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		hasIndex = hasIndex || name == "index.html"
		files = append(files, webFile{Path: name})
		stamps = append(stamps, fmt.Sprintf("%q %d %d", name, fi.Size(), fi.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		return none, err
	}
	if !hasIndex {
		return none, fs.ErrNotExist
	}
	// The walk order is stable, so equal folders give equal stamps.
	stamp := strings.Join(stamps, "\n")
	if stamp == c.stamp {
		return c.manifest, nil
	}

	// By full path, which differs from the walk order ("a.js" before "a/b").
	slices.SortFunc(files, func(a, b webFile) int { return cmp.Compare(a.Path, b.Path) })
	version := sha256.New()
	for i := range files {
		f := &files[i]
		if f.Size, f.SHA256, err = hashFile(fsys, f.Path); err != nil {
			return none, err
		}
		fmt.Fprintf(version, "%s\x00%s\n", f.Path, f.SHA256)
	}
	c.stamp = stamp
	c.manifest = webManifest{Version: hex.EncodeToString(version.Sum(nil)), Files: files}
	return c.manifest, nil
}

// hashFile returns the size and SHA-256 of the bytes read from the file.
func hashFile(fsys fs.FS, name string) (int64, string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}
