package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/discovery"
)

// maxExclude caps the list of already played or queued tracks of a radio request.
const maxExclude = 500

// radioItem is a track of a radio with the reason it was picked.
type radioItem struct {
	Track  any              `json:"track"`
	Reason discovery.Reason `json:"reason"`
}

// radioRoutes registers the routes of this file.
func (s *Server) radioRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/radio", s.authed(s.radio))
	mux.HandleFunc("GET /api/radio/stations", s.authed(s.radioStations))
	mux.HandleFunc("GET /api/radio/stations/liked", s.authed(s.radioLikedStations))
}

// parseSeed reads "track:123" or "artist:45".
func parseSeed(s string) (discovery.Seed, bool) {
	kind, id, ok := strings.Cut(s, ":")
	n, err := strconv.ParseInt(id, 10, 64)
	if !ok || err != nil || n <= 0 || kind != discovery.KindTrack && kind != discovery.KindArtist {
		return discovery.Seed{}, false
	}
	return discovery.Seed{Kind: kind, ID: n}, true
}

// radio returns the next batch of a song or artist radio.
//
//	GET /api/radio?seed=track:123&range=2&exclude=1,2,3&limit=20[&after=7]
func (s *Server) radio(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	q := r.URL.Query()
	seed, ok := parseSeed(q.Get("seed"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid seed")
		return
	}
	opts := discovery.Options{Range: currentUser(r).DiscoveryRange}
	if v := q.Get("range"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > discovery.MaxRange {
			writeError(w, http.StatusBadRequest, "invalid range")
			return
		}
		opts.Range = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		opts.Limit = min(n, discovery.MaxLimit)
	}
	if v := q.Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "invalid after")
			return
		}
		opts.After = n
	}
	if v := q.Get("exclude"); v != "" {
		parts := strings.Split(v, ",")
		if len(parts) > maxExclude {
			writeError(w, http.StatusBadRequest, "too many excluded tracks")
			return
		}
		for _, p := range parts {
			n, err := strconv.ParseInt(p, 10, 64)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, "invalid exclude list")
				return
			}
			opts.Exclude = append(opts.Exclude, n)
		}
	}

	ctx := r.Context()
	user := currentUser(r).ID
	info, err := s.disc.Describe(ctx, seed)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	picks, err := s.disc.Radio(ctx, user, seed, opts)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]radioItem, len(picks))
	for i, p := range picks {
		items[i] = radioItem{Track: p.Track, Reason: p.Reason}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"seed": info, "context": seed.Context(), "items": items})
}

// radioStations lists the seeds of the radio page.
func (s *Server) radioStations(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.disc.Stations(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

// radioLikedStations pages through the liked-artist stations.
//
//	GET /api/radio/stations/liked?offset=0&limit=24
func (s *Server) radioLikedStations(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	q := r.URL.Query()
	offset, limit := 0, 24
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "invalid offset")
			return
		}
		offset = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = min(n, 60)
	}
	items, more, err := s.disc.LikedStations(r.Context(), currentUser(r).ID, offset, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": items, "more": more})
}
