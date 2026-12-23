// Package subsonic serves the Subsonic REST API (version 1.16.1) with
// OpenSubsonic extensions, so that apps like Symfonium, DSub or Feishin can
// browse and play the library.
//
// Endpoints are small functions registered by name (see register); the
// dispatcher handles the response format, authentication and errors, so a
// new endpoint only needs a handler and a line in a register function.
//
// Accounts never log in with their password here. Each app gets its own
// app password (see auth.AppPasswords), which clients send as plain
// password, as token (md5 of secret and salt) or as OpenSubsonic API key.
package subsonic

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/playlists"
	"github.com/jeansy91/fjolka/internal/transcode"
)

// Media is what the HTTP layer provides for files and images, so that the
// Subsonic endpoints serve exactly what the web app serves (including
// downloaded and retouched covers, thumbnails and the music folder checks).
type Media interface {
	// LibraryPath maps a path from the database to a file inside the music
	// folder; false if it lies outside.
	LibraryPath(p string) (string, bool)
	// ServeAlbumCover sends the cover of an album, scaled to px (0 = original).
	// It returns false, without writing anything, if the album has no cover.
	ServeAlbumCover(w http.ResponseWriter, r *http.Request, albumID int64, px int) bool
	// ServeArtistImage is the same for the photo of an artist.
	ServeArtistImage(w http.ResponseWriter, r *http.Request, artistID int64, px int) bool
}

// Deps are the services the Subsonic API needs.
type Deps struct {
	Pool    *pgxpool.Pool
	Library *library.Library
	Auth    *auth.AppPasswords
	// Transcoder is optional; without it streams are always the originals.
	Transcoder *transcode.Service
	Media      Media
	// Lyrics is optional; without it there are no lyrics.
	Lyrics *lyrics.Service
	// Mixer is optional; without it mixes are not offered as playlists.
	Mixer Mixer
	// Radio is optional; without it getSimilarSongs answers with no songs.
	Radio Radio
	// Version is the server version reported to clients.
	Version string
	// ClientIP returns the address failed logins are counted against.
	ClientIP func(*http.Request) string
	Log      *slog.Logger
}

// Server answers /rest/{method} and /rest/{method}.view.
type Server struct {
	db       *pgxpool.Pool
	lib      *library.Library
	apps     *auth.AppPasswords
	tc       *transcode.Service
	media    Media
	mixer    Mixer
	radio    Radio
	lyrics   *lyrics.Service
	version  string
	clientIP func(*http.Request) string
	log      *slog.Logger

	// playlists writes playlists; the reads of this API are its own.
	playlists *playlists.Store

	methods map[string]method

	// now is the clock (tests replace it).
	now func() time.Time
	// playing is who listens to what right now; scrobbleMu keeps the
	// duplicate check of scrobble and the insert together.
	playing    nowPlaying
	scrobbleMu sync.Mutex
}

// call is one request in progress.
type call struct {
	s    *Server
	w    http.ResponseWriter
	r    *http.Request
	p    params
	user auth.User
	// resp is the envelope; handlers fill in their payload.
	resp *Response
	// wrote is set by handlers that write the body themselves (media).
	wrote bool
}

func (c *call) ctx() context.Context { return c.r.Context() }

// handler runs one API method. It returns an *Error for failures.
type handler func(c *call) error

type method struct {
	run handler
	// media methods send files; not-found answers get HTTP status 404, so
	// image loaders and players treat them as failures.
	media bool
	// public methods need no credentials (getOpenSubsonicExtensions, which
	// clients call before logging in to see which logins are possible).
	public bool
}

func New(d Deps) *Server {
	s := &Server{
		db: d.Pool, lib: d.Library, apps: d.Auth, tc: d.Transcoder, media: d.Media, mixer: d.Mixer, radio: d.Radio, lyrics: d.Lyrics, version: d.Version,
		clientIP: d.ClientIP, log: d.Log, methods: map[string]method{}, now: time.Now,
		playlists: playlists.New(d.Pool, d.Library),
	}
	if s.clientIP == nil {
		s.clientIP = func(r *http.Request) string { return r.RemoteAddr }
	}
	s.registerSystem()
	s.registerBrowse()
	s.registerLists()
	s.registerMedia()
	s.registerSearch()
	s.registerAnnotation()
	s.registerScrobble()
	s.registerPlaylists()
	s.registerPlayQueue()
	s.registerLyrics()
	s.registerBookmarks()
	s.registerSimilar()
	s.registerUnsupported()
	return s
}

// register adds an API method. Names are case-sensitive, as in the original.
func (s *Server) register(name string, h handler) { s.methods[name] = method{run: h} }

