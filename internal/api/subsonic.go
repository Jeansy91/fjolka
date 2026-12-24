package api

import (
	"errors"
	"net/http"
	"os"

	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/library"
)

// subsonicMedia gives the Subsonic API the same files and images as the web
// app: covers (downloaded, retouched or from the music folder), artist photos,
// thumbnails and the music folder check.
type subsonicMedia struct{ s *Server }

func (m subsonicMedia) LibraryPath(p string) (string, bool) { return m.s.libraryPath(p) }

func (m subsonicMedia) ServeAlbumCover(w http.ResponseWriter, r *http.Request, albumID int64, px int) bool {
	f, err := m.s.albumCoverSource(r.Context(), albumID)
	if err != nil {
		if !errors.Is(err, coverfile.ErrNoCover) && !errors.Is(err, library.ErrNotFound) {
			m.s.log.Warn("subsonic cover", "album", albumID, "err", err)
		}
		return false
	}
	m.s.serveImageSized(w, r, imageSource(f), false, false, px)
	return true
}

func (m subsonicMedia) ServeArtistImage(w http.ResponseWriter, r *http.Request, artistID int64, px int) bool {
	if m.s.info == nil {
		return false
	}
	name, err := m.s.lib.ArtistImage(r.Context(), artistID)
	if err != nil {
		return false
	}
	p := m.s.info.File(name)
	fi, err := os.Stat(p)
	if p == "" || err != nil || !fi.Mode().IsRegular() {
		return false
	}
	m.s.serveImageSized(w, r, imaging.Source{Path: p, ModTime: fi.ModTime(), Size: fi.Size()}, false, false, px)
	return true
}
