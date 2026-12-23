// Package api serves the JSON API, audio streams, covers and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/gzhttp"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/metadata"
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
	// cast plays on Chromecasts from the server; nil turns it off (404).
	cast *cast.Manager
	// castURL, if set, is the address Chromecasts fetch from (FJOLKA_CAST_URL).
	castURL string
	// subsonic serves /rest; nil when there is no database pool or app passwords.
	subsonic http.Handler
	// musicDir is the absolute library root; files outside it are never served.
	musicDir string
	webDir   string
	log      *slog.Logger
	// baseCtx outlives single requests; scans started over HTTP use it.
	baseCtx context.Context
	// proxies says which peers may set X-Forwarded-* headers; secureCookies
	// forces the Secure flag on the session cookie.
	setupToken    *auth.SetupToken
	proxies       ProxyTrust
	secureCookies bool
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
	Log      *slog.Logger
	// AppPasswords and Pool enable the Subsonic API (/rest) and the app
	// password endpoints; without them both answer 404.
	AppPasswords *auth.AppPasswords
	// Keys is optional; without it the Cast endpoints answer 404.
	Keys *auth.Keys
	Pool *pgxpool.Pool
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
	if d.Pool != nil {
		srv.settings = settings.New(d.Pool)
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
// folder. The check is lexical on purpose: symlinks inside the library that
// point elsewhere (a common setup) keep working.
func (s *Server) libraryPath(path string) (string, bool) {
	rel, err := filepath.Rel(s.musicDir, filepath.Clean(path))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.Join(s.musicDir, rel), true
}

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	// Public: health check and everything needed to log in.
	api.HandleFunc("GET /api/health", s.health)
	api.HandleFunc("GET /api/auth/status", s.authStatus)
	api.HandleFunc("POST /api/auth/setup", s.setup)
	api.HandleFunc("POST /api/auth/login", s.login)
	api.HandleFunc("POST /api/auth/logout", s.logout)

	// Everything else needs a session.
	api.HandleFunc("GET /api/me", s.authed(s.me))
	api.HandleFunc("PATCH /api/me", s.authed(s.updateMe))
	api.HandleFunc("POST /api/me/password", s.authed(s.changePassword))
	api.HandleFunc("PUT /api/me/avatar", s.authed(s.setAvatar))
	api.HandleFunc("DELETE /api/me/avatar", s.authed(s.removeAvatar))
	api.HandleFunc("POST /api/cast/session", s.authed(s.castSession))
	api.HandleFunc("GET /api/cast/config", s.authed(s.castConfig))
	api.HandleFunc("GET /api/cast/devices", s.authed(s.castRoute(s.castDevices)))
	api.HandleFunc("POST /api/cast/devices", s.admin(s.castRoute(s.castAddDevice)))
	api.HandleFunc("DELETE /api/cast/devices/{id}", s.admin(s.castRoute(s.castDeleteDevice)))
	api.HandleFunc("GET /api/cast/player", s.authed(s.castRoute(s.castPlayer)))
	api.HandleFunc("PUT /api/cast/player", s.authed(s.castRoute(s.castPlay)))
	api.HandleFunc("PUT /api/cast/player/queue", s.authed(s.castRoute(s.castSetQueue)))
	api.HandleFunc("POST /api/cast/player/command", s.authed(s.castRoute(s.castCommand)))
	api.HandleFunc("GET /api/me/app-passwords", s.authed(s.listAppPasswords))
	api.HandleFunc("POST /api/me/app-passwords", s.authed(s.createAppPassword))
	api.HandleFunc("DELETE /api/me/app-passwords/{id}", s.authed(s.deleteAppPassword))
	api.HandleFunc("GET /api/stats", s.authed(s.stats))
	api.HandleFunc("GET /api/artists", s.authed(s.artists))
	api.HandleFunc("GET /api/artists/{id}", s.authed(s.artist))
	api.HandleFunc("GET /api/artists/{id}/tracks", s.authed(s.artistTracks))
	api.HandleFunc("GET /api/artists/{id}/missing", s.authed(s.acqRoute(s.missingAlbums)))
	api.HandleFunc("GET /api/albums", s.authed(s.albums))
	api.HandleFunc("GET /api/albums/random", s.authed(s.randomAlbums))
	api.HandleFunc("GET /api/albums/{id}", s.authed(s.album))
	api.HandleFunc("GET /api/search", s.authed(s.search))
	api.HandleFunc("GET /api/scan", s.authed(s.scanStatus))
	api.HandleFunc("GET /api/metadata/status", s.authed(s.metadataStatus))
	api.HandleFunc("GET /api/discovery/status", s.authed(s.discoveryStatus))
	api.HandleFunc("GET /api/radio", s.authed(s.radio))
	api.HandleFunc("GET /api/radio/stations", s.authed(s.radioStations))
	api.HandleFunc("GET /api/radio/stations/liked", s.authed(s.radioLikedStations))
	api.HandleFunc("GET /api/mixes", s.authed(s.listMixes))
	api.HandleFunc("POST /api/mixes/refresh", s.authed(s.refreshMixes))
	api.HandleFunc("GET /api/mixes/{id}", s.authed(s.mix))
	api.HandleFunc("GET /api/discover/fresh", s.authed(s.freshAlbums))
	api.HandleFunc("GET /api/discover/rediscover", s.authed(s.rediscoverAlbums))
	api.HandleFunc("GET /api/themes", s.authed(s.discRoute(s.listThemes)))
	api.HandleFunc("GET /api/themes/preview", s.authed(s.discRoute(s.previewTheme)))
	api.HandleFunc("POST /api/themes", s.authed(s.discRoute(s.createTheme)))
	api.HandleFunc("GET /api/themes/{id}", s.authed(s.discRoute(s.theme)))
	api.HandleFunc("POST /api/themes/{id}/refresh", s.authed(s.discRoute(s.refreshTheme)))
	api.HandleFunc("PATCH /api/themes/{id}", s.authed(s.discRoute(s.renameTheme)))
	api.HandleFunc("DELETE /api/themes/{id}", s.authed(s.discRoute(s.deleteTheme)))
	api.HandleFunc("POST /api/themes/{id}/keep", s.authed(s.discRoute(s.keepTheme)))
	api.HandleFunc("POST /api/themes/{id}/playlist", s.authed(s.discRoute(s.themePlaylist)))
	api.HandleFunc("GET /api/playlists", s.authed(s.playlistRoute(s.listPlaylists)))
	api.HandleFunc("GET /api/playlists/shared", s.authed(s.playlistRoute(s.sharedPlaylists)))
	api.HandleFunc("POST /api/playlists", s.authed(s.playlistRoute(s.createPlaylist)))
	api.HandleFunc("GET /api/playlists/{id}", s.authed(s.playlistRoute(s.playlist)))
	api.HandleFunc("PATCH /api/playlists/{id}", s.authed(s.playlistRoute(s.updatePlaylist)))
	api.HandleFunc("DELETE /api/playlists/{id}", s.authed(s.playlistRoute(s.deletePlaylist)))
	api.HandleFunc("POST /api/playlists/{id}/tracks", s.authed(s.playlistRoute(s.addPlaylistTracks)))
	api.HandleFunc("DELETE /api/playlists/{id}/tracks/{position}", s.authed(s.playlistRoute(s.removePlaylistTrack)))
	api.HandleFunc("GET /api/playlists/{id}/suggestions", s.authed(s.playlistRoute(s.playlistSuggestions)))
	api.HandleFunc("GET /api/playlists/{id}/import", s.authed(s.pimportRoute(s.playlistImportOf)))
	api.HandleFunc("GET /api/spotify/connection", s.authed(s.spotifyRoute(s.spotifyConnection)))
	api.HandleFunc("PUT /api/spotify/app", s.authed(s.spotifyRoute(s.setSpotifyApp)))
	api.HandleFunc("POST /api/spotify/connect", s.authed(s.spotifyRoute(s.spotifyConnect)))
	api.HandleFunc("POST /api/spotify/callback", s.authed(s.spotifyRoute(s.spotifyCallback)))
	api.HandleFunc("GET /api/spotify/callback", s.spotifyRedirect)
	api.HandleFunc("DELETE /api/spotify/connection", s.authed(s.spotifyRoute(s.spotifyDisconnect)))
	api.HandleFunc("GET /api/spotify/playlists", s.authed(s.spotifyRoute(s.spotifyPlaylists)))
	api.HandleFunc("GET /api/playlist-import/providers", s.authed(s.pimportRoute(s.importProviders)))
	api.HandleFunc("POST /api/playlist-import/preview", s.authed(s.pimportRoute(s.importPreview)))
	api.HandleFunc("GET /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.importLibrary)))
	api.HandleFunc("PUT /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.setImportProfile)))
	api.HandleFunc("DELETE /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.forgetImportLibrary)))
	api.HandleFunc("POST /api/playlist-import/library/{provider}/upload", s.authed(s.pimportRoute(s.uploadImportLibrary)))
	api.HandleFunc("GET /api/playlist-import", s.authed(s.pimportRoute(s.listImports)))
	api.HandleFunc("POST /api/playlist-import", s.authed(s.pimportRoute(s.createImport)))
	api.HandleFunc("GET /api/playlist-import/{id}", s.authed(s.pimportRoute(s.getImport)))
	api.HandleFunc("GET /api/playlist-import/gaps/{id}", s.authed(s.pimportRoute(s.importGaps)))
	api.HandleFunc("GET /api/playlist-import/gaps/{id}/{position}/candidates", s.authed(s.pimportRoute(s.gapCandidates)))
	api.HandleFunc("PUT /api/playlist-import/gaps/{id}/{position}", s.authed(s.pimportRoute(s.chooseGap)))
	api.HandleFunc("PATCH /api/playlist-import/{id}", s.authed(s.pimportRoute(s.updateImport)))
	api.HandleFunc("DELETE /api/playlist-import/{id}", s.authed(s.pimportRoute(s.detachImport)))
	api.HandleFunc("POST /api/playlist-import/{id}/sync", s.authed(s.pimportRoute(s.syncImport)))
	api.HandleFunc("GET /api/albums/{id}/cover/candidates", s.admin(s.coverCandidates))
	api.HandleFunc("GET /api/tracks/{id}/lyrics", s.authed(s.trackLyrics))
	api.HandleFunc("POST /api/tracks/lookup", s.authed(s.lookupTracks))
	api.HandleFunc("POST /api/plays", s.authed(s.recordPlay))
	api.HandleFunc("GET /api/plays", s.authed(s.history))
	api.HandleFunc("GET /api/plays/albums", s.authed(s.recentAlbums))
	api.HandleFunc("GET /api/likes", s.authed(s.likedTracks))
	api.HandleFunc("PUT /api/likes/{id}", s.authed(s.like))
	api.HandleFunc("DELETE /api/likes/{id}", s.authed(s.unlike))

	api.HandleFunc("GET /api/playback/devices", s.authed(s.playbackRoute(s.playbackDevices)))
	api.HandleFunc("PUT /api/playback/devices/{id}", s.authed(s.playbackRoute(s.putPlaybackDevice)))
	api.HandleFunc("PATCH /api/playback/devices/{id}", s.authed(s.playbackRoute(s.renamePlaybackDevice)))
	api.HandleFunc("DELETE /api/playback/devices/{id}", s.authed(s.playbackRoute(s.deletePlaybackDevice)))
	api.HandleFunc("GET /api/playback/devices/{id}/state", s.authed(s.playbackRoute(s.playbackState)))
	api.HandleFunc("POST /api/playback/devices/{id}/commands", s.authed(s.playbackRoute(s.playbackCommand)))

	api.HandleFunc("GET /api/acquisition/info", s.authed(s.acqRoute(s.acquisitionInfo)))
	api.HandleFunc("GET /api/acquisition/search", s.authed(s.acqRoute(s.acquisitionSearch)))
	api.HandleFunc("GET /api/acquisition/artists/{mbid}", s.authed(s.acqRoute(s.acquisitionArtist)))
	api.HandleFunc("GET /api/acquisition/counts", s.authed(s.acqRoute(s.acquisitionCounts)))
	api.HandleFunc("GET /api/requests", s.authed(s.acqRoute(s.listRequests)))
	api.HandleFunc("POST /api/requests", s.authed(s.acqRoute(s.createRequest)))
	api.HandleFunc("DELETE /api/requests", s.authed(s.acqRoute(s.removeDoneRequests)))
	api.HandleFunc("DELETE /api/requests/{id}", s.authed(s.acqRoute(s.removeRequest)))
	api.HandleFunc("GET /api/monitored", s.authed(s.acqRoute(s.monitoredArtists)))
	api.HandleFunc("GET /api/wanted", s.authed(s.acqRoute(s.wantedAlbums)))
	api.HandleFunc("GET /api/downloads", s.authed(s.acqRoute(s.downloads)))
	api.HandleFunc("GET /api/releases", s.authed(s.acqRoute(s.releaseList)))
	api.HandleFunc("GET /api/discover/radar", s.authed(s.acqRoute(s.radar)))
	api.HandleFunc("GET /api/discover/weekly", s.authed(s.acqRoute(s.weekly)))
	api.HandleFunc("GET /api/arrivals", s.authed(s.acqRoute(s.arrivals)))

	// Admin only.
	api.HandleFunc("POST /api/requests/{id}/approve", s.admin(s.acqRoute(s.decideRequest(true))))
	api.HandleFunc("POST /api/requests/{id}/reject", s.admin(s.acqRoute(s.decideRequest(false))))
	api.HandleFunc("PATCH /api/monitored/{mbid}", s.admin(s.acqRoute(s.setMonitored)))
	api.HandleFunc("DELETE /api/monitored/{mbid}", s.admin(s.acqRoute(s.removeMonitored)))
	api.HandleFunc("DELETE /api/wanted/{mbid}", s.admin(s.acqRoute(s.removeWanted)))
	api.HandleFunc("GET /api/settings/requests", s.admin(s.acqRoute(s.requestSettings)))
	api.HandleFunc("PUT /api/settings/requests", s.admin(s.acqRoute(s.setRequestSettings)))
	api.HandleFunc("GET /api/settings/requests/users", s.admin(s.acqRoute(s.requestUserOverrides)))
	api.HandleFunc("PUT /api/settings/requests/users/{id}", s.admin(s.acqRoute(s.setRequestUserOverride)))
	api.HandleFunc("GET /api/settings/prowlarr", s.admin(s.acqRoute(s.prowlarrConfig)))
	api.HandleFunc("PUT /api/settings/prowlarr", s.admin(s.acqRoute(s.setProwlarrConfig)))
	api.HandleFunc("POST /api/settings/prowlarr/test", s.admin(s.acqRoute(s.testProwlarr)))
	api.HandleFunc("GET /api/download-clients", s.admin(s.acqRoute(s.downloadClients)))
	api.HandleFunc("POST /api/download-clients", s.admin(s.acqRoute(s.createDownloadClient)))
	api.HandleFunc("POST /api/download-clients/test", s.admin(s.acqRoute(s.testDownloadClient)))
	api.HandleFunc("PATCH /api/download-clients/{id}", s.admin(s.acqRoute(s.updateDownloadClient)))
	api.HandleFunc("DELETE /api/download-clients/{id}", s.admin(s.acqRoute(s.deleteDownloadClient)))
	api.HandleFunc("GET /api/quality-profiles", s.admin(s.acqRoute(s.qualityProfiles)))
	api.HandleFunc("POST /api/quality-profiles", s.admin(s.acqRoute(s.createQualityProfile)))
	api.HandleFunc("PATCH /api/quality-profiles/{id}", s.admin(s.acqRoute(s.updateQualityProfile)))
	api.HandleFunc("DELETE /api/quality-profiles/{id}", s.admin(s.acqRoute(s.deleteQualityProfile)))
	api.HandleFunc("POST /api/quality-profiles/{id}/default", s.admin(s.acqRoute(s.defaultQualityProfile)))
	api.HandleFunc("DELETE /api/downloads/{id}", s.admin(s.acqRoute(s.cancelDownload)))
	api.HandleFunc("GET /api/settings/releases", s.admin(s.acqRoute(s.releaseSettings)))
	api.HandleFunc("PUT /api/settings/releases", s.admin(s.acqRoute(s.setReleaseSettings)))
	api.HandleFunc("GET /api/albums/{id}/upgrade", s.admin(s.acqRoute(s.albumUpgrade)))
	api.HandleFunc("POST /api/albums/{id}/upgrade", s.admin(s.acqRoute(s.requestUpgrade)))
	api.HandleFunc("GET /api/settings/import", s.admin(s.acqRoute(s.importSettings)))
	api.HandleFunc("PUT /api/settings/import", s.admin(s.acqRoute(s.setImportSettings)))
	api.HandleFunc("POST /api/settings/import/preview", s.admin(s.acqRoute(s.previewImportTemplate)))
	api.HandleFunc("GET /api/imports", s.admin(s.acqRoute(s.importReview)))
	api.HandleFunc("POST /api/downloads/{id}/import", s.admin(s.acqRoute(s.importWith)))
	api.HandleFunc("POST /api/downloads/{id}/recheck", s.admin(s.acqRoute(s.recheckImport)))
	api.HandleFunc("POST /api/downloads/{id}/discard", s.admin(s.acqRoute(s.discardImport)))
	api.HandleFunc("POST /api/wanted/{mbid}/search", s.admin(s.acqRoute(s.searchWanted)))
	api.HandleFunc("POST /api/wanted/{mbid}/grab", s.admin(s.acqRoute(s.grabWanted)))
	api.HandleFunc("POST /api/wanted/{mbid}/retry", s.admin(s.acqRoute(s.retryWanted)))
	api.HandleFunc("PUT /api/wanted/{mbid}/profile", s.admin(s.acqRoute(s.setWantedProfile)))
	api.HandleFunc("POST /api/scan", s.admin(s.startScan))
	api.HandleFunc("POST /api/metadata/match", s.admin(s.startMatching))
	api.HandleFunc("PUT /api/albums/{id}/cover", s.admin(s.setCover))
	api.HandleFunc("POST /api/albums/{id}/cover/upload", s.admin(s.uploadCover))
	api.HandleFunc("GET /api/settings/artwork", s.admin(s.artworkSettings))
	api.HandleFunc("PUT /api/settings/artwork", s.admin(s.setArtworkSettings))
	api.HandleFunc("POST /api/artwork/run", s.admin(s.runArtwork))
	api.HandleFunc("POST /api/artwork/shrink", s.admin(s.shrinkArtwork))
	api.HandleFunc("GET /api/retouch/status", s.admin(s.retouchStatus))
	api.HandleFunc("POST /api/retouch/run", s.admin(s.runRetouch))
	api.HandleFunc("GET /api/retouch/proposals", s.admin(s.retouchProposals))
	api.HandleFunc("GET /api/albums/{id}/retouch", s.admin(s.albumRetouch()))
	api.HandleFunc("POST /api/albums/{id}/retouch/detect", s.admin(s.retouchAction(s.retouch.Detect)))
	api.HandleFunc("POST /api/albums/{id}/retouch/render", s.admin(s.retouchRender))
	api.HandleFunc("POST /api/albums/{id}/retouch/accept", s.admin(s.retouchAction(s.retouch.Accept)))
	api.HandleFunc("POST /api/albums/{id}/retouch/reject", s.admin(s.retouchAction(s.retouch.Reject)))
	api.HandleFunc("POST /api/albums/{id}/retouch/restore", s.admin(s.retouchActionIf(s.retouch.Restore, func() bool { return s.retouch != nil })))
	s.leftoverRoutes(api)
	api.HandleFunc("GET /api/cleanup", s.admin(s.cleanupStatus))
	api.HandleFunc("POST /api/cleanup/scan", s.admin(s.cleanupScan))
	api.HandleFunc("POST /api/cleanup/scan/pause", s.admin(s.cleanupPause))
	api.HandleFunc("POST /api/cleanup/scan/resume", s.admin(s.cleanupResume))
	api.HandleFunc("GET /api/cleanup/items", s.admin(s.cleanupItems))
	api.HandleFunc("POST /api/cleanup/ignore", s.admin(s.cleanupIgnore))
	api.HandleFunc("POST /api/cleanup/apply", s.admin(s.cleanupApply))
	api.HandleFunc("POST /api/cleanup/undo", s.admin(s.cleanupUndo))
	api.HandleFunc("POST /api/cleanup/trash/empty", s.admin(s.cleanupEmptyTrash))
	api.HandleFunc("GET /api/covercheck/status", s.admin(s.coverCheckStatus))
	api.HandleFunc("POST /api/covercheck/run", s.admin(s.runCoverCheck))
	api.HandleFunc("PUT /api/covercheck/settings", s.admin(s.setCoverCheckSettings))
	api.HandleFunc("GET /api/covercheck/albums", s.admin(s.coverCheckAlbums))
	api.HandleFunc("GET /api/albums/{id}/covercheck", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Flag(r.Context(), id)
	})))
	api.HandleFunc("POST /api/albums/{id}/covercheck", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Check(r.Context(), id)
	})))
	api.HandleFunc("POST /api/albums/{id}/covercheck/ignore", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Ignore(r.Context(), id)
	})))
	api.HandleFunc("POST /api/albums/{id}/covercheck/unignore", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Unignore(r.Context(), id)
	})))
	api.HandleFunc("POST /api/artistinfo/run", s.admin(s.runArtistInfo))
	api.HandleFunc("GET /api/artistfiles", s.admin(s.artistFilesStatus))
	api.HandleFunc("PUT /api/artistfiles/settings", s.admin(s.setArtistFilesSettings))
	api.HandleFunc("POST /api/artistfiles/run", s.admin(s.runArtistFiles))
	api.HandleFunc("POST /api/discovery/sync", s.admin(s.syncDiscovery))
	api.HandleFunc("GET /api/settings/discovery", s.admin(s.discoverySettings))
	api.HandleFunc("PUT /api/settings/discovery", s.admin(s.setDiscoverySettings))
	api.HandleFunc("PUT /api/settings/cast", s.admin(s.setCastSettings))
	api.HandleFunc("GET /api/users", s.admin(s.listUsers))
	api.HandleFunc("POST /api/users", s.admin(s.createUser))
	api.HandleFunc("PATCH /api/users/{id}", s.admin(s.updateUser))
	api.HandleFunc("DELETE /api/users/{id}", s.admin(s.deleteUser))
	api.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	root := http.NewServeMux()
	// Audio and images are already compressed and need range support,
	// so they bypass the gzip wrapper.
	root.HandleFunc("GET /api/tracks/{id}/stream", s.authed(s.stream))
	root.HandleFunc("GET /api/albums/{id}/cover", s.authed(s.cover))
	s.handleCast(root)
	// Server-sent events must not be buffered by the gzip wrapper.
	root.HandleFunc("GET "+playbackEvents, s.authed(s.playbackRoute(s.playbackStream)))
	root.HandleFunc("GET /api/albums/{id}/retouch/image", s.admin(s.retouchImage))
	root.HandleFunc("GET /api/artists/{id}/image", s.authed(s.artistImage))
	root.HandleFunc("GET /api/users/{id}/avatar", s.authed(s.avatar))
	root.HandleFunc("GET /api/acquisition/cover/{mbid}", s.authed(s.acquisitionCover))
	root.HandleFunc("GET /api/albums/{id}/cover/candidates/{candidate}/preview", s.admin(s.coverPreview))
	root.Handle("/api/", gzhttp.GzipHandler(api))
	// The Subsonic API sends audio and covers itself and compresses its own
	// answers, so it stays outside the gzip wrapper.
	if s.subsonic != nil {
		root.Handle("/rest/", s.subsonic)
	}
	if s.webDir != "" {
		root.Handle("/", gzhttp.GzipHandler(s.static()))
	}
	// Reject cross-site form posts and fetches (CSRF) for all non-GET requests.
	// The Subsonic API is exempt: it takes no cookies, every request carries
	// its own credentials, and web clients on other origins use it.
	csrf := http.NewCrossOriginProtection()
	csrf.AddInsecureBypassPattern("/rest/")
	return s.securityHeaders(s.timing(csrf.Handler(root)))
}