// registerPublic adds a method that works without credentials.
func (s *Server) registerPublic(name string, h handler) {
	s.methods[name] = method{run: h, public: true}
}

// registerMediaMethod adds a method that sends a file instead of an envelope.
func (s *Server) registerMediaMethod(name string, h handler) {
	s.methods[name] = method{run: h, media: true}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Web clients on another origin need CORS. Credentials travel in the
	// parameters, never in cookies, so allowing any origin exposes nothing.
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, Content-Type, ETag")
	switch r.Method {
	case http.MethodOptions:
		h.Set("Access-Control-Allow-Methods", "GET, POST, HEAD, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Range, If-None-Match")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	name := strings.TrimPrefix(r.URL.Path, "/rest/")
	name = strings.TrimSuffix(name, ".view")
	p, err := parseParams(w, r)
	if err != nil {
		write(w, r, nil, s.fail(&Error{CodeGeneric, "Invalid request"}))
		return
	}
	m, known := s.methods[name]
	c := &call{s: s, w: w, r: r, p: p, resp: newResponse(s.version)}

	if !known || !m.public {
		if aerr := s.authenticate(c); aerr != nil {
			write(w, r, p, s.fail(aerr))
			return
		}
	}
	if !known {
		s.log.Debug("subsonic: unknown method", "method", logsafe.Clean(name), "client", logsafe.Clean(p.str("c")), "version", logsafe.Clean(p.str("v")))
		write(w, r, p, s.fail(&Error{CodeGeneric, "Unknown method: " + name}))
		return
	}
	err = m.run(c)
	if c.wrote {
		return
	}
	if err != nil {
		var apiErr *Error
		if !errors.As(err, &apiErr) {
			if r.Context().Err() == nil {
				s.log.Error("subsonic request failed", "method", logsafe.Clean(name), "err", logsafe.Err(err))
			}
			apiErr = errGeneric("Internal error")
		}
		status := http.StatusOK
		if m.media && apiErr.Code == CodeNotFound {
			status = http.StatusNotFound
		}
		writeStatus(w, r, p, s.fail(apiErr), status)
		return
	}
	write(w, r, p, c.resp)
}

func (s *Server) fail(e *Error) *Response {
	resp := newResponse(s.version)
	resp.Status = "failed"
	resp.Error = e
	return resp
}

// authenticate checks the credentials of the request and sets c.user.
func (s *Server) authenticate(c *call) *Error {
	p := c.p
	for _, name := range []string{"v", "c"} {
		if p.str(name) == "" {
			return errMissing(name)
		}
	}
	creds := auth.Credentials{
		Username: p.str("u"), Password: p.str("p"), Token: p.str("t"), Salt: p.str("s"), APIKey: p.str("apiKey"),
	}
	switch {
	case p.has("apiKey"):
		if p.has("u") || p.has("p") || p.has("t") || p.has("s") {
			return &Error{CodeConflictingAuth, "Multiple conflicting authentication mechanisms provided"}
		}
		if creds.APIKey == "" {
			return errMissing("apiKey")
		}
	case creds.Username == "":
		return errMissing("u")
	case p.has("p") && (p.has("t") || p.has("s")):
		return &Error{CodeConflictingAuth, "Multiple conflicting authentication mechanisms provided"}
	case p.has("t") || p.has("s"):
		if creds.Token == "" || creds.Salt == "" {
			return errMissing("t and s")
		}
	case p.has("p"):
		if after, ok := strings.CutPrefix(creds.Password, "enc:"); ok {
			dec, err := decodeHex(after)
			if err != nil {
				return &Error{CodeWrongCreds, "Wrong username or password"}
			}
			creds.Password = dec
		}
	default:
		return errMissing("p")
	}
	if len(creds.Username) > 128 || len(creds.Password) > 512 || len(creds.Token) > 128 || len(creds.Salt) > 256 || len(creds.APIKey) > 256 {
		return &Error{CodeWrongCreds, "Wrong username or password"}
	}
	u, err := s.apps.Authenticate(c.ctx(), creds, s.clientIP(c.r))
	switch {
	case err == nil:
		c.user = u
		return nil
	case errors.Is(err, auth.ErrInvalidAPIKey):
		return &Error{CodeInvalidAPIKey, "Invalid API key"}
	case errors.Is(err, auth.ErrInvalidCredentials):
		return &Error{CodeWrongCreds, "Wrong username or password"}
	case errors.Is(err, auth.ErrTooManyAttempts):
		c.w.Header().Set("Retry-After", "900")
		return &Error{CodeWrongCreds, "Too many failed attempts, try again later"}
	default:
		if c.ctx().Err() == nil {
			s.log.Error("subsonic authentication failed", "err", err)
		}
		return errGeneric("Internal error")
	}
}
