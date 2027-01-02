// Package config reads Fjolka's settings from environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	// Listen is the HTTP listen address.
	Listen string
	// DatabaseURL is a PostgreSQL connection string.
	DatabaseURL string
	// MusicDir is the root of the music library (read-only is fine).
	MusicDir string
	// DownloadsDir is where finished downloads are read from, as Fjolka sees
	// them. Several folders are separated like PATH (":"). Path mappings of
	// download clients must lie inside. Empty switches importing off.
	DownloadsDir string
	// WebDir holds the built frontend. Empty disables static file serving.
	WebDir string
	// AppDir holds the Android app the server offers to its users (fjolka.apk
	// and fjolka.json, see docs/android.md). Empty: no app.
	AppDir string
	// ScanOnStart runs an incremental scan when the server starts.
	ScanOnStart bool
	// ScanInterval triggers periodic incremental scans; 0 disables them.
	ScanInterval time.Duration
	// ScanWorkers is the number of files read in parallel.
	ScanWorkers int
	// AdminUser and AdminPassword create the first admin account on start
	// when no account exists yet. Optional; otherwise the web app asks.
	AdminUser     string
	AdminPassword string
	// SetupToken is the one-time token first-run setup in the web app
	// requires. Optional; without it a random one is printed to the log.
	SetupToken string
	// FFmpeg is the ffmpeg binary used for transcoding.
	FFmpeg string
	// CacheDir holds transcoded files and other derived data.
	CacheDir string
	// TranscodeCacheSize limits the transcode cache, in bytes.
	TranscodeCacheSize int64
	// TranscodeWorkers limits concurrent ffmpeg processes.
	TranscodeWorkers int
	// LyricsOnline looks up lyrics on LRCLIB when no local ones exist.
	// This sends song title, artist, album and length to that service.
	LyricsOnline bool
	// LRCLIBURL is the LRCLIB instance (self-hostable).
	LRCLIBURL string
	// MetadataOnline lets the matcher look up MusicBrainz IDs online. This
	// sends album titles and artist names to the MusicBrainz server.
	MetadataOnline bool
	// MusicBrainzURL is the MusicBrainz server (a local mirror works too).
	MusicBrainzURL string
	// MusicBrainzRate is the maximum number of requests per second; 0 means
	// unlimited, for a mirror. The public server allows one per second.
	MusicBrainzRate float64
	// CoverArtURL is the Cover Art Archive (a mirror works too).
	CoverArtURL string
	// DeezerSearch offers Deezer as a second search source; it only has an
	// effect while MetadataOnline is on.
	DeezerSearch bool
	// AppleMusic switches the Apple Music cover source of the manual cover
	// picker on; it only has an effect while MetadataOnline is on.
	AppleMusic bool
	// AppleMusicURL is the iTunes Search API (for mirrors and tests).
	AppleMusicURL string
	// AppleMusicCountry is the comma-separated list of two-letter stores
	// searched for covers, in order.
	AppleMusicCountry string
	// DeezerURL, SpotifyURL and YTMusicURL are the services playlists are
	// imported from (for mirrors and tests): the Deezer API (also searched), the Spotify web
	// player (embed pages) and YouTube Music (InnerTube).
	DeezerURL  string
	SpotifyURL string
	// SpotifyAccountsURL and SpotifyAPIURL are Spotify's login and Web API
	// hosts, used for the accounts people connect (for mirrors and tests).
	SpotifyAccountsURL string
	SpotifyAPIURL      string
	YTMusicURL         string
	// ImportMaxUpload is the largest export (YouTube Takeout ZIP) a person may
	// upload to the playlist import, in bytes (default 200 MB).
	ImportMaxUpload int64
	// WikidataURL is the Wikidata site, used for artist information.
	WikidataURL string
	// WikipediaURL is the Wikipedia address with a {lang} placeholder.
	WikipediaURL string
	// FanartKey is the fanart.tv API key; without it fanart.tv is not used.
	FanartKey string
	// ListenBrainzURL and ListenBrainzLabsURL are the ListenBrainz API and its
	// labs API (similar artists). ListenBrainzToken is optional.
	ListenBrainzURL     string
	ListenBrainzLabsURL string
	ListenBrainzToken   string
	// LastfmURL is the Last.fm API; LastfmKey its API key. Without a key (here
	// or stored by an admin in the web app) Last.fm is not used.
	LastfmURL string
	LastfmKey string
	// SecretKey is a base64 encoded 32-byte key that encrypts the secrets the
	// server must read back (Subsonic app passwords). Empty: a key is
	// generated and kept in the database.
	SecretKey string
	// RetouchURL is the optional cover retouch service (see docs/retouch.md);
	// empty switches the feature off.
	RetouchURL string
	// CastURL is the address Chromecasts fetch music from when the server
	// controls them; empty uses the address of the request.
	CastURL string
	// TrustedProxies lists the peers (IPs or CIDRs, comma-separated) whose
	// X-Forwarded-For and X-Forwarded-Proto are believed; "none" trusts nobody.
	// Empty: loopback and private ranges.
	TrustedProxies string
	// SecureCookies always sets the Secure flag on the session cookie. False
	// ("auto") sets it when the request came over HTTPS.
	SecureCookies bool
}

