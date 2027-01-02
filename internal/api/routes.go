package api

import (
	"net/http"

	"github.com/klauspost/compress/gzhttp"
)

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	// Public: health check. Each area registers its own routes; authed needs a
	// session, admin an admin.
	api.HandleFunc("GET /api/health", s.health)

	s.authRoutes(api)
	s.avatarRoutes(api)
	s.castRoutes(api)
	s.castPlayerRoutes(api)
	s.musicAssistantRoutes(api)
	s.appPasswordRoutes(api)
	s.loginSecurityRoutes(api)
	s.libraryRoutes(api)
	s.acquisitionRoutes(api)
	s.scanRoutes(api)
	s.metadataRoutes(api)
	s.discoveryRoutes(api)
	s.radioRoutes(api)
	s.mixRoutes(api)
	s.themeRoutes(api)
	s.playlistRoutes(api)
	s.playlistImportRoutes(api)
	s.spotifyRoutes(api)
	s.artworkRoutes(api)
	s.activityRoutes(api)
	s.playbackRoutes(api)
	s.downloadRoutes(api)
	s.radarRoutes(api)
	s.retouchRoutes(api)
	s.leftoverRoutes(api)
	s.cleanupRoutes(api)
	s.coverCheckRoutes(api)
	s.artistInfoRoutes(api)
	s.artistFilesRoutes(api)
	s.androidAppRoutes(api)
	s.webAppRoutes(api)
	api.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	root := http.NewServeMux()
	// Audio and images are already compressed and need range support,
	// so they bypass the gzip wrapper.
	root.HandleFunc("GET /api/tracks/{id}/stream", s.authed(s.stream))
	root.HandleFunc("GET /api/albums/{id}/cover", s.authed(s.cover))
	s.handleCast(root)
	// The APK is compressed already and downloads resume with Range.
	root.HandleFunc("GET "+androidAPKPath, s.authed(s.androidAPK))
	// Server-sent events must not be buffered by the gzip wrapper.
	root.HandleFunc("GET "+playbackEvents, s.authed(s.playbackRoute(s.playbackStream)))
	root.HandleFunc("GET /api/albums/{id}/retouch/image", s.admin(s.retouchImage))
	root.HandleFunc("GET /api/artists/{id}/image", s.authed(s.artistImage))
	root.HandleFunc("GET /api/users/{id}/avatar", s.authed(s.avatar))
	root.HandleFunc("GET /api/acquisition/cover/{mbid}", s.authed(s.acqRoute(s.acquisitionCover)))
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
