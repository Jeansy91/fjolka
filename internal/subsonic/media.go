package subsonic

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/transcode"
)

func (s *Server) registerMedia() {
	s.registerMediaMethod("stream", s.stream)
	s.registerMediaMethod("download", s.download)
	s.registerMediaMethod("getCoverArt", s.getCoverArt)
	s.registerMediaMethod("getAvatar", s.getAvatar)
}

// getAvatar serves the profile picture of the person named by username.
// Everybody who is signed in may see every picture.
func (s *Server) getAvatar(c *call) error {
	name := strings.TrimSpace(c.p.str("username"))
	if name == "" {
		return errMissing("username")
	}
	var avatar []byte
	var rev int64
	err := s.db.QueryRow(c.ctx(), `SELECT avatar, avatar_rev FROM users WHERE username_key = $1`, strings.ToLower(name)).Scan(&avatar, &rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("User")
	}
	if err != nil {
		return err
	}
	if len(avatar) == 0 {
		return errNotFound("Avatar")
	}
	c.wrote = true
	h := c.w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+strconv.FormatInt(rev, 36)+`"`)
	http.ServeContent(c.w, c.r, "", time.UnixMilli(rev), bytes.NewReader(avatar))
	return nil
}

// openTrack finds the file of the song in the id parameter.
func (s *Server) openTrack(c *call) (f *os.File, fi os.FileInfo, format string, kbps int, err error) {
	id, err := idParam(c, prefixTrack)
	if err != nil {
		return nil, nil, "", 0, err
	}
	var p string
	var b *int
	err = s.db.QueryRow(c.ctx(), `SELECT path, format, bitrate FROM tracks WHERE id = $1`, id).Scan(&p, &format, &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, "", 0, errNotFound("Song")
	}
	if err != nil {
		return nil, nil, "", 0, err
	}
	p, ok := s.media.LibraryPath(p)
	if !ok {
		return nil, nil, "", 0, errNotFound("File")
	}
	f, err = os.Open(p) //nolint:gosec // confined to the music folder by LibraryPath
	if err != nil {
		s.log.Warn("cannot open track", "path", p, "err", err)
		return nil, nil, "", 0, errNotFound("File")
	}
	fi, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, "", 0, err
	}
	return f, fi, format, deref(b), nil
}

// download sends the original file.
func (s *Server) download(c *call) error {
	f, fi, _, _, err := s.openTrack(c)
	if err != nil {
		return err
	}
	defer f.Close()
	c.wrote = true
	sendOriginal(c.w, c.r, f, fi, true)
	return nil
}

func sendOriginal(w http.ResponseWriter, r *http.Request, f *os.File, fi os.FileInfo, attachment bool) {
	e := ext(f.Name())
	if ct, ok := audioTypes[e]; ok {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if attachment {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(f.Name())}))
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// streamTarget says how a stream is delivered.
type streamTarget struct {
	// Transcode is false for the original file.
	Transcode bool
	Format    transcode.Format
	Bitrate   int
}

// transcodeFormats maps the formats clients may ask for to the ones ffmpeg
// produces here.
var transcodeFormats = map[string]string{
	"mp3": "mp3", "opus": "opus", "ogg": "opus", "oga": "opus", "aac": "aac", "m4a": "aac", "mp4": "aac",
}

