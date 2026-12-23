package api

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
)

// spotifyRoutes registers the routes of this file.
func (s *Server) spotifyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spotify/connection", s.authed(s.spotifyRoute(s.spotifyConnection)))
	mux.HandleFunc("PUT /api/spotify/app", s.authed(s.spotifyRoute(s.setSpotifyApp)))
	mux.HandleFunc("POST /api/spotify/connect", s.authed(s.spotifyRoute(s.spotifyConnect)))
	mux.HandleFunc("POST /api/spotify/callback", s.authed(s.spotifyRoute(s.spotifyCallback)))
	mux.HandleFunc("GET /api/spotify/callback", s.spotifyRedirect)
	mux.HandleFunc("DELETE /api/spotify/connection", s.authed(s.spotifyRoute(s.spotifyDisconnect)))
	mux.HandleFunc("GET /api/spotify/playlists", s.authed(s.spotifyRoute(s.spotifyPlaylists)))
}

// spotifyRoute answers 404 when the server has no Spotify accounts.
func (s *Server) spotifyRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.spotify == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		next(w, r)
	}
}

// spotifyFail maps the errors of the Spotify accounts to {"error", "code"}.
//
//	spotify_no_app         409  no Client ID entered yet
//	spotify_not_connected  409  no (working) connection
//	spotify_denied         400  the person declined in Spotify
//	spotify_bad_state      400  the attempt is unknown, expired, used or someone else's
//	spotify_bad_address    400  the pasted address holds no code
//	spotify_code_rejected  400  Spotify refused the code (wrong Client ID or redirect address)
//	invalid_client_id      400  the Client ID has the wrong form
//	invalid_redirect       400  the redirect address is not allowed by Spotify
//	rate_limited           429  Spotify turns us away for the moment
//	provider_unreachable   502  Spotify doesn't answer
func (s *Server) spotifyFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, spotifyaccount.ErrNoApp):
		writeCode(w, http.StatusConflict, "spotify_no_app", "enter the Client ID of your Spotify app first")
	case errors.Is(err, spotifyaccount.ErrNotConnected):
		writeCode(w, http.StatusConflict, "spotify_not_connected", "Spotify is not connected")
	case errors.Is(err, spotifyaccount.ErrDenied):
		writeCode(w, http.StatusBadRequest, "spotify_denied", "access was denied in Spotify")
	case errors.Is(err, spotifyaccount.ErrBadState):
		writeCode(w, http.StatusBadRequest, "spotify_bad_state", "this connection attempt is unknown or has expired, start again")
	case errors.Is(err, spotifyaccount.ErrBadCallback):
		writeCode(w, http.StatusBadRequest, "spotify_bad_address", "the address holds no authorization code")
	case errors.Is(err, spotifyaccount.ErrCodeRejected):
		writeCode(w, http.StatusBadRequest, "spotify_code_rejected", "Spotify did not accept the code, check the Client ID and the redirect address")
	case errors.Is(err, spotifyaccount.ErrBadClientID):
		writeCode(w, http.StatusBadRequest, "invalid_client_id", err.Error())
	case errors.Is(err, spotifyaccount.ErrBadRedirect):
		writeCode(w, http.StatusBadRequest, "invalid_redirect", err.Error())
	case errors.Is(err, spotifyaccount.ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeCode(w, http.StatusTooManyRequests, "rate_limited", "Spotify is rate limiting us, try again later")
	case errors.Is(err, spotifyaccount.ErrUnreachable), errors.Is(err, spotifyaccount.ErrNotFound):
		s.log.Warn("spotify: not reachable", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeCode(w, http.StatusBadGateway, "provider_unreachable", "Spotify could not be reached")
	default:
		s.fail(w, r, err)
	}
}

type spotifyConnection struct {
	// Configured: the person entered a Client ID.
	Configured  bool   `json:"configured"`
	ClientID    string `json:"clientId"`
	Connected   bool   `json:"connected"`
	DisplayName string `json:"displayName"`
	// RedirectURI is the address Spotify sends the person to.
	RedirectURI string `json:"redirectUri"`
	// DefaultRedirectURI is used while RedirectURI is not changed.
	DefaultRedirectURI string `json:"defaultRedirectUri"`
	// CustomRedirect is the redirect address the person set, empty for the default.
	CustomRedirect string `json:"customRedirect"`
}

func (s *Server) spotifyStatus(r *http.Request) (spotifyConnection, error) {
	u := currentUser(r)
	app, err := s.spotify.App(r.Context(), u.ID)
	if err != nil {
		return spotifyConnection{}, err
	}
	c := spotifyConnection{
		Configured: app.ClientID != "", ClientID: app.ClientID, RedirectURI: app.Redirect(),
		DefaultRedirectURI: spotifyaccount.DefaultRedirectURI, CustomRedirect: app.RedirectURI,
	}
	acct, err := s.spotify.Account(r.Context(), u.ID)
	switch {
	case err == nil:
		c.Connected, c.DisplayName = true, acct.DisplayName
	case !errors.Is(err, spotifyaccount.ErrNotConnected):
		return c, err
	}
	return c, nil
}

// spotifyConnection reports the person's Spotify app and connection.
//
//	GET /api/spotify/connection → {"configured", "clientId", "connected", "displayName", "redirectUri", "defaultRedirectUri", "customRedirect"}
func (s *Server) spotifyConnection(w http.ResponseWriter, r *http.Request) {
	c, err := s.spotifyStatus(r)
	if err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, c)
}

// setSpotifyApp stores the person's Client ID (and optional redirect address).
//
//	PUT /api/spotify/app {"clientId": "...", "redirectUri": ""} → the connection (like GET /api/spotify/connection)
func (s *Server) setSpotifyApp(w http.ResponseWriter, r *http.Request) {
	var body spotifyaccount.App
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.spotify.SetApp(r.Context(), currentUser(r).ID, body); err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	s.spotifyConnection(w, r)
}

