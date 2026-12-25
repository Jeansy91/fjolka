package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/httppace"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// artworkRoutes registers the routes of this file.
func (s *Server) artworkRoutes(mux *http.ServeMux) {
	available := s.art != nil
	mux.HandleFunc("GET /api/albums/{id}/cover/candidates", s.admin(s.coverCandidates))
	mux.HandleFunc("PUT /api/albums/{id}/cover", s.admin(s.setCover))
	mux.HandleFunc("POST /api/albums/{id}/cover/upload", s.admin(s.uploadCover))
	mux.HandleFunc("POST /api/albums/{id}/cover/square", s.admin(s.squareCover))
	mux.HandleFunc("GET /api/settings/artwork", s.admin(optional(available, s.artworkSettings)))
	mux.HandleFunc("PUT /api/settings/artwork", s.admin(optional(available, s.setArtworkSettings)))
	mux.HandleFunc("POST /api/artwork/run", s.admin(optional(available, s.runArtwork)))
	mux.HandleFunc("POST /api/artwork/shrink", s.admin(optional(available, s.shrinkArtwork)))
}

// artFail maps errors of the artwork service to HTTP answers.
func (s *Server) artFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, artwork.ErrNoAlbum):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, artwork.ErrNoCandidate):
		writeError(w, http.StatusNotFound, "cover candidate not found; reload the list")
	case errors.Is(err, coverfile.ErrNoCover):
		writeError(w, http.StatusNotFound, "cover missing")
	case errors.Is(err, artwork.ErrChanged):
		writeCode(w, http.StatusConflict, codeCoverChanged, err.Error())
	case errors.Is(err, artwork.ErrBadCrop), errors.Is(err, artwork.ErrBadMode):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, artwork.ErrNoLocal):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, artwork.ErrRunning), errors.Is(err, artwork.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, artwork.ErrNoCache), errors.Is(err, artwork.ErrNotImage):
		s.log.Warn("artwork failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "the cover could not be stored")
	case errors.Is(err, artwork.ErrUnsupportedImage):
		writeCode(w, http.StatusUnsupportedMediaType, codeUnsupportedImage, err.Error())
	case errors.Is(err, artwork.ErrImageTooLarge):
		writeCode(w, http.StatusRequestEntityTooLarge, codeImageTooLarge, err.Error())
	case errors.Is(err, artwork.ErrBadSource):
		writeError(w, http.StatusBadRequest, "unknown cover source")
	default:
		if r.Context().Err() != nil {
			return // client went away
		}
		// Network trouble with MusicBrainz, the Cover Art Archive, Apple Music or fanart.tv.
		s.log.Warn("artwork lookup failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		status, code, msg := lookupError(err)
		var extra map[string]any
		if d := lookupDetail(err); d != "" {
			extra = map[string]any{"detail": d}
		}
		writeCodeExtra(w, status, code, msg, extra)
	}
}

// Codes of failed online lookups, read by the web app.
const (
	// codeMusicBrainzBusy: MusicBrainz stayed busy (503/429) through all retries.
	codeMusicBrainzBusy = "musicbrainz_busy"
	// codeLookupFailed: any other network trouble with a cover source.
	codeLookupFailed = "lookup_failed"
)

// lookupError maps the error of an online cover lookup to a status, code and message.
func lookupError(err error) (int, string, string) {
	if errors.Is(err, musicbrainz.ErrUnavailable) {
		return http.StatusServiceUnavailable, codeMusicBrainzBusy, "musicbrainz is busy, try again later"
	}
	return http.StatusBadGateway, codeLookupFailed, "online cover lookup failed"
}

type candidateJSON struct {
	artwork.Candidate
	// Preview is a small image of the candidate, served by this server.
	Preview string `json:"previewUrl"`
}

type failedSource struct {
	Source string `json:"source"`
	Code   string `json:"code"`
	// Detail is a short reason without URLs ("timeout", "HTTP 502"), if known.
	Detail string `json:"detail,omitempty"`
}

var statusInMessage = regexp.MustCompile(`^[a-z ]+: (\d{3}) `)

// lookupDetail gives a short, URL-free reason for a failed online lookup:
// "timeout", "HTTP 502", "connection refused", ... or "" when none fits.
func lookupDetail(err error) string {
	var se *artwork.StatusError
	var ne net.Error
	var de *net.DNSError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &se):
		return "HTTP " + strconv.Itoa(se.Code)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset"
	case errors.As(err, &de):
		return "DNS lookup failed"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection closed"
	case errors.Is(err, musicbrainz.ErrUnavailable):
		return "MusicBrainz busy"
	}
	if m := statusInMessage.FindStringSubmatch(err.Error()); m != nil {
		return "HTTP " + m[1]
	}
	if strings.Contains(err.Error(), "decode answer") {
		return "unreadable answer"
	}
	return ""
}