// DatabaseURL is the database setting alone, for commands that need nothing else.
func DatabaseURL() string {
	return env("FJOLKA_DATABASE_URL", "postgres://fjolka:fjolka@localhost:5432/fjolka")
}

func Load() (Config, error) {
	c := Config{
		Listen:        env("FJOLKA_LISTEN", ":8090"),
		DatabaseURL:   DatabaseURL(),
		MusicDir:      env("FJOLKA_MUSIC_DIR", "/music"),
		DownloadsDir:  env("FJOLKA_DOWNLOADS_DIR", "/downloads"),
		WebDir:        env("FJOLKA_WEB_DIR", "web/dist"),
		AppDir:        os.Getenv("FJOLKA_APP_DIR"),
		ScanOnStart:   true,
		ScanInterval:  time.Hour,
		ScanWorkers:   min(runtime.NumCPU(), 8),
		AdminUser:     os.Getenv("FJOLKA_ADMIN_USER"),
		AdminPassword: os.Getenv("FJOLKA_ADMIN_PASSWORD"),
		SetupToken:    os.Getenv("FJOLKA_SETUP_TOKEN"),
		FFmpeg:        env("FJOLKA_FFMPEG", "ffmpeg"),
		CacheDir:      os.Getenv("FJOLKA_CACHE_DIR"),
		// 2 GiB hold roughly 300 hours of Opus at 128 kbit/s.
		TranscodeCacheSize: 2 << 30,
		TranscodeWorkers:   max(runtime.NumCPU()/2, 1),
		LyricsOnline:       true,
		LRCLIBURL:          env("FJOLKA_LRCLIB_URL", "https://lrclib.net"),
		MetadataOnline:     true,
		MusicBrainzURL:     env("FJOLKA_MUSICBRAINZ_URL", "https://musicbrainz.org"),
		MusicBrainzRate:    1,
		CoverArtURL:        env("FJOLKA_COVERART_URL", "https://coverartarchive.org"),
		DeezerSearch:       true,
		AppleMusic:         true,
		AppleMusicURL:      env("FJOLKA_APPLE_MUSIC_URL", "https://itunes.apple.com"),
		AppleMusicCountry:  env("FJOLKA_APPLE_MUSIC_COUNTRY", "us,de,gb,fr"),
		DeezerURL:          env("FJOLKA_DEEZER_URL", "https://api.deezer.com"),
		SpotifyURL:         env("FJOLKA_SPOTIFY_URL", "https://open.spotify.com"),
		SpotifyAccountsURL: env("FJOLKA_SPOTIFY_ACCOUNTS_URL", "https://accounts.spotify.com"),
		SpotifyAPIURL:      env("FJOLKA_SPOTIFY_API_URL", "https://api.spotify.com"),
		YTMusicURL:         env("FJOLKA_YTMUSIC_URL", "https://music.youtube.com"),
		WikidataURL:        env("FJOLKA_WIKIDATA_URL", "https://www.wikidata.org"),
		WikipediaURL:       env("FJOLKA_WIKIPEDIA_URL", "https://{lang}.wikipedia.org"),
		FanartKey:          os.Getenv("FJOLKA_FANARTTV_KEY"),

		ListenBrainzURL:     env("FJOLKA_LISTENBRAINZ_URL", "https://api.listenbrainz.org"),
		ListenBrainzLabsURL: env("FJOLKA_LISTENBRAINZ_LABS_URL", "https://labs.api.listenbrainz.org"),
		ListenBrainzToken:   os.Getenv("FJOLKA_LISTENBRAINZ_TOKEN"),
		LastfmURL:           env("FJOLKA_LASTFM_URL", "https://ws.audioscrobbler.com/2.0/"),
		LastfmKey:           os.Getenv("FJOLKA_LASTFM_KEY"),
		SecretKey:           strings.TrimSpace(os.Getenv("FJOLKA_SECRET_KEY")),
		RetouchURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("FJOLKA_RETOUCH_URL")), "/"),
	}
	if c.CacheDir == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			c.CacheDir = filepath.Join(dir, "fjolka")
		}
	}
	c.TrustedProxies = strings.TrimSpace(os.Getenv("FJOLKA_TRUSTED_PROXIES"))
	var err error
	if c.CastURL = strings.TrimRight(strings.TrimSpace(os.Getenv("FJOLKA_CAST_URL")), "/"); c.CastURL != "" {
		u, err := url.Parse(c.CastURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("FJOLKA_CAST_URL: must be an http or https address such as http://192.168.1.10:8090")
		}
	}
	if v := strings.TrimSpace(os.Getenv("FJOLKA_SECURE_COOKIES")); v != "" && !strings.EqualFold(v, "auto") {
		if c.SecureCookies, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_SECURE_COOKIES: must be auto, true or false")
		}
	}
	if v := os.Getenv("FJOLKA_SCAN_ON_START"); v != "" {
		if c.ScanOnStart, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_SCAN_ON_START: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_SCAN_INTERVAL"); v != "" {
		if c.ScanInterval, err = time.ParseDuration(v); err != nil {
			return c, fmt.Errorf("FJOLKA_SCAN_INTERVAL: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_SCAN_WORKERS"); v != "" {
		if c.ScanWorkers, err = strconv.Atoi(v); err != nil || c.ScanWorkers < 1 {
			return c, fmt.Errorf("FJOLKA_SCAN_WORKERS: must be a positive number")
		}
	}
	if v := os.Getenv("FJOLKA_LYRICS_ONLINE"); v != "" {
		if c.LyricsOnline, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_LYRICS_ONLINE: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_METADATA_ONLINE"); v != "" {
		if c.MetadataOnline, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_METADATA_ONLINE: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_DEEZER_SEARCH"); v != "" {
		if c.DeezerSearch, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_DEEZER_SEARCH: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_APPLE_MUSIC"); v != "" {
		if c.AppleMusic, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_APPLE_MUSIC: %w", err)
		}
	}
	if c.AppleMusicCountry, err = parseCountries(c.AppleMusicCountry); err != nil {
		return c, fmt.Errorf("FJOLKA_APPLE_MUSIC_COUNTRY: %w", err)
	}
	if v := os.Getenv("FJOLKA_MUSICBRAINZ_RATE"); v != "" {
		if c.MusicBrainzRate, err = strconv.ParseFloat(v, 64); err != nil || c.MusicBrainzRate < 0 {
			return c, fmt.Errorf("FJOLKA_MUSICBRAINZ_RATE: must be a number of requests per second, 0 or more")
		}
	}
	if v := os.Getenv("FJOLKA_TRANSCODE_CACHE_SIZE"); v != "" {
		if c.TranscodeCacheSize, err = parseSize(v); err != nil {
			return c, fmt.Errorf("FJOLKA_TRANSCODE_CACHE_SIZE: %w", err)
		}
	}
	c.ImportMaxUpload = 200 << 20
	if v := os.Getenv("FJOLKA_IMPORT_MAX_UPLOAD"); v != "" {
		if c.ImportMaxUpload, err = parseSize(v); err != nil || c.ImportMaxUpload < 1<<20 {
			return c, fmt.Errorf("FJOLKA_IMPORT_MAX_UPLOAD: must be a size of at least 1M, e.g. 500M")
		}
	}
	if v := os.Getenv("FJOLKA_TRANSCODE_WORKERS"); v != "" {
		if c.TranscodeWorkers, err = strconv.Atoi(v); err != nil || c.TranscodeWorkers < 1 {
			return c, fmt.Errorf("FJOLKA_TRANSCODE_WORKERS: must be a positive number")
		}
	}
	return c, nil
}

// parseCountries reads a comma-separated list of two-letter country codes and
// returns it lower case and without duplicates.
func parseCountries(v string) (string, error) {
	var out []string
	for _, c := range strings.Split(v, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		if len(c) != 2 || strings.Trim(c, "abcdefghijklmnopqrstuvwxyz") != "" {
			return "", fmt.Errorf("must be two-letter country codes separated by commas, such as us,de")
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return strings.Join(out, ","), nil
}

// parseSize reads sizes like "500M", "2G" or "1073741824" (binary units).
func parseSize(v string) (int64, error) {
	v = strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(v)), "B")
	mult := int64(1)
	if n := len(v); n > 0 {
		switch v[n-1] {
		case 'K':
			mult = 1 << 10
		case 'M':
			mult = 1 << 20
		case 'G':
			mult = 1 << 30
		case 'T':
			mult = 1 << 40
		}
		if mult > 1 {
			v = strings.TrimSpace(v[:n-1])
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q", v)
	}
	return n * mult, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}