// contentSecurityPolicy fits the built web app: everything comes from the
// same origin, except pictures: the preview of a playlist import shows the
// cover of the other service (https only). Svelte sets inline style attributes, hence 'unsafe-inline'
// for styles (but not for scripts). The Google Cast sender (loaded only when
// the person turns Chromecast on) comes from gstatic.com and from Chrome's own
// Cast extension; nothing else is allowed to run scripts.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' https://www.gstatic.com chrome-extension://pkedcjkdefgpdelpbcmbmeomcjbeemfm; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob: https:; media-src 'self' blob:; connect-src 'self'; font-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// permissionsPolicy switches off browser features the app never uses.
// Autoplay, fullscreen and media stay allowed.
const permissionsPolicy = "camera=(), microphone=(), geolocation=(), payment=(), usb=()"

// securityHeaders adds browser hardening headers to every response. Handlers
// further down may still override them.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Subsonic web clients on other origins load covers and streams.
		if !strings.HasPrefix(r.URL.Path, "/rest/") {
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
		}
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

// timing records the request start so responses can report Server-Timing,
// and logs slow requests.
func (s *Server) timing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, start)))
		if d := time.Since(start); d > 250*time.Millisecond && !longRunning(r.URL.Path) {
			s.log.Warn("slow request", "method", r.Method, "path", logPath(r), "took", d.Round(time.Millisecond))
		}
	})
}