// coverCandidates lists the covers an album could have, fetched live.
//
//	GET /api/albums/{id}/cover/candidates[?source=upload|local|caa|apple|fanart]
//	→ {"mode", "online", "fanart", "apple", "source", "available", "reason", "candidates", "failed"}
//
// With ?source only that source is asked: "available" is false with a
// "reason" ("offline", "no_release_group", "no_key", "disabled") when it can't
// be, and a failing lookup answers with an error whose "code" is
// "musicbrainz_busy" or "lookup_failed", so the other sources are not
// affected. Without ?source all sources are asked; a failing one is listed
// in "failed" ([{"source", "code"}]) and the rest is returned.
func (s *Server) coverCandidates(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var l artwork.List
	var err error
	ctx := httppace.Interactive(r.Context())
	if src := r.URL.Query().Get("source"); src != "" {
		l, err = s.art.SourceCandidates(ctx, id, src)
	} else {
		l, err = s.art.Candidates(ctx, id)
	}
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	out := struct {
		Mode       string          `json:"mode"`
		Online     bool            `json:"online"`
		Fanart     bool            `json:"fanart"`
		Apple      bool            `json:"apple"`
		Source     string          `json:"source"`
		Available  bool            `json:"available"`
		Reason     string          `json:"reason"`
		Failed     []failedSource  `json:"failed"`
		Candidates []candidateJSON `json:"candidates"`
	}{
		Mode: l.Mode, Online: l.Online, Fanart: l.Fanart, Apple: l.Apple, Source: l.Source, Available: l.Available, Reason: l.Reason,
		Failed: []failedSource{}, Candidates: make([]candidateJSON, 0, len(l.Candidates)),
	}
	for _, f := range l.Failed {
		s.log.Warn("cover lookup failed", "source", f.Source, "err", logsafe.Err(f.Err))
		_, code, _ := lookupError(f.Err)
		out.Failed = append(out.Failed, failedSource{Source: f.Source, Code: code, Detail: lookupDetail(f.Err)})
	}
	base := "/api/albums/" + strconv.FormatInt(id, 10) + "/cover/candidates/"
	for _, c := range l.Candidates {
		preview := base + c.ID + "/preview"
		if c.ID == artwork.SourceUpload {
			preview += "?v=" + strconv.Itoa(c.Rev) // a new upload is a new picture
		}
		out.Candidates = append(out.Candidates, candidateJSON{Candidate: c, Preview: preview})
	}
	writeJSON(w, r, out)
}

// coverPreview serves the small image of a candidate. Online images are
// fetched by the server, so listeners' browsers never contact other services.
func (s *Server) coverPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	cid := r.PathValue("candidate")
	if cid == artwork.SourceUpload {
		has, err := s.art.HasUpload(r.Context(), id)
		if err != nil {
			s.artFail(w, r, err)
			return
		}
		if !has {
			s.artFail(w, r, artwork.ErrNoCandidate)
			return
		}
		q := r.URL.Query()
		q.Set("size", "256")
		r.URL.RawQuery = q.Encode()
		s.cover(w, r) // the uploaded picture is the album's cover
		return
	}
	if cid == artwork.LocalID {
		c, err := s.lib.AlbumCover(r.Context(), id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		q := r.URL.Query()
		q.Set("size", "256")
		r.URL.RawQuery = q.Encode()
		s.serveLocalCover(w, r, c.Local)
		return
	}
	b, ct, err := s.art.Preview(r.Context(), id, cid)
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}

// setCover changes an album's cover. The body is {"candidate": "<id>"} to
// pick a listed image, {"source": "local"} for the cover from the music
// folder, or {"source": "auto"} to go back to the automatic choice.
func (s *Server) setCover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Source    string `json:"source"`
		Candidate string `json:"candidate"`
	}
	if !decodeSmallOptional(w, r, &body) {
		return
	}
	var err error
	switch {
	case body.Candidate == artwork.LocalID || body.Source == "local" && body.Candidate == "":
		err = s.art.ChooseLocal(r.Context(), id)
	case body.Source == "auto" && body.Candidate == "":
		err = s.art.Auto(r.Context(), id)
	case body.Candidate != "":
		err = s.art.Choose(r.Context(), id, body.Candidate)
	default:
		writeError(w, http.StatusBadRequest, `body must have "candidate", or "source" of "local" or "auto"`)
		return
	}
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	s.writeCoverState(w, r, id)
}

// writeCoverState answers a cover change with the album's new cover revision.
func (s *Server) writeCoverState(w http.ResponseWriter, r *http.Request, id int64) {
	rev, has, err := s.art.State(r.Context(), id)
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"coverRev": rev, "hasCover": has})
}

// Codes of rejected cover uploads and changes, read by the web app.
const (
	codeUnsupportedImage = "unsupported_image"
	codeImageTooLarge    = "image_too_large"
	codeCoverChanged     = "cover_changed"
)