// planStream decides between the original and a transcode, following the
// Subsonic rules: format=raw is always the original; a format means
// "convert to this" unless the file already has it at or below maxBitRate;
// without a format, the original is sent unless maxBitRate (kbit/s, 0 = no
// limit) is below its bitrate, in which case it becomes MP3, the format every
// client can play. A time offset can only be applied by transcoding.
func planStream(format string, maxBitRate int, srcFormat string, srcBitrate int, offset float64) streamTarget {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "raw" {
		return streamTarget{}
	}
	maxBitRate = max(maxBitRate, 0)
	name, asked := transcodeFormats[format]
	if !asked {
		// No format, or one that can't be produced (flac, wav, ...).
		name = "mp3"
		if offset <= 0 && (maxBitRate == 0 || (srcBitrate > 0 && srcBitrate <= maxBitRate)) {
			return streamTarget{}
		}
	} else if offset <= 0 && transcodeFormats[strings.ToLower(srcFormat)] == name && (maxBitRate == 0 || (srcBitrate > 0 && srcBitrate <= maxBitRate)) {
		return streamTarget{} // already in this format and small enough
	}
	f, _ := transcode.Lookup(name)
	kbps := maxBitRate
	if kbps == 0 && !asked {
		kbps = 320 // only a time offset got us here: keep the quality high
	}
	return streamTarget{Transcode: true, Format: f, Bitrate: transcode.NormalizeBitrate(f, kbps)}
}

func (s *Server) stream(c *call) error {
	f, fi, srcFormat, srcBitrate, err := s.openTrack(c)
	if err != nil {
		return err
	}
	defer f.Close()
	offset := 0.0
	if v := c.p.int("timeOffset", 0); v > 0 && v <= 86400 {
		offset = float64(v)
	}
	plan := planStream(c.p.str("format"), c.p.int("maxBitRate", 0), srcFormat, srcBitrate, offset)
	if !plan.Transcode || !s.tc.Available() {
		c.wrote = true
		sendOriginal(c.w, c.r, f, fi, false)
		return nil
	}
	// estimateContentLength is accepted but ignored: the size of a live
	// transcode is not known in advance, and a wrong length breaks players.
	c.wrote = true
	err = s.tc.Serve(c.w, c.r, transcode.Request{
		Source: f.Name(), ModTime: fi.ModTime(), Size: fi.Size(), Format: plan.Format, Bitrate: plan.Bitrate, Start: offset,
	})
	switch {
	case errors.Is(err, transcode.ErrNoOutput):
		c.wrote = false // nothing was sent yet
		c.w.Header().Del("X-Transcode")
		return errGeneric("The file cannot be converted")
	case err != nil && c.ctx().Err() == nil:
		s.log.Warn("subsonic transcode", "path", f.Name(), "err", err)
	}
	return nil
}

// snapSize maps a requested cover size in pixels to the nearest size that is
// kept pre-scaled; 0 (or none) asks for the original.
func snapSize(px int) int {
	if px <= 0 {
		return 0
	}
	best := imaging.Sizes[0]
	for _, s := range imaging.Sizes {
		if abs(s-px) < abs(best-px) {
			best = s
		}
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// getCoverArt serves the cover of an album ("al-"), of a song's album
// ("tr-") or the photo of an artist ("ar-", else a cover of one of their
// albums). The covers are the ones the web app shows.
func (s *Server) getCoverArt(c *call) error {
	raw := c.p.str("id")
	if raw == "" {
		return errMissing("id")
	}
	prefix, id, ok := parseID(raw)
	if !ok {
		return errNotFound("Cover art")
	}
	px := snapSize(c.p.int("size", 0))
	ctx := c.ctx()
	var albumID int64
	switch prefix {
	case prefixAlbum:
		albumID = id
	case prefixTrack:
		err := s.db.QueryRow(ctx, `SELECT album_id FROM tracks WHERE id = $1`, id).Scan(&albumID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("Cover art")
		}
		if err != nil {
			return err
		}
	case prefixArtist:
		if s.media.ServeArtistImage(c.w, c.r, id, px) {
			c.wrote = true
			return nil
		}
		err := s.db.QueryRow(ctx, `
			SELECT id FROM albums WHERE artist_id = main_artist($1) AND (cover_path IS NOT NULL OR art_path IS NOT NULL)
			 ORDER BY year DESC NULLS LAST, id LIMIT 1`, id).Scan(&albumID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("Cover art")
		}
		if err != nil {
			return err
		}
	default:
		return errNotFound("Cover art")
	}
	if !s.media.ServeAlbumCover(c.w, c.r, albumID, px) {
		return errNotFound("Cover art")
	}
	c.wrote = true
	return nil
}
