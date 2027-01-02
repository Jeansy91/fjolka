// Package api serves the JSON API, audio streams, covers and the web app.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicassistant"
	"github.com/jeansy91/fjolka/internal/playback"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/playlists"
	"github.com/jeansy91/fjolka/internal/retouch"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/similarity"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
	"github.com/jeansy91/fjolka/internal/subsonic"
	"github.com/jeansy91/fjolka/internal/transcode"
)

type Server struct {
	lib     *library.Library
	scanner *scanner.Scanner
	meta    *metadata.Matcher
	art     *artwork.Service
	info    *artistinfo.Service
	// files is nil without the artist files job; its endpoints answer 404.
	files   *artistfiles.Service
	sim     *similarity.Service
	disc    *discovery.Engine
	retouch *retouch.Service
	acq     *acquisition.Service
	// playlists is nil without a store; the playlist endpoints answer 404.
	playlists *playlists.Store
	// pimport is nil without the playlist import; its endpoints answer 404.
	pimport *playlistimport.Service
	// spotify is nil without Spotify accounts; its endpoints answer 404.
	spotify *spotifyaccount.Service
	// playback is nil without playback across devices; its endpoints answer 404.
	playback *playback.Service
	// covercheck is nil when there is no cover check; its endpoints answer 404.
	covercheck *covercheck.Service
	// cleanup is nil when the library cleanup is off; its endpoints answer 404.
	cleanup *cleanup.Service
	auth    *auth.Service
	tc      *transcode.Service
	img     *imaging.Service
	lyrics  *lyrics.Service
	apps    *auth.AppPasswords
	// keys signs Cast tokens; nil turns Chromecast support off (404).
	keys *auth.Keys
	// settings holds admin settings kept by this package; nil without a pool.
	settings *settings.Store
	// serverID caches the ID of this installation; see serverid.go.
	serverID atomic.Pointer[string]
	// cast plays on Chromecasts from the server; nil turns it off (404).
	cast *cast.Manager
	// ma is Music Assistant; nil without casting or app passwords (404).
	ma *musicassistant.Service
	// castURL, if set, is the address Chromecasts fetch from (FJOLKA_CAST_URL).
	castURL string
	// subsonic serves /rest; nil when there is no database pool or app passwords.
	subsonic http.Handler
	// musicDir is the absolute library root; files outside it are never served.
	musicDir string
	webDir   string
	// app offers the Android app from a folder; see androidapp.go.
	app androidApp
	// web lists the files of the web app; see webapp.go.
	web webManifestCache
	log *slog.Logger
	// baseCtx outlives single requests; scans started over HTTP use it.
	baseCtx context.Context
	// proxies says which peers may set X-Forwarded-* headers; secureCookies
	// forces the Secure flag on the session cookie.
	setupToken    *auth.SetupToken
	proxies       ProxyTrust
	secureCookies bool
	// security is nil without two-factor sign-in and passkeys.
	security *auth.Security
}

// Deps are the services the HTTP layer needs.
type Deps struct {
	Library *library.Library
	Scanner *scanner.Scanner
	// Metadata is optional; without it the metadata endpoints answer 404.
	Metadata *metadata.Matcher
	// Artwork is optional; without it only covers from the music folder are
	// served and the artwork endpoints answer 404.
	Artwork *artwork.Service
	// ArtistInfo is optional; without it artists have no photos or biographies.
	ArtistInfo *artistinfo.Service
	// ArtistFiles is optional; without it the artist files endpoints answer 404.
	ArtistFiles *artistfiles.Service
	// Similarity is optional; without it the discovery endpoints answer 404.
	Similarity *similarity.Service
	// Discovery is optional; without it the radio endpoints answer 404.
	Discovery *discovery.Engine
	Auth      *auth.Service
	// Retouch is optional; without it (or without a configured service) the
	// retouch endpoints answer 404 and the status says it is off.
	Retouch *retouch.Service
	// CoverCheck is optional; without it the cover check endpoints answer 404.
	CoverCheck *covercheck.Service
	// Cleanup is optional; without it the cleanup endpoints answer 404.
	Cleanup *cleanup.Service
	// Acquisition is optional; without it the request endpoints answer 404.
	Acquisition *acquisition.Service
	// Playlists is optional; without it the playlist endpoints answer 404.
	Playlists *playlists.Store
	// PlaylistImport is optional; without it the playlist import endpoints answer 404.
	PlaylistImport *playlistimport.Service
	// Spotify is optional; without it the Spotify endpoints answer 404.
	Spotify *spotifyaccount.Service
	// Playback is optional; without it the playback device endpoints answer 404.
	Playback *playback.Service
	// Transcoder is optional; without it only original files are served.
	Transcoder *transcode.Service
	// Images is optional; without it covers are served at full size.
	Images   *imaging.Service
	Lyrics   *lyrics.Service
	MusicDir string
	WebDir   string
	// AppDir holds the Android app (fjolka.apk and fjolka.json); empty or
	// without those files the app endpoints answer 404.
	AppDir string
	Log    *slog.Logger
	// AppPasswords and Pool enable the Subsonic API (/rest) and the app
	// password endpoints; without them both answer 404.
	AppPasswords *auth.AppPasswords
	// Keys is optional; without it the Cast endpoints answer 404.
	Keys *auth.Keys
	// Security manages two-factor sign-in and passkeys; without it (and
	// without Keys to create it with) their endpoints answer 404.
	Security *auth.Security
	Pool     *pgxpool.Pool
	// CastURL is the address Chromecasts fetch music from when the server
	// controls them; empty uses the address of the request.
	CastURL string
	// CastTune changes the options of the server-side casting; for tests.
	CastTune func(*cast.Options)
	// Version is the server version Subsonic clients see.
	Version string
	// TrustedProxies limits who may set X-Forwarded-For and X-Forwarded-Proto;
	// the zero value trusts loopback and private addresses.
	TrustedProxies ProxyTrust
	// SecureCookies always sets the Secure flag on the session cookie.
	SecureCookies bool
	// SetupToken is required by first-run setup; nil refuses setup over HTTP.
	SetupToken *auth.SetupToken
}