// uploadCover makes an uploaded picture the album's cover.
//
//	POST /api/albums/{id}/cover/upload multipart/form-data with "file" → {"coverRev", "hasCover"}
//
// JPEG, PNG and WebP up to artwork.MaxUpload bytes and 50 megapixels are
// accepted, judged by their content.
func (s *Server) uploadCover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, _, err := s.art.State(r.Context(), id); err != nil { // before reading the body
		s.artFail(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, artwork.MaxUpload+64<<10) // room for the form around it
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid upload")
		return
	}
	broken := func(err error) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.artFail(w, r, artwork.ErrImageTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid upload")
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "the part \"file\" is missing")
			return
		}
		if err != nil {
			broken(err)
			return
		}
		if part.FormName() != "file" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, artwork.MaxUpload+1))
		if err != nil {
			broken(err)
			return
		}
		if len(data) > artwork.MaxUpload {
			s.artFail(w, r, artwork.ErrImageTooLarge)
			return
		}
		if err := s.art.Upload(r.Context(), id, data); err != nil {
			s.artFail(w, r, err)
			return
		}
		s.writeCoverState(w, r, id)
		return
	}
}

// squareCover makes the album's current cover square.
//
//	POST /api/albums/{id}/cover/square {"mode", "x", "y", "size", "rev"} → {"coverRev", "hasCover"}
//
// "mode" is "crop" (keep the square of "size" pixels at "x", "y" of the
// upright picture) or "stretch" (x, y and size are ignored). "rev" is the
// cover revision the admin saw; if the cover changed since, the answer is 409
// with the code "cover_changed".
func (s *Server) squareCover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Mode string `json:"mode"`
		X    int    `json:"x"`
		Y    int    `json:"y"`
		Size int    `json:"size"`
		Rev  int    `json:"rev"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	err := s.art.Square(r.Context(), id, artwork.SquareRequest{Mode: body.Mode, X: body.X, Y: body.Y, Size: body.Size, Rev: body.Rev})
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	s.writeCoverState(w, r, id)
}

type artworkSettings struct {
	// Preference is "local", "fill" or "clean".
	Preference artwork.Preference `json:"preference"`
	// MaxSize is the longest edge in pixels downloaded covers are scaled down
	// to; 0 means no limit.
	MaxSize int `json:"maxSize"`
	// Fanart is true when a fanart.tv API key is configured.
	Fanart bool `json:"fanart"`
	// Online is false when online lookups are switched off.
	Online bool `json:"online"`
}

func (s *Server) currentArtworkSettings(w http.ResponseWriter, r *http.Request) {
	p, err := s.art.Preference(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit, err := s.art.MaxSize(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, artworkSettings{Preference: p, MaxSize: limit, Fanart: s.art.FanartEnabled(), Online: s.art.Online()})
}

func (s *Server) artworkSettings(w http.ResponseWriter, r *http.Request) {
	s.currentArtworkSettings(w, r)
}

// setArtworkSettings changes the cover preference and/or the maximum cover
// size ({"preference"?, "maxSize"?}). Automatic decisions are redone in the
// background when the preference changes; covers picked by hand stay. The
// maximum size applies to later downloads only.
func (s *Server) setArtworkSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preference *string `json:"preference"`
		MaxSize    *int    `json:"maxSize"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	if body.Preference == nil && body.MaxSize == nil {
		writeError(w, http.StatusBadRequest, `body must have "preference" or "maxSize"`)
		return
	}
	var p artwork.Preference
	if body.Preference != nil {
		var err error
		if p, err = artwork.ParsePreference(*body.Preference); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if body.MaxSize != nil && !artwork.ValidMaxSize(*body.MaxSize) {
		writeError(w, http.StatusBadRequest, "maxSize must be 0 (no limit), 500, 600, 800, 1000, 1200 or 1400")
		return
	}
	if body.MaxSize != nil {
		if err := s.art.SetMaxSize(r.Context(), *body.MaxSize); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if body.Preference != nil {
		if err := s.art.SetPreference(r.Context(), s.baseCtx, p); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.currentArtworkSettings(w, r)
}

// runArtwork starts the artwork job now.
func (s *Server) runArtwork(w http.ResponseWriter, r *http.Request) {
	if err := s.art.Start(s.baseCtx); err != nil {
		s.artFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// shrinkArtwork starts the pass that downscales stored covers to the maximum
// cover size. It answers 202, 409 while a pass runs and 400 without a limit.
func (s *Server) shrinkArtwork(w http.ResponseWriter, r *http.Request) {
	switch err := s.art.StartShrink(s.baseCtx); {
	case err == nil:
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, artwork.ErrBadMaxSize):
		writeError(w, http.StatusBadRequest, "no maximum cover size is set")
	default:
		s.artFail(w, r, err)
	}
}