// spotifyConnect starts the connection.
//
//	POST /api/spotify/connect → {"authorizeUrl": "https://accounts.spotify.com/authorize?...", "redirectUri": "http://127.0.0.1:8888/callback"}
func (s *Server) spotifyConnect(w http.ResponseWriter, r *http.Request) {
	authURL, redirect, err := s.spotify.Connect(r.Context(), currentUser(r).ID)
	if err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]string{"authorizeUrl": authURL, "redirectUri": redirect})
}

// spotifyCallback finishes the connection with what Spotify sent to the
// redirect address: the whole pasted address, or code and state.
//
//	POST /api/spotify/callback {"url": "http://127.0.0.1:8888/callback?code=...&state=..."} or {"code": "...", "state": "..."} → the connection
func (s *Server) spotifyCallback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL   string `json:"url"`
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.URL != "" {
		var err error
		if body.Code, body.State, err = spotifyaccount.ParseCallback(body.URL); err != nil {
			s.spotifyFail(w, r, err)
			return
		}
	}
	if _, err := s.spotify.Complete(r.Context(), currentUser(r).ID, body.Code, body.State); err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	s.spotifyConnection(w, r)
}

// spotifyRedirect finishes the connection when the redirect address points
// at Fjolka itself (https://music.example.com/api/spotify/callback). The
// session cookie says who the person is (it is sent on this top-level
// navigation), the state must belong to them. Always answers with a redirect
// to the settings page; ?spotify=connected or ?spotify=error&reason=...
//
//	GET /api/spotify/callback?code=...&state=...
func (s *Server) spotifyRedirect(w http.ResponseWriter, r *http.Request) {
	back := func(q url.Values) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/settings/spotify?"+q.Encode(), http.StatusSeeOther)
	}
	if s.spotify == nil {
		back(url.Values{"spotify": {"error"}, "reason": {"unavailable"}})
		return
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		back(url.Values{"spotify": {"error"}, "reason": {"login"}})
		return
	}
	u, _, err := s.auth.Authenticate(r.Context(), c.Value)
	if err != nil {
		back(url.Values{"spotify": {"error"}, "reason": {"login"}})
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		back(url.Values{"spotify": {"error"}, "reason": {"denied"}})
		return
	}
	if _, err := s.spotify.Complete(r.Context(), u.ID, q.Get("code"), q.Get("state")); err != nil {
		reason := "failed"
		switch {
		case errors.Is(err, spotifyaccount.ErrBadState), errors.Is(err, spotifyaccount.ErrBadCallback):
			reason = "state"
		case errors.Is(err, spotifyaccount.ErrCodeRejected):
			reason = "code"
		default:
			s.log.Warn("spotify: connecting failed", "err", logsafe.Err(err))
		}
		back(url.Values{"spotify": {"error"}, "reason": {reason}})
		return
	}
	back(url.Values{"spotify": {"connected"}})
}

// spotifyDisconnect forgets the tokens.
//
//	DELETE /api/spotify/connection → 204
func (s *Server) spotifyDisconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.spotify.Disconnect(r.Context(), currentUser(r).ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// spotifyPlaylists lists the person's playlists for the import dialog.
//
//	GET /api/spotify/playlists →
//	  {"liked": {"ref": "me:liked", "trackCount": 812, "imported": false, "playlistId": 0},
//	   "items": [{"id", "ref", "name", "imageUrl", "trackCount", "owned", "url", "imported", "playlistId"}]}
//
// owned: the person owns or collaborates on it, only those can be imported in
// full. imported: it is imported already (playlistId is the Fjolka playlist).
func (s *Server) spotifyPlaylists(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	acct, err := s.spotify.Account(r.Context(), u.ID)
	if err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	lists, err := s.spotify.Playlists(r.Context(), u.ID)
	if err != nil {
		s.spotifyFail(w, r, err)
		return
	}
	liked, lerr := s.spotify.LikedTotal(r.Context(), u.ID)
	if lerr != nil {
		if errors.Is(lerr, spotifyaccount.ErrRateLimited) {
			s.spotifyFail(w, r, lerr)
			return
		}
		// The list is of use without the count (a missing scope after an older connection).
		s.log.Warn("spotify: liked songs count", "err", logsafe.Err(lerr))
	}
	imported := map[string]playlistimport.ImportedRef{}
	if s.pimport != nil {
		if imported, err = s.pimport.ImportedRefs(r.Context(), u.ID, "spotify"); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	type item struct {
		ID         string `json:"id"`
		Ref        string `json:"ref"`
		Name       string `json:"name"`
		ImageURL   string `json:"imageUrl"`
		TrackCount int    `json:"trackCount"`
		Owned      bool   `json:"owned"`
		URL        string `json:"url"`
		Imported   bool   `json:"imported"`
		PlaylistID int64  `json:"playlistId"`
	}
	items := make([]item, 0, len(lists))
	for _, p := range lists {
		r, done := imported[p.ID]
		items = append(items, item{
			ID: p.ID, Ref: p.ID, Name: p.Name, ImageURL: p.ImageURL, TrackCount: p.TrackCount, Owned: p.Owned(acct.SpotifyUserID),
			URL: "https://open.spotify.com/playlist/" + p.ID, Imported: done, PlaylistID: r.PlaylistID,
		})
	}
	likedID, likedDone := imported[playlistimport.SpotifyLiked]
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{
		"liked": map[string]any{"ref": playlistimport.SpotifyLiked, "trackCount": liked, "imported": likedDone, "playlistId": likedID.PlaylistID, "importId": likedID.ImportID},
		"items": items,
	})
}