func New(ctx context.Context, d Deps) *Server {
	musicDir := d.MusicDir
	if abs, err := filepath.Abs(musicDir); err == nil {
		musicDir = abs
	}
	srv := &Server{
		lib: d.Library, scanner: d.Scanner, meta: d.Metadata, art: d.Artwork, info: d.ArtistInfo, files: d.ArtistFiles, sim: d.Similarity, retouch: d.Retouch, acq: d.Acquisition, covercheck: d.CoverCheck, cleanup: d.Cleanup, disc: d.Discovery, playlists: d.Playlists, pimport: d.PlaylistImport, spotify: d.Spotify, playback: d.Playback, auth: d.Auth, tc: d.Transcoder, img: d.Images, lyrics: d.Lyrics,
		musicDir: musicDir, webDir: d.WebDir, log: d.Log, baseCtx: ctx, apps: d.AppPasswords, keys: d.Keys,
		proxies: d.TrustedProxies, secureCookies: d.SecureCookies, setupToken: d.SetupToken,
	}
	srv.castURL = d.CastURL
	srv.security = d.Security
	if srv.security == nil && d.Auth != nil && d.Keys != nil {
		srv.security = auth.NewSecurity(d.Auth, d.Keys, d.Log)
	}
	srv.app.dir = d.AppDir
	if d.Pool != nil {
		srv.settings = settings.New(d.Pool)
	}
	// Before the cast manager, which asks it for players.
	if d.Pool != nil && d.Keys != nil && d.AppPasswords != nil && d.Library != nil {
		srv.ma = musicassistant.New(d.Pool, d.Keys, d.AppPasswords, d.Log)
	}
	srv.cast = srv.newCastManager(ctx, d)
	if d.Pool != nil && d.AppPasswords != nil {
		deps := subsonic.Deps{
			Pool: d.Pool, Library: d.Library, Auth: d.AppPasswords, Transcoder: d.Transcoder, Lyrics: d.Lyrics,
			Media: subsonicMedia{srv}, Version: d.Version, ClientIP: srv.clientIP, Log: d.Log,
		}
		if d.Discovery != nil { // a nil engine in the interface would not be nil
			deps.Mixer = d.Discovery
			deps.Radio = d.Discovery
		}
		srv.subsonic = subsonic.New(deps)
	}
	return srv
}

// libraryPath checks that a path from the database lies inside the music
// folder, see coverfile.Locator.LibraryPath.
func (s *Server) libraryPath(path string) (string, bool) {
	return coverfile.Locator{MusicDir: s.musicDir}.LibraryPath(path)
}

// covers returns where the cover files of the albums are.
func (s *Server) covers() coverfile.Locator {
	dir := s.art.Dir()
	if dir == "" {
		dir = s.retouch.Dir() // retouched covers live in the same directory
	}
	return coverfile.Locator{CacheDir: dir, MusicDir: s.musicDir}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, library.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, library.ErrBadCursor), errors.Is(err, library.ErrBadRequest):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		s.log.Error("request failed", "path", logPath(r), "err", logsafe.Err(err))
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func queryInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(key))
	return n
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]string{"status": "ok"})
}