// longRunning is true for paths that send audio, which takes as long as the
// song plays or the transcode runs, and for the playback event stream.
func longRunning(p string) bool {
	// Listing Cast devices waits for the network to answer.
	return p == playbackEvents || p == "/api/cast/devices" || strings.HasSuffix(p, "/stream") || strings.HasPrefix(p, "/rest/stream") || strings.HasPrefix(p, "/rest/download")
}

// writeJSON sends v with a weak ETag; clients revalidate and get 304 when
// nothing changed.
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encoding failed")
		return
	}
	h := fnv.New64a()
	h.Write(body)
	etag := `W/"` + strconv.FormatUint(h.Sum64(), 36) + `"`
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	if hdr.Get("Cache-Control") == "" {
		hdr.Set("Cache-Control", "private, no-cache")
	}
	hdr.Set("ETag", etag)
	if start, ok := r.Context().Value(ctxKey{}).(time.Time); ok {
		hdr.Set("Server-Timing", "app;dur="+strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 1, 64))
	}
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, strings.TrimPrefix(etag, "W/")) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body) // nothing useful to do if the client went away
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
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

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.lib.Stats(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

func (s *Server) artists(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.Artists(r.Context(), r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) artist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Artist(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) albums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, err := s.lib.Albums(r.Context(), library.AlbumSort(q.Get("sort")), q.Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) randomAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.lib.RandomAlbums(r.Context(), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": albums})
}

func (s *Server) album(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Album(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	limit := queryInt(r, "limit")
	if limit == 0 {
		limit = 10
	}
	// Without "type" all three kinds are searched (the search box); with
	// "type" (artists, albums, tracks) one kind is paged with "offset".
	kind := r.URL.Query().Get("type")
	switch kind {
	case "", library.SearchArtists, library.SearchAlbums, library.SearchTracks:
	default:
		writeError(w, http.StatusBadRequest, "unknown type")
		return
	}
	res, err := s.lib.SearchPage(r.Context(), q, kind, limit, queryInt(r, "offset"), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, res)
}

func (s *Server) scanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, s.scanner.Status())
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	full := r.URL.Query().Get("full") == "true" || r.URL.Query().Get("full") == "1"
	if err := s.scanner.Start(s.baseCtx, full); err != nil {
		if errors.Is(err, scanner.ErrRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) metadataStatus(w http.ResponseWriter, r *http.Request) {
	if s.meta == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.meta.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := struct {
		metadata.Status
		// Artwork is the cover art job, which runs after matching.
		Artwork *artwork.Status `json:"artwork,omitempty"`
		// ArtistInfo is the biography and photo job, which runs after artwork.
		ArtistInfo *artistinfo.Status `json:"artistInfo,omitempty"`
	}{Status: st}
	if s.art != nil {
		as, err := s.art.Status(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Artwork = &as
	}
	if s.info != nil {
		is, err := s.info.Status(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.ArtistInfo = &is
	}
	writeJSON(w, r, out)
}

// startMatching starts a MusicBrainz matching run. The optional JSON body
// {"retryUnmatched": true} also retries albums and artists that were
// recently marked unmatched.
func (s *Server) startMatching(w http.ResponseWriter, r *http.Request) {
	if s.meta == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		RetryUnmatched bool `json:"retryUnmatched"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	err := s.meta.Start(s.baseCtx, metadata.Options{RetryUnmatched: body.RetryUnmatched})
	switch {
	case errors.Is(err, metadata.ErrRunning), errors.Is(err, metadata.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

var audioTypes = map[string]string{
	".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mp4": "audio/mp4",
	".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".wav": "audio/wav", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".wv": "audio/x-wavpack",
	".ape": "audio/x-ape", ".wma": "audio/x-ms-wma", ".mpc": "audio/x-musepack", ".dsf": "audio/x-dsf",
}

// stream serves a track. Without a format parameter it sends the original
// file; http.ServeContent handles Range, If-Range and conditional requests,
// so browsers can seek. With ?format=opus|aac|mp3 (plus optional bitrate in
// kbit/s and start in seconds) the file is transcoded with ffmpeg.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	path, err := s.lib.TrackFile(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	path, ok = s.libraryPath(path)
	if !ok {
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	f, err := os.Open(path) //nolint:gosec // confined to the music folder by libraryPath

	if err != nil {
		s.log.Warn("cannot open track", "path", path, "err", err)
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if name := r.URL.Query().Get("format"); name != "" && name != "raw" {
		s.transcode(w, r, path, fi, name)
		return
	}
	if ct, ok := audioTypes[strings.ToLower(filepath.Ext(path))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func (s *Server) transcode(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, name string) {
	f, ok := transcode.Lookup(name)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown format")
		return
	}
	if !s.tc.Available() {
		writeError(w, http.StatusServiceUnavailable, "transcoding unavailable")
		return
	}
	q := r.URL.Query()
	kbps, _ := strconv.Atoi(q.Get("bitrate"))
	start, err := strconv.ParseFloat(q.Get("start"), 64)
	if err != nil || start < 0 || start > 86400 {
		start = 0
	}
	err = s.tc.Serve(w, r, transcode.Request{
		Source: path, ModTime: fi.ModTime(), Size: fi.Size(),
		Format: f, Bitrate: transcode.NormalizeBitrate(f, kbps), Start: start,
	})
	switch {
	case errors.Is(err, transcode.ErrNoOutput):
		w.Header().Del("X-Transcode")
		writeError(w, http.StatusUnprocessableEntity, "cannot transcode this file")
	case err != nil && r.Context().Err() == nil:
		s.log.Warn("transcode", "path", path, "err", err)
	}
}

// artistTracks returns all songs by an artist, for play all and shuffle.
func (s *Server) artistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	tracks, err := s.lib.AllArtistTracks(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": tracks})
}

// trackLyrics returns synced lines or plain text, or an empty source.
func (s *Server) trackLyrics(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := s.lib.TrackSummary(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	path, ok := s.libraryPath(t.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	var l lyrics.Lyrics
	if s.lyrics != nil {
		l, err = s.lyrics.Get(r.Context(), lyrics.Track{
			ID: id, Path: path, Title: t.Title, Artist: t.Artist, Album: t.Album, DurationMS: t.DurationMS,
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, r, l)
}

var imageTypes = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp"}

// cover serves the album's cover: a downloaded image if one was chosen,
// else a folder image or the art embedded in an audio file.
// With ?size=64|128|256|512 it sends a square WebP thumbnail instead. A
// "v" parameter (the cover revision) only busts caches.
func (s *Server) cover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	p, fi, downloaded, err := s.albumCoverSource(r.Context(), id)
	if errors.Is(err, errNoCover) {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.serveImage(w, r, p, fi, downloaded && r.URL.Query().Get("v") != "")
}

var errNoCover = errors.New("cover missing")

// albumCoverSource finds the cover image of an album: a downloaded or
// retouched cover if there is one, else the one in the music folder.
// downloaded is true for the former, whose file name changes with its content.
// errNoCover means the album has no usable cover file.
func (s *Server) albumCoverSource(ctx context.Context, id int64) (path string, fi os.FileInfo, downloaded bool, err error) {
	c, err := s.lib.AlbumCover(ctx, id)
	if err != nil {
		return "", nil, false, err
	}
	p := s.art.File(c.Art)
	if p == "" {
		p = s.retouch.File(c.Art) // retouched covers live in the same directory
	}
	if p != "" {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, fi, true, nil
		}
	}
	local, ok := s.libraryPath(c.Local)
	if !ok || c.Local == "" {
		return "", nil, false, errNoCover
	}
	fi, ok = s.localFile(local)
	if !ok {
		return "", nil, false, errNoCover
	}
	return local, fi, false, nil
}

// localFile stats a file inside the music folder (already confined by
// libraryPath). Only regular files qualify. A symlink is followed only if its
// final target is still inside the music folder, so a planted
// "cover.jpg -> /etc/passwd" is never served.
func (s *Server) localFile(p string) (os.FileInfo, bool) {
	li, err := os.Lstat(p) //nolint:gosec // confined to the music folder by libraryPath
	if err != nil {
		return nil, false
	}
	if li.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, false
		}
		base, err := filepath.EvalSymlinks(s.musicDir)
		if err != nil {
			return nil, false
		}
		if rel, err := filepath.Rel(base, target); err != nil || !filepath.IsLocal(rel) {
			return nil, false
		}
	}
	fi, err := os.Stat(p) //nolint:gosec // see above
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	return fi, true
}

// artistImage serves the artist's photo, or a thumbnail of it with ?size=. A
// "v" parameter (the image revision) only busts caches.
func (s *Server) artistImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	name, err := s.lib.ArtistImage(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := s.info.File(name)
	fi, err := os.Stat(p)
	if p == "" || err != nil || !fi.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "image missing")
		return
	}
	s.serveImage(w, r, p, fi, r.URL.Query().Get("v") != "")
}

// runArtistInfo starts the biography and photo job now.
func (s *Server) runArtistInfo(w http.ResponseWriter, r *http.Request) {
	if s.info == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch err := s.info.Start(s.baseCtx); {
	case errors.Is(err, artistinfo.ErrRunning), errors.Is(err, artistinfo.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// serveLocalCover serves a cover from the music folder.
func (s *Server) serveLocalCover(w http.ResponseWriter, r *http.Request, local string) {
	path, ok := s.libraryPath(local)
	if !ok || local == "" {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	fi, ok := s.localFile(path)
	if !ok {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	s.serveImage(w, r, path, fi, false)
}

// serveImage sends the image at path, or a thumbnail of it. immutable
// tells browsers the URL never changes its content (downloaded covers are
// named after their content and the URL carries the revision).
func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, immutable bool) {
	px, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if px != 0 && !imaging.ValidSize(px) {
		writeError(w, http.StatusBadRequest, "size must be one of 64, 128, 256, 512")
		return
	}
	s.serveImageSized(w, r, path, fi, immutable, px)
}

// serveImageSized is serveImage with the size (0 = original) already checked.
func (s *Server) serveImageSized(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, immutable bool, px int) {
	// Thumbnails are made (or found in the cache) before the ETag check,
	// because the ETag says which of the two variants is sent.
	scaled := ""
	if px != 0 && s.img.Available() {
		if p, err := s.img.Scaled(r.Context(), imaging.Source{Path: path, ModTime: fi.ModTime(), Size: fi.Size()}, px); err == nil {
			scaled = p
		}
	}
	if immutable {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	etag := strconv.FormatInt(fi.ModTime().UnixMicro(), 36) + "-" + strconv.FormatInt(fi.Size(), 36)
	if scaled != "" {
		etag += "-" + strconv.Itoa(px)
	}
	etag = `"` + etag + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if scaled != "" {
		if f, err := os.Open(scaled); err == nil { //nolint:gosec // path built by imaging inside its cache dir
			defer f.Close()
			w.Header().Set("Content-Type", "image/webp")
			http.ServeContent(w, r, "", fi.ModTime(), f)
			return
		}
	}
	ext := strings.ToLower(filepath.Ext(path))
	if _, ok := imageTypes[ext]; ok {
		f, err := os.Open(path) //nolint:gosec // library path or the artwork cache
		if err != nil {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		defer f.Close()
		// The extension is only a hint: sniff the content and send what it
		// really is, and only if it is a jpeg, png or webp.
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		ct, ok := imaging.SniffType(head[:n])
		if !ok {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			writeError(w, http.StatusNotFound, "cover missing")
			return
		}
		w.Header().Set("Content-Type", ct)
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	img, err := taglib.ReadImage(path)
	if err != nil || len(img) == 0 {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	// Only real images are sent; embedded pictures are untrusted data.
	ct := http.DetectContentType(img)
	if !safeImageType(ct) {
		writeError(w, http.StatusNotFound, "cover missing")
		return
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(img)
}

// safeImageType is true for the image types browsers and apps get to see.
func safeImageType(ct string) bool {
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}

// static serves the built web app. Unknown paths get index.html so the
// client-side router can handle them; hashed assets are cached forever.
// Files are opened through os.Root, so nothing outside webDir is reachable.
func (s *Server) static() http.Handler {
	root, err := os.OpenRoot(s.webDir)
	if err != nil {
		s.log.Warn("web app not found; only the API is served", "dir", s.webDir, "err", err)
		return http.NotFoundHandler()
	}
	fsys := root.FS()
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if fi, err := fs.Stat(fsys, name); err == nil && !fi.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, "index.html")
	})
}
