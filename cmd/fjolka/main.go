// Command fjolka runs the Fjolka server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/api"
	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/config"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/lastfm"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/listenbrainz"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playback"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/playlists"
	"github.com/jeansy91/fjolka/internal/retouch"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/similarity"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
	"github.com/jeansy91/fjolka/internal/transcode"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := connect(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	if err := library.New(pool).FillTitleKeys(ctx); err != nil {
		return err
	}

	proxies, err := api.ParseProxyTrust(cfg.TrustedProxies)
	if err != nil {
		return fmt.Errorf("FJOLKA_TRUSTED_PROXIES: %w", err)
	}
	accounts := auth.New(pool)
	var setupToken *auth.SetupToken
	if cfg.AdminUser != "" {
		created, err := accounts.EnsureAdmin(ctx, cfg.AdminUser, cfg.AdminPassword)
		if err != nil {
			return fmt.Errorf("create admin from FJOLKA_ADMIN_USER: %w", err)
		}
		if created {
			log.Info("created admin account", "username", cfg.AdminUser)
		}
	} else if setup, err := accounts.SetupRequired(ctx); err == nil && setup {
		if cfg.SetupToken != "" {
			setupToken, err = auth.SetupTokenFrom(cfg.SetupToken)
			if err != nil {
				return fmt.Errorf("FJOLKA_SETUP_TOKEN: %w", err)
			}
			log.Warn("SETUP NOT FINISHED: no account exists yet. Open the web app and enter the setup token from FJOLKA_SETUP_TOKEN to create the admin account")
		} else {
			var shown string
			setupToken, shown, err = auth.NewSetupToken()
			if err != nil {
				return fmt.Errorf("generate setup token: %w", err)
			}
			log.Warn("SETUP NOT FINISHED: no account exists yet. Open the web app and paste this setup token to create the admin account. "+
				"It is valid until the setup is done or the server restarts. Or set FJOLKA_ADMIN_USER and FJOLKA_ADMIN_PASSWORD",
				"setup_token", shown)
		}
	}
	go sessionCleanup(ctx, accounts, log)
	keys, err := auth.LoadKeys(ctx, pool, cfg.SecretKey, log)
	if err != nil {
		return err
	}
	appPasswords := auth.NewAppPasswords(accounts, keys, log)
	if err := appPasswords.Reencrypt(ctx); err != nil {
		return fmt.Errorf("re-encrypt app passwords: %w", err)
	}

	sc := scanner.New(pool, cfg.MusicDir, cfg.ScanWorkers, log)
	var interval time.Duration
	if cfg.MusicBrainzRate > 0 {
		interval = time.Duration(float64(time.Second) / cfg.MusicBrainzRate)
	}
	// One MusicBrainz client, so matching and artwork share the rate limit.
	mb := musicbrainz.New(musicbrainz.Options{BaseURL: cfg.MusicBrainzURL, Interval: interval, Version: version})
	matcher := metadata.New(pool, mb, cfg.MetadataOnline, log)
	fanart := artwork.NewFanart("", cfg.FanartKey, version)
	var apple *artwork.Apple // manual cover picker only; nil = off
	if cfg.AppleMusic {
		apple = artwork.NewApple(cfg.AppleMusicURL, cfg.AppleMusicCountry, version)
	}
	art := artwork.New(artwork.Options{
		Pool: pool, Settings: settings.New(pool), Dir: subdir(cfg.CacheDir, "artwork"), Online: cfg.MetadataOnline, Log: log, Version: version,
		Finder: &artwork.Finder{MB: mb, CAA: artwork.NewCAA(cfg.CoverArtURL, version), Fanart: fanart, Apple: apple, Log: log},
	})
	wiki := artistinfo.NewWiki(artistinfo.WikiOptions{WikidataURL: cfg.WikidataURL, WikipediaURL: cfg.WikipediaURL, UserAgent: mb.UserAgent()})
	info := artistinfo.New(artistinfo.Options{
		Pool: pool, MB: mb, Fanart: fanart, Dir: subdir(cfg.CacheDir, "artists"), Online: cfg.MetadataOnline, Log: log,
		Wiki: wiki,
	})
	var acq *acquisition.Service
	// artist.nfo and artist pictures in the music folder.
	files := artistfiles.New(artistfiles.Options{
		Pool: pool, Settings: settings.New(pool), MusicDir: cfg.MusicDir, Dir: subdir(cfg.CacheDir, "artists"),
		Images: wiki, Online: cfg.MetadataOnline, Log: log, Busy: sc.Busy,
		Template: func(ctx context.Context) (*importer.Template, error) {
			c, err := acq.ImportSettings(ctx)
			if err != nil {
				return nil, err
			}
			tpl, err := importer.ParseTemplate(c.Template)
			if err != nil {
				return nil, err
			}
			return tpl.With(c.Replacements), nil
		},
	})
	// The job lives as long as the server, whoever asks for it.
	syncArtistFiles := func(context.Context) {
		if err := files.Start(ctx); err != nil && !errors.Is(err, artistfiles.ErrRunning) {
			log.Error("artist files job failed to start", "err", err)
		}
	}
	sim := similarity.New(similarity.Options{
		Pool: pool, Settings: settings.New(pool), Online: cfg.MetadataOnline, Log: log, LastfmKey: cfg.LastfmKey, MusicBrainz: mb,
		ListenBrainz: listenbrainz.New(listenbrainz.Options{
			BaseURL: cfg.ListenBrainzURL, LabsURL: cfg.ListenBrainzLabsURL, Token: cfg.ListenBrainzToken, Version: version,
		}),
		Lastfm: lastfm.New(lastfm.Options{BaseURL: cfg.LastfmURL, Version: version, Log: log}),
	})
	go similarityLoop(ctx, sim, log)
	images := imaging.New(cfg.FFmpeg, subdir(cfg.CacheDir, "covers"), cfg.TranscodeWorkers, log)
	lyricsSvc := lyrics.New(pool, cfg.LyricsOnline, cfg.LRCLIBURL)
	acq = acquisition.New(acquisition.Options{
		Pool: pool, Settings: settings.New(pool), MB: mb, Online: cfg.MetadataOnline, CoverArtURL: cfg.CoverArtURL, Version: version, Log: log,
		Keys: keys, MusicDir: cfg.MusicDir, DownloadsDirs: acquisition.SplitDirs(cfg.DownloadsDir), Covers: art, Images: images, Lyrics: lyricsSvc,
		// After an import the new album folder is read, then matching and artwork follow like after any scan.
		Scan: func(ctx context.Context, dir string, reread bool) error {
			scan := sc.RunPath
			if reread {
				scan = sc.RescanPath
			}
			if err := scan(ctx, dir); err != nil {
				return err
			}
			if err := matcher.Start(ctx, metadata.Options{}); err != nil && !errors.Is(err, metadata.ErrRunning) && !errors.Is(err, metadata.ErrOffline) {
				log.Error("metadata matching failed to start", "err", err)
			}
			syncArtistFiles(ctx)
			return nil
		},
	})
	if err := acq.ReencryptSecrets(ctx); err != nil {
		return fmt.Errorf("re-encrypt download client secrets: %w", err)
	}
	spotify := spotifyaccount.New(spotifyaccount.Options{
		Pool: pool, Keys: keys, AccountsURL: cfg.SpotifyAccountsURL, APIURL: cfg.SpotifyAPIURL, Log: log, Version: version,
	})
	if err := spotify.ReencryptSecrets(ctx); err != nil {
		return fmt.Errorf("re-encrypt Spotify tokens: %w", err)
	}
	// Only now that app passwords and acquisition secrets are re-encrypted
	// can the key stored in the database go.
	if err := keys.RemoveDBKeyIfUnused(ctx, pool, log); err != nil {
		return fmt.Errorf("remove stored secret key: %w", err)
	}
	// Searches wanted albums and follows downloads; Prowlarr and the clients are set up in the web app.
	go acq.Run(ctx)
	// Watches monitored artists for new releases, and builds the release radar and weekly discovery lists.
	go acq.RunReleases(ctx)
	go acq.RunRadar(ctx)
	// Playlist import: looks up the songs of imported playlists, loads their missing albums and puts songs in place when albums arrive.
	playlistStore := playlists.New(pool, library.New(pool))
	imports := playlistimport.New(playlistimport.Options{
		Pool: pool, Playlists: playlistStore, MB: mb, Acquisition: acq, Online: cfg.MetadataOnline, Log: log, MaxArchive: cfg.ImportMaxUpload,
		Registry: playlistimport.DefaultRegistry(playlistimport.ProviderOptions{
			DeezerURL: cfg.DeezerURL, SpotifyURL: cfg.SpotifyURL, YTMusicURL: cfg.YTMusicURL, Spotify: spotify, Version: version,
		}),
	})
	acq.SetOnImported(imports.LibraryChanged)
	go imports.Run(ctx)
	cleaning, err := cleanup.New(ctx, cleanup.Options{
		Pool: pool, LibraryDir: cfg.MusicDir, Log: log, Images: images,
		Config: func(ctx context.Context) (cleanup.Config, error) {
			c, err := acq.ImportSettings(ctx)
			if err != nil {
				return cleanup.Config{}, err
			}
			tpl, err := importer.ParseTemplate(c.Template)
			if err != nil {
				return cleanup.Config{}, err
			}
			return cleanup.Config{Template: tpl.With(c.Replacements), Policy: c.TagPolicy(), Cover: c.Cover}, nil
		},
		ArtistName:   acq.ArtistName,
		OriginalDate: acq.OriginalDate,
		Hold:         sc.Hold,
		Scan: func(ctx context.Context, dir string, reread bool) error {
			scan := sc.RunPath
			if reread {
				scan = sc.RescanPath
			}
			if err := scan(ctx, dir); err != nil {
				return err
			}
			syncArtistFiles(ctx) // files may have moved to another artist folder
			return nil
		},
	})
	if err != nil {
		return fmt.Errorf("library cleanup: %w", err)
	}
	disc := discovery.New(pool, library.New(pool))
	go mixLoop(ctx, disc, log)
	var rc *retouch.Client
	if cfg.RetouchURL != "" {
		rc = retouch.NewClient(cfg.RetouchURL, nil)
		log.Info("cover retouch enabled", "url", redactURL(cfg.RetouchURL))
	}
	retouching := retouch.New(retouch.Options{
		Pool: pool, Client: rc, Dir: subdir(cfg.CacheDir, "artwork"), MusicDir: cfg.MusicDir, FFmpeg: cfg.FFmpeg, Log: log,
	})
	covers := covercheck.New(covercheck.Options{
		Pool: pool, Settings: settings.New(pool), Retouch: retouching, Dir: subdir(cfg.CacheDir, "artwork"), MusicDir: cfg.MusicDir, Log: log,
	})
	checkCovers := func(ctx context.Context) {
		if err := covers.Start(ctx); err != nil && !errors.Is(err, covercheck.ErrRunning) {
			log.Error("cover check failed to start", "err", err)
		}
	}
	// One chain: scan, then matching, then artwork, then artist information.
	// Artist files are read after each scan and again after the artist
	// information, which they are written from.
	info.OnFinish(syncArtistFiles)
	sc.OnFinish(syncArtistFiles)
	// The cover check runs after the scan and after the artwork job, which both
	// can change what covers look like.
	art.OnFinish(func(ctx context.Context) {
		if err := info.Start(ctx); err != nil && !errors.Is(err, artistinfo.ErrRunning) && !errors.Is(err, artistinfo.ErrOffline) {
			log.Error("artist info job failed to start", "err", err)
		}
		checkCovers(ctx)
	})
	matcher.OnFinish(func(ctx context.Context) {
		if err := art.Start(ctx); err != nil && !errors.Is(err, artwork.ErrRunning) && !errors.Is(err, artwork.ErrOffline) {
			log.Error("artwork job failed to start", "err", err)
		}
	})
	after := func(ctx context.Context) {
		syncArtistFiles(ctx)
		checkCovers(ctx)
	}
	go scanLoop(ctx, sc, matcher, after, cfg, log)

	app := api.New(ctx, api.Deps{
		Library: library.New(pool), Playlists: playlistStore, PlaylistImport: imports, Spotify: spotify, Playback: playback.New(pool, library.New(pool)), Discovery: disc, Scanner: sc, Metadata: matcher, Artwork: art, ArtistInfo: info, ArtistFiles: files, Similarity: sim, Retouch: retouching, Acquisition: acq, CoverCheck: covers, Cleanup: cleaning, Auth: accounts, AppPasswords: appPasswords, Keys: keys, Pool: pool, Version: version,
		TrustedProxies: proxies, SecureCookies: cfg.SecureCookies, SetupToken: setupToken,
		CastURL:  cfg.CastURL,
		MusicDir: cfg.MusicDir, WebDir: cfg.WebDir, Log: log,
		Lyrics: lyricsSvc,
		Images: images,
		Transcoder: transcode.New(transcode.Options{
			FFmpeg: cfg.FFmpeg, CacheDir: subdir(cfg.CacheDir, "transcode"),
			CacheSize: cfg.TranscodeCacheSize, Workers: cfg.TranscodeWorkers, Log: log,
		}),
	})
	// Ends Cast sessions and records their plays, before the pool is closed.
	defer app.Close()
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "music", cfg.MusicDir)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// connect retries for a while, because the database container may still be starting.
func connect(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	deadline := time.Now().Add(60 * time.Second)
	for {
		pool, err := db.Open(ctx, url)
		if err == nil {
			return pool, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, err
		}
		log.Info("waiting for database", "err", err)
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// scanLoop scans on start and periodically. After each scan the matcher looks
// for MusicBrainz IDs, and the artist files are read and new and changed covers
// checked, all in the background.
func scanLoop(ctx context.Context, sc *scanner.Scanner, mt *metadata.Matcher, after func(context.Context), cfg config.Config, log *slog.Logger) {
	scan := func() {
		if err := sc.Run(ctx, false); err != nil {
			if !errors.Is(err, scanner.ErrRunning) {
				log.Error("library scan failed", "err", err)
			}
			return
		}
		if err := mt.Start(ctx, metadata.Options{}); err != nil &&
			!errors.Is(err, metadata.ErrRunning) && !errors.Is(err, metadata.ErrOffline) {
			log.Error("metadata matching failed to start", "err", err)
		}
		after(ctx)
	}
	if cfg.ScanOnStart {
		scan()
	}
	if cfg.ScanInterval <= 0 {
		return
	}
	t := time.NewTicker(cfg.ScanInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			scan()
		}
	}
}

// similarityLoop updates the similarity graph a few minutes after start, so
// the first scan can settle, and then every few hours. Only artists that
// are due are looked up, so most runs only rebuild the local source.
func similarityLoop(ctx context.Context, sim *similarity.Service, log *slog.Logger) {
	wait := 3 * time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := sim.Start(ctx); err != nil && !errors.Is(err, similarity.ErrRunning) {
			log.Error("similarity job failed to start", "err", err)
		}
		wait = 6 * time.Hour
	}
}

