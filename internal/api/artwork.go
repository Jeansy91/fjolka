package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// artFail maps errors of the artwork service to HTTP answers.
func (s *Server) artFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, artwork.ErrNoAlbum):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, artwork.ErrNoCandidate):
		writeError(w, http.StatusNotFound, "cover candidate not found; reload the list")
	case errors.Is(err, artwork.ErrNoLocal):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, artwork.ErrRunning), errors.Is(err, artwork.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, artwork.ErrNoCache), errors.Is(err, artwork.ErrNotImage):
		s.log.Warn("artwork failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "the cover could not be stored")
	default:
		if r.Context().Err() != nil {
			return // client went away
		}
		// Network trouble with MusicBrainz, the Cover Art Archive or fanart.tv.
		s.log.Warn("artwork lookup failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "online cover lookup failed")
	}
}

type candidateJSON struct {
	artwork.Candidate
	// Preview is a small image of the candidate, served by this server.
	Preview string `json:"previewUrl"`
}

// coverCandidates lists the covers an album could have, fetched live.
func (s *Server) coverCandidates(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	l, err := s.art.Candidates(r.Context(), id)
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	out := struct {
		Mode       string          `json:"mode"`
		Online     bool            `json:"online"`
		Fanart     bool            `json:"fanart"`
		Candidates []candidateJSON `json:"candidates"`
	}{Mode: l.Mode, Online: l.Online, Fanart: l.Fanart, Candidates: make([]candidateJSON, 0, len(l.Candidates))}
	base := "/api/albums/" + strconv.FormatInt(id, 10) + "/cover/candidates/"
	for _, c := range l.Candidates {
		out.Candidates = append(out.Candidates, candidateJSON{Candidate: c, Preview: base + c.ID + "/preview"})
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
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid request body")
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
	rev, has, err := s.art.State(r.Context(), id)
	if err != nil {
		s.artFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"coverRev": rev, "hasCover": has})
}

type artworkSettings struct {
	// Preference is "local", "fill" or "clean".
	Preference artwork.Preference `json:"preference"`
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
	writeJSON(w, r, artworkSettings{Preference: p, Fanart: s.art.FanartEnabled(), Online: s.art.Online()})
}

func (s *Server) artworkSettings(w http.ResponseWriter, r *http.Request) {
	if s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.currentArtworkSettings(w, r)
}

// setArtworkSettings changes the cover preference. Automatic decisions are
// redone in the background; covers picked by hand stay.
func (s *Server) setArtworkSettings(w http.ResponseWriter, r *http.Request) {
	if s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Preference string `json:"preference"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	p, err := artwork.ParsePreference(body.Preference)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.art.SetPreference(r.Context(), s.baseCtx, p); err != nil {
		s.fail(w, r, err)
		return
	}
	s.currentArtworkSettings(w, r)
}

// runArtwork starts the artwork job now.
func (s *Server) runArtwork(w http.ResponseWriter, r *http.Request) {
	if s.art == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.art.Start(s.baseCtx); err != nil {
		s.artFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
