package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/transcode"
)

var audioTypes = map[string]string{
	".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mp4": "audio/mp4",
	".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".wav": "audio/wav", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".wv": "audio/x-wavpack",
	".ape": "audio/x-ape", ".wma": "audio/x-ms-wma", ".mpc": "audio/x-musepack", ".dsf": "audio/x-dsf",
}

// stream serves a track. Without a format parameter it sends the original
// file; http.ServeContent handles Range, If-Range and conditional requests,
// so browsers can seek. With ?format=opus|aac|mp3 (plus optional bitrate in
// kbit/s and start in seconds) the file is transcoded with ffmpeg.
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
	path, ok = s.libraryPath(path)
	if !ok {
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	f, err := os.Open(path) //nolint:gosec // confined to the music folder by libraryPath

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
	if name := r.URL.Query().Get("format"); name != "" && name != "raw" {
		s.transcode(w, r, path, fi, name)
		return
	}
	if ct, ok := audioTypes[strings.ToLower(filepath.Ext(path))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func (s *Server) transcode(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, name string) {
	f, ok := transcode.Lookup(name)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown format")
		return
	}
	if !s.tc.Available() {
		writeError(w, http.StatusServiceUnavailable, "transcoding unavailable")
		return
	}
	q := r.URL.Query()
	kbps, _ := strconv.Atoi(q.Get("bitrate"))
	start, err := strconv.ParseFloat(q.Get("start"), 64)
	if err != nil || start < 0 || start > 86400 {
		start = 0
	}
	err = s.tc.Serve(w, r, transcode.Request{
		Source: path, ModTime: fi.ModTime(), Size: fi.Size(),
		Format: f, Bitrate: transcode.NormalizeBitrate(f, kbps), Start: start,
	})
	switch {
	case errors.Is(err, transcode.ErrNoOutput):
		w.Header().Del("X-Transcode")
		writeError(w, http.StatusUnprocessableEntity, "cannot transcode this file")
	case err != nil && r.Context().Err() == nil:
		s.log.Warn("transcode", "path", path, "err", err)
	}
}

var imageTypes = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp"}

// cover serves the album's cover: a downloaded image if one was chosen,
// else a folder image or the art embedded in an audio file.
// With ?size=64|128|256|512 it sends a square WebP thumbnail instead. A
// "v" parameter (the cover revision) only busts caches.
func (s *Server) cover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	p, fi, downloaded, err := s.albumCoverSource(r.Context(), id)
	if errors.Is(err, errNoCover) {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.serveImage(w, r, p, fi, downloaded && r.URL.Query().Get("v") != "")
}

var errNoCover = errors.New("cover missing")

// albumCoverSource finds the cover image of an album: a downloaded or
// retouched cover if there is one, else the one in the music folder.
// downloaded is true for the former, whose file name changes with its content.
// errNoCover means the album has no usable cover file.
func (s *Server) albumCoverSource(ctx context.Context, id int64) (path string, fi os.FileInfo, downloaded bool, err error) {
	c, err := s.lib.AlbumCover(ctx, id)
	if err != nil {
		return "", nil, false, err
	}
	p := s.art.File(c.Art)
	if p == "" {
		p = s.retouch.File(c.Art) // retouched covers live in the same directory
	}
	if p != "" {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, fi, true, nil
		}
	}
	local, ok := s.libraryPath(c.Local)
	if !ok || c.Local == "" {
		return "", nil, false, errNoCover
	}
	fi, ok = s.localFile(local)
	if !ok {
		return "", nil, false, errNoCover
	}
	return local, fi, false, nil
}

// localFile stats a file inside the music folder (already confined by
// libraryPath). Only regular files qualify. A symlink is followed only if its
// final target is still inside the music folder, so a planted
// "cover.jpg -> /etc/passwd" is never served.
func (s *Server) localFile(p string) (os.FileInfo, bool) {
	li, err := os.Lstat(p) //nolint:gosec // confined to the music folder by libraryPath
	if err != nil {
		return nil, false
	}
	if li.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, false
		}
		base, err := filepath.EvalSymlinks(s.musicDir)
		if err != nil {
			return nil, false
		}
		if rel, err := filepath.Rel(base, target); err != nil || !filepath.IsLocal(rel) {
			return nil, false
		}
	}
	fi, err := os.Stat(p) //nolint:gosec // see above
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	return fi, true
}

// artistImage serves the artist's photo, or a thumbnail of it with ?size=. A
// "v" parameter (the image revision) only busts caches.
func (s *Server) artistImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	name, err := s.lib.ArtistImage(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := s.info.File(name)
	fi, err := os.Stat(p)
	if p == "" || err != nil || !fi.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "image missing")
		return
	}
	s.serveImage(w, r, p, fi, r.URL.Query().Get("v") != "")
}

// serveLocalCover serves a cover from the music folder.
func (s *Server) serveLocalCover(w http.ResponseWriter, r *http.Request, local string) {
	path, ok := s.libraryPath(local)
	if !ok || local == "" {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	fi, ok := s.localFile(path)
	if !ok {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	s.serveImage(w, r, path, fi, false)
}

// serveImage sends the image at path, or a thumbnail of it. immutable
// tells browsers the URL never changes its content (downloaded covers are
// named after their content and the URL carries the revision).
func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, immutable bool) {
	px, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if px != 0 && !imaging.ValidSize(px) {
		writeError(w, http.StatusBadRequest, "size must be one of 64, 128, 256, 512")
		return
	}
	s.serveImageSized(w, r, path, fi, immutable, px)
}

// serveImageSized is serveImage with the size (0 = original) already checked.
func (s *Server) serveImageSized(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, immutable bool, px int) {
	// Thumbnails are made (or found in the cache) before the ETag check,
	// because the ETag says which of the two variants is sent.
	scaled := ""
	if px != 0 && s.img.Available() {
		if p, err := s.img.Scaled(r.Context(), imaging.Source{Path: path, ModTime: fi.ModTime(), Size: fi.Size()}, px); err == nil {
			scaled = p
		}
	}
	if immutable {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	etag := strconv.FormatInt(fi.ModTime().UnixMicro(), 36) + "-" + strconv.FormatInt(fi.Size(), 36)
	if scaled != "" {
		etag += "-" + strconv.Itoa(px)
	}
	etag = `"` + etag + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if scaled != "" {
		if f, err := os.Open(scaled); err == nil { //nolint:gosec // path built by imaging inside its cache dir
			defer f.Close()
			w.Header().Set("Content-Type", "image/webp")
			http.ServeContent(w, r, "", fi.ModTime(), f)
			return
		}
	}
	ext := strings.ToLower(filepath.Ext(path))
	if _, ok := imageTypes[ext]; ok {
		f, err := os.Open(path) //nolint:gosec // library path or the artwork cache
		if err != nil {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		defer f.Close()
		// The extension is only a hint: sniff the content and send what it
		// really is, and only if it is a jpeg, png or webp.
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		ct, ok := imaging.SniffType(head[:n])
		if !ok {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		w.Header().Set("Content-Type", ct)
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	img, err := taglib.ReadImage(path)
	if err != nil || len(img) == 0 {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	// Only real images are sent; embedded pictures are untrusted data.
	ct := http.DetectContentType(img)
	if !safeImageType(ct) {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(img)
}

// safeImageType is true for the image types browsers and apps get to see.
func safeImageType(ct string) bool {
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}