// mixLoop prepares the daily mixes and the theme playlists (the ready-made
// "For you" ones and the stale themes of the person) of everybody who
// listened lately at about 04:00 local time, so the first visit of the day
// finds them ready. They are also made on demand, so a missed night costs
// nothing.
func mixLoop(ctx context.Context, disc *discovery.Engine, log *slog.Logger) {
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 4, 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		start := time.Now()
		n, err := disc.PregenerateMixes(ctx)
		if err != nil && ctx.Err() == nil {
			log.Warn("generate daily mixes", "err", err)
		} else if err == nil {
			log.Info("daily mixes ready", "people", n, "took", time.Since(start).Round(time.Millisecond))
		}
		start = time.Now()
		n, err = disc.PregenerateThemes(ctx)
		if err != nil && ctx.Err() == nil {
			log.Warn("generate theme playlists", "err", err)
		} else if err == nil {
			log.Info("theme playlists ready", "people", n, "took", time.Since(start).Round(time.Millisecond))
		}
	}
}

func sessionCleanup(ctx context.Context, accounts *auth.Service, log *slog.Logger) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if err := accounts.DeleteExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Warn("delete expired sessions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// subdir returns a folder inside the cache dir, or "" if there is none.
func subdir(dir, name string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// redactURL hides credentials in u before it is logged.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	return u.Redacted()
}
