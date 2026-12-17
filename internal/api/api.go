// Package api serves the JSON API, audio streams, covers and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/gzhttp"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/scanner"
)

type Server struct {
	lib     *library.Library
	scanner *scanner.Scanner
	webDir  string
	log     *slog.Logger
	// baseCtx outlives single requests; scans started over HTTP use it.
	baseCtx context.Context
}

func New(ctx context.Context, lib *library.Library, sc *scanner.Scanner, webDir string, log *slog.Logger) *Server {
	return &Server{lib: lib, scanner: sc, webDir: webDir, log: log, baseCtx: ctx}
}

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/health", s.health)
	api.HandleFunc("GET /api/stats", s.stats)
	api.HandleFunc("GET /api/artists", s.artists)
	api.HandleFunc("GET /api/artists/{id}", s.artist)
	api.HandleFunc("GET /api/albums", s.albums)
	api.HandleFunc("GET /api/albums/random", s.randomAlbums)
	api.HandleFunc("GET /api/albums/{id}", s.album)
	api.HandleFunc("GET /api/search", s.search)
	api.HandleFunc("GET /api/scan", s.scanStatus)
	api.HandleFunc("POST /api/scan", s.startScan)
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	root := http.NewServeMux()
	// Audio and images are already compressed and need range support,
	// so they bypass the gzip wrapper.
	root.HandleFunc("GET /api/tracks/{id}/stream", s.stream)
	root.HandleFunc("GET /api/albums/{id}/cover", s.cover)
	root.Handle("/api/", gzhttp.GzipHandler(api))
	if s.webDir != "" {
		root.Handle("/", gzhttp.GzipHandler(s.static()))
	}
	return s.timing(root)
}

type ctxKey struct{}

// timing records the request start so responses can report Server-Timing,
// and logs slow requests.
func (s *Server) timing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, start)))
		if d := time.Since(start); d > 250*time.Millisecond && !strings.HasSuffix(r.URL.Path, "/stream") {
			s.log.Warn("slow request", "method", r.Method, "path", r.URL.Path, "took", d.Round(time.Millisecond))
		}
	})
}

// writeJSON sends v with a weak ETag; clients revalidate and get 304 when
// nothing changed.
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encoding failed")
		return
	}
	h := fnv.New64a()
	h.Write(body)
	etag := `W/"` + strconv.FormatUint(h.Sum64(), 36) + `"`
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("ETag", etag)
	if start, ok := r.Context().Value(ctxKey{}).(time.Time); ok {
		hdr.Set("Server-Timing", "app;dur="+strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 1, 64))
	}
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, strings.TrimPrefix(etag, "W/")) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, library.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, library.ErrBadCursor), errors.Is(err, library.ErrBadRequest):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		s.log.Error("request failed", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func queryInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(key))
	return n
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]string{"status": "ok"})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.lib.Stats(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

func (s *Server) artists(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.Artists(r.Context(), r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) artist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Artist(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) albums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, err := s.lib.Albums(r.Context(), library.AlbumSort(q.Get("sort")), q.Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) randomAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.lib.RandomAlbums(r.Context(), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": albums})
}

func (s *Server) album(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Album(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	limit := queryInt(r, "limit")
	if limit == 0 {
		limit = 10
	}
	res, err := s.lib.Search(r.Context(), q, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, res)
}

func (s *Server) scanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, s.scanner.Status())
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	full := r.URL.Query().Get("full") == "true" || r.URL.Query().Get("full") == "1"
	if err := s.scanner.Start(s.baseCtx, full); err != nil {
		if errors.Is(err, scanner.ErrRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

var audioTypes = map[string]string{
	".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mp4": "audio/mp4",
	".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".wav": "audio/wav", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".wv": "audio/x-wavpack",
	".ape": "audio/x-ape", ".wma": "audio/x-ms-wma", ".mpc": "audio/x-musepack", ".dsf": "audio/x-dsf",
}

// stream serves the original file. http.ServeContent handles Range,
// If-Range and conditional requests, so browsers can seek.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	path, err := s.lib.TrackFile(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.log.Warn("cannot open track", "path", path, "err", err)
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ct, ok := audioTypes[strings.ToLower(filepath.Ext(path))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

var imageTypes = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp"}

// cover serves a folder image, or the art embedded in an audio file.
// Pre-scaled AVIF/WebP variants are planned for a later milestone.
func (s *Server) cover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	path, err := s.lib.AlbumCover(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	fi, err := os.Stat(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	etag := `"` + strconv.FormatInt(fi.ModTime().UnixMicro(), 36) + "-" + strconv.FormatInt(fi.Size(), 36) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ct, ok := imageTypes[ext]; ok {
		f, err := os.Open(path)
		if err != nil {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", ct)
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	img, err := taglib.ReadImage(path)
	if err != nil || len(img) == 0 {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(img))
	w.Write(img)
}

// static serves the built web app. Unknown paths get index.html so the
// client-side router can handle them; hashed assets are cached forever.
func (s *Server) static() http.Handler {
	fs := http.FileServer(http.Dir(s.webDir))
	index := filepath.Join(s.webDir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := filepath.Clean("/" + r.URL.Path)
		if clean != "/" {
			if fi, err := os.Stat(filepath.Join(s.webDir, clean)); err == nil && !fi.IsDir() {
				if strings.HasPrefix(clean, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fs.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, index)
	})
}
