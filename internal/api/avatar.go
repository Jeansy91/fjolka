package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
)

// avatarRoutes registers the routes of this file.
func (s *Server) avatarRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/me/avatar", s.authed(s.setAvatar))
	mux.HandleFunc("DELETE /api/me/avatar", s.authed(s.removeAvatar))
}

// setAvatar stores the image in the request body as the person's picture.
func (s *Server) setAvatar(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, auth.MaxAvatarBytes))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		s.avatarError(w, r, auth.ErrAvatarTooBig)
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read the upload")
		return
	}
	u, err := s.auth.SetAvatar(r.Context(), currentUser(r).ID, data)
	if err != nil {
		s.avatarError(w, r, err)
		return
	}
	writeJSON(w, r, u)
}

func (s *Server) removeAvatar(w http.ResponseWriter, r *http.Request) {
	u, err := s.auth.RemoveAvatar(r.Context(), currentUser(r).ID)
	if err != nil {
		s.avatarError(w, r, err)
		return
	}
	writeJSON(w, r, u)
}

// avatar serves a person's picture to anyone signed in. A "v" parameter (the
// picture revision) only busts caches.
func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	img, rev, err := s.auth.Avatar(r.Context(), id)
	if err != nil {
		s.avatarError(w, r, err)
		return
	}
	h := w.Header()
	if r.URL.Query().Get("v") != "" {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	h.Set("ETag", `"`+strconv.FormatInt(rev, 36)+`"`)
	h.Set("Content-Type", "image/jpeg")
	// ServeContent answers 304 for a matching If-None-Match.
	http.ServeContent(w, r, "", time.UnixMilli(rev), bytes.NewReader(img))
}

// avatarError maps profile picture errors to HTTP responses.
func (s *Server) avatarError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrAvatarType):
		writeError(w, http.StatusUnsupportedMediaType, err.Error())
	case errors.Is(err, auth.ErrAvatarSize):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrAvatarTooBig):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, auth.ErrAvatarMissing):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		s.authError(w, r, err)
	}
}
