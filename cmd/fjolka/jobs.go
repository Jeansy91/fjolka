package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/config"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/similarity"
)

// libraryScanner is what the job chain needs of the scanner.
type libraryScanner interface {
	Run(ctx context.Context, full bool) error
	RunPath(ctx context.Context, dir string) error
	RescanPath(ctx context.Context, dir string) error
	OnFinish(fn func(context.Context))
}

// matchJob is the metadata matcher.
type matchJob interface {
	Start(ctx context.Context, o metadata.Options) error
	OnFinish(fn func(context.Context))
}

// startJob is a background job the chain starts.
type startJob interface {
	Start(ctx context.Context) error
}

// chainedJob is a startJob that something follows.
type chainedJob interface {
	startJob
	OnFinish(fn func(context.Context))
}

// jobs holds the background jobs and the order they run in.
type jobs struct {
	// ctx is the context of the server.
	ctx context.Context
	log *slog.Logger

	scanner     libraryScanner
	matcher     matchJob
	artwork     chainedJob
	artistInfo  chainedJob
	artistFiles startJob
	coverCheck  startJob
}

// connect makes one chain: scan, then matching, then artwork, then artist
// information. Artist files are read after each scan and again after the artist
// information, which they are written from. A scan started by hand is followed
// by the same jobs as a periodic one, see afterScan.
func (j *jobs) connect() {
	j.artistInfo.OnFinish(j.syncArtistFiles)
	j.scanner.OnFinish(j.afterScan)
	// The cover check runs after the scan and after the artwork job, which both
	// can change what covers look like.
	j.artwork.OnFinish(func(ctx context.Context) {
		if err := j.artistInfo.Start(ctx); err != nil && !errors.Is(err, artistinfo.ErrRunning) && !errors.Is(err, artistinfo.ErrOffline) {
			j.log.Error("artist info job failed to start", "err", err)
		}
		j.checkCovers(ctx)
	})
	j.matcher.OnFinish(func(ctx context.Context) {
		if err := j.artwork.Start(ctx); err != nil && !errors.Is(err, artwork.ErrRunning) && !errors.Is(err, artwork.ErrOffline) {
			j.log.Error("artwork job failed to start", "err", err)
		}
	})
}

// syncArtistFiles starts the artist files job. The job lives as long as the
// server, whoever asks for it.
func (j *jobs) syncArtistFiles(context.Context) {
	if err := j.artistFiles.Start(j.ctx); err != nil && !errors.Is(err, artistfiles.ErrRunning) {
		j.log.Error("artist files job failed to start", "err", err)
	}
}

func (j *jobs) startMatching(ctx context.Context) {
	if err := j.matcher.Start(ctx, metadata.Options{}); err != nil && !errors.Is(err, metadata.ErrRunning) && !errors.Is(err, metadata.ErrOffline) {
		j.log.Error("metadata matching failed to start", "err", err)
	}
}

func (j *jobs) checkCovers(ctx context.Context) {
	if err := j.coverCheck.Start(ctx); err != nil && !errors.Is(err, covercheck.ErrRunning) {
		j.log.Error("cover check failed to start", "err", err)
	}
}

// afterScan starts what follows a scan of the whole library, all in the
// background: the matcher looks for MusicBrainz IDs, the artist files are read
// and new and changed covers are checked.
func (j *jobs) afterScan(ctx context.Context) {
	j.startMatching(ctx)
	j.syncArtistFiles(ctx)
	j.checkCovers(ctx)
}

// scanDir returns the function that reads one folder again after its files
// changed, reading unchanged files too if reread is set. The artist files are
// synced afterwards; with match, matching is started before that.
func (j *jobs) scanDir(match bool) func(ctx context.Context, dir string, reread bool) error {
	return func(ctx context.Context, dir string, reread bool) error {
		scan := j.scanner.RunPath
		if reread {
			scan = j.scanner.RescanPath
		}
		if err := scan(ctx, dir); err != nil {
			return err
		}
		if match {
			j.startMatching(ctx)
		}
		j.syncArtistFiles(ctx)
		return nil
	}
}

// scanLoop scans on start and periodically, each time followed by afterScan.
func (j *jobs) scanLoop(ctx context.Context, cfg config.Config) {
	scan := func() {
		if err := j.scanner.Run(ctx, false); err != nil {
			if !errors.Is(err, scanner.ErrRunning) {
				j.log.Error("library scan failed", "err", err)
			}
			return
		}
		j.afterScan(ctx)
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
