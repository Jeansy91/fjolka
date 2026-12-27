package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jeansy91/fjolka/internal/discovery"
)

// themeRoutes registers the routes of this file.
func (s *Server) themeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/themes", s.authed(s.discRoute(s.listThemes)))
	mux.HandleFunc("GET /api/themes/preview", s.authed(s.discRoute(s.previewTheme)))
	mux.HandleFunc("POST /api/themes", s.authed(s.discRoute(s.createTheme)))
	mux.HandleFunc("GET /api/themes/{id}", s.authed(s.discRoute(s.theme)))
	mux.HandleFunc("POST /api/themes/{id}/refresh", s.authed(s.discRoute(s.refreshTheme)))
	mux.HandleFunc("PATCH /api/themes/{id}", s.authed(s.discRoute(s.updateTheme)))
	mux.HandleFunc("DELETE /api/themes/{id}", s.authed(s.discRoute(s.deleteTheme)))
	mux.HandleFunc("POST /api/themes/{id}/keep", s.authed(s.discRoute(s.keepTheme)))
	mux.HandleFunc("POST /api/themes/{id}/playlist", s.authed(s.discRoute(s.playlistRoute(s.themePlaylist))))
}

// discRoute answers 404 when the server has no discovery engine.
func (s *Server) discRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.disc != nil, next)
}

// themeLang is the language of the names the server sends: the "lang" query
// parameter ("de" or "en"), else the first language of Accept-Language; German
// when it says so, English otherwise.
func themeLang(r *http.Request) string {
	l := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
	if l == "" {
		l = strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	}
	if strings.HasPrefix(l, "de") {
		return "de"
	}
	return "en"
}

// themeFail maps theme errors to HTTP responses.
func (s *Server) themeFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, discovery.ErrNoMatch):
		writeError(w, http.StatusUnprocessableEntity, "no_match")
	case errors.Is(err, discovery.ErrTooManyThemes):
		writeError(w, http.StatusConflict, "too_many_themes")
	case errors.Is(err, discovery.ErrThemeFixed):
		writeError(w, http.StatusConflict, "not_custom")
	default:
		s.fail(w, r, err)
	}
}

// listThemes returns the themes page: the ready-made playlists (made first
// when they are not from today), the person's own themes and suggestions.
//
//	GET /api/themes → {"forYou": [...], "mine": [...], "suggestions": [...]}
func (s *Server) listThemes(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	list, err := s.disc.Themes(r.Context(), u.ID, u.DiscoveryRange, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, list)
}

// previewTheme tells what a typed theme matches.
//
//	GET /api/themes/preview?q=metal → {"query", "name", "themeKey", "terms", "trackCount", "artistCount"}
func (s *Server) previewTheme(w http.ResponseWriter, r *http.Request) {
	p, err := s.disc.PreviewTheme(r.Context(), r.URL.Query().Get("q"), themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, p)
}

// createTheme makes a theme playlist from a typed theme.
//
//	POST /api/themes {"query": "metal", "name": "optional", "icon": "optional"} → 201 the theme with its tracks
//
// 422 {"error": "no_match"} when nothing in the library matches, 409
// {"error": "too_many_themes"} at 30 themes, 400 for an unknown icon.
func (s *Server) createTheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
		Name  string `json:"name"`
		Icon  string `json:"icon"`
	}
	if !decode(w, r, &body) {
		return
	}
	u := currentUser(r)
	d, err := s.disc.CreateTheme(r.Context(), u.ID, u.DiscoveryRange, body.Query, body.Name, body.Icon, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, r, d)
}

// theme returns one theme with its tracks and reasons, made anew first when it
// is not from today. Themes of other people are not found.
//
//	GET /api/themes/{id}
func (s *Server) theme(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	u := currentUser(r)
	d, err := s.disc.ThemeDetail(r.Context(), u.ID, id, u.DiscoveryRange, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, d)
}

// refreshTheme makes a theme anew now.
//
//	POST /api/themes/{id}/refresh
func (s *Server) refreshTheme(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	u := currentUser(r)
	d, err := s.disc.RefreshTheme(r.Context(), u.ID, id, u.DiscoveryRange, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, d)
}

// updateTheme renames a custom theme and changes its icon; an icon "" goes
// back to the fitting one. At least one of the two is required.
//
//	PATCH /api/themes/{id} {"name": "optional", "icon": "optional"} → the theme
func (s *Server) updateTheme(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Name *string `json:"name"`
		Icon *string `json:"icon"`
	}
	if !decode(w, r, &body) {
		return
	}
	t, err := s.disc.UpdateTheme(r.Context(), currentUser(r).ID, id, discovery.ThemeChange{Name: body.Name, Icon: body.Icon}, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, t)
}

// deleteTheme removes a custom theme.
//
//	DELETE /api/themes/{id} → 204
func (s *Server) deleteTheme(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.disc.DeleteTheme(r.Context(), currentUser(r).ID, id); err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// keepTheme turns a ready-made playlist into a theme of the person's own.
//
//	POST /api/themes/{id}/keep → the new theme
func (s *Server) keepTheme(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := s.disc.KeepTheme(r.Context(), currentUser(r).ID, id, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, t)
}

// themePlaylist saves the tracks a theme has now as a normal playlist.
//
//	POST /api/themes/{id}/playlist {"name": "optional"} → 201 {"playlistId": 7}
func (s *Server) themePlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if r.ContentLength != 0 {
		if !decodeOptional(w, r, &body) {
			return
		}
	}
	u := currentUser(r)
	name, ids, err := s.disc.ThemeSnapshot(r.Context(), u.ID, id, themeLang(r))
	if err != nil {
		s.themeFail(w, r, err)
		return
	}
	if n := strings.TrimSpace(body.Name); n != "" {
		name = n
	}
	pid, err := s.playlists.Create(r.Context(), u.ID, name, ids)
	if err != nil {
		s.playlistFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, r, map[string]int64{"playlistId": pid})
}
