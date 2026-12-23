// Package similarity builds the similarity graph: which artists and tracks
// sound alike. Sources are ListenBrainz and Last.fm (online, from outside
// the library) and the listening history of the people on this server
// (local). Radios, mixes and the "similar artists" row use the result.
//
// The job walks the artists that are due (never checked, or not for 30
// days), asks the online sources, stores the answers, and always ends with
// the local co-listening source, which needs no network. A second pass
// collects the genres of artists (MusicBrainz, Last.fm top tags) that theme
// playlists match on.
package similarity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/lastfm"
	"github.com/jeansy91/fjolka/internal/listenbrainz"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
)

// ErrRunning is returned when a run is requested while one is active.
var ErrRunning = errors.New("similarity job already running")

// Sources of similarity data, as stored in the database.
const (
	SourceListenBrainz = "listenbrainz"
	SourceLastfm       = "lastfm"
	SourceLocal        = "local"
)

const (
	// RecheckAfter is how long an artist's (or track's) similar items are
	// kept before the job asks again.
	RecheckAfter = 30 * 24 * time.Hour
	// maxFailures aborts the online part of a run after this many failures in a row.
	maxFailures = 5
	// lastfmArtistLimit and lastfmTrackLimit are the list sizes asked from Last.fm.
	lastfmArtistLimit = 100
	lastfmTrackLimit  = 50
	// maxTracksPerRun caps the Last.fm track lookups of one run.
	maxTracksPerRun = 200
	// minPlays is how often someone must have played a track (without
	// skipping) for Last.fm to be asked about it. Liked tracks count too.
	minPlays = 3

	lastfmKeySetting = "lastfm_api_key"
	// variousArtists is MusicBrainz' fixed ID for compilations.
	variousArtists = "89ad4ac3-39f7-470e-963a-56509c546377"
)

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	// ListenBrainz and Lastfm may be nil. Lastfm is only used with a key.
	ListenBrainz *listenbrainz.Client
	Lastfm       *lastfm.Client
	// MusicBrainz is asked for the genres of artists; may be nil.
	MusicBrainz *musicbrainz.Client
	// LastfmKey is the key from the environment; an admin can store another
	// one with SetLastfmKey, which wins.
	LastfmKey string
	Settings  *settings.Store
	// Online is false when online lookups are switched off; the local
	// source still runs.
	Online bool
	Log    *slog.Logger
}

// Service collects and stores the similarity graph, and runs the job.
type Service struct {
	pool      *pgxpool.Pool
	lb        *listenbrainz.Client
	lf        *lastfm.Client
	mb        *musicbrainz.Client
	envKey    string
	set       *settings.Store
	online    bool
	log       *slog.Logger
	runningAt atomic.Bool

	mu sync.Mutex
	st Status

	processed, queued, failed atomic.Int64
}

// New creates the service.
func New(o Options) *Service {
	return &Service{pool: o.Pool, lb: o.ListenBrainz, lf: o.Lastfm, mb: o.MusicBrainz, envKey: o.LastfmKey, set: o.Settings,
		online: o.Online, log: o.Log}
}

// Online reports whether online sources are enabled.
func (s *Service) Online() bool { return s.online }

// LastfmKey returns the Last.fm API key in use: the stored one, else the
// one from the environment, else "".
func (s *Service) LastfmKey(ctx context.Context) (string, error) {
	if s.set != nil {
		k, err := s.set.Get(ctx, lastfmKeySetting, "")
		if err != nil || k != "" {
			return k, err
		}
	}
	return s.envKey, nil
}

// SetLastfmKey stores the key; an empty key removes the stored one (the
// key from the environment, if any, applies again).
func (s *Service) SetLastfmKey(ctx context.Context, key string) error {
	if s.set == nil {
		return errors.New("no settings store")
	}
	return s.set.Set(ctx, lastfmKeySetting, key)
}

// LastfmConfigured reports whether a Last.fm key is available.
func (s *Service) LastfmConfigured(ctx context.Context) (bool, error) {
	k, err := s.LastfmKey(ctx)
	return k != "" && s.lf != nil, err
}

// Counts describe the similarity graph.
type Counts struct {
	// ArtistsTotal are the library artists the job looks up; ArtistsChecked
	// the ones that were looked up at least once.
	ArtistsTotal   int `json:"artistsTotal"`
	ArtistsChecked int `json:"artistsChecked"`
	// ArtistEdges and TrackEdges are the stored similar-item rows, all sources.
	ArtistEdges int `json:"artistEdges"`
	TrackEdges  int `json:"trackEdges"`
	// PopularTracks have ListenBrainz play counts.
	PopularTracks int `json:"popularTracks"`
}

// Status describes the job and the graph.
type Status struct {
	Online     bool       `json:"online"`
	Lastfm     bool       `json:"lastfm"`
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Current    string     `json:"current,omitempty"`
	Processed  int64      `json:"processed"`
	Queued     int64      `json:"queued"`
	Failed     int64      `json:"failed"`
	Error      string     `json:"error,omitempty"`
	Counts     Counts     `json:"counts"`
}

// Status returns the progress of the current or last run with the counts.
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	st.Online = s.online
	st.Running = s.runningAt.Load()
	if st.Running {
		st.Processed, st.Queued, st.Failed = s.processed.Load(), s.queued.Load(), s.failed.Load()
	}
	lf, err := s.LastfmConfigured(ctx)
	if err != nil {
		return st, err
	}
	st.Lastfm = lf
	err = s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM artists ar WHERE `+eligible(lf)+`),
		       (SELECT count(*) FROM artists ar WHERE ar.similarity_checked_at IS NOT NULL AND `+eligible(lf)+`),
		       (SELECT count(*) FROM artist_similarity),
		       (SELECT count(*) FROM track_similarity),
		       (SELECT count(*) FROM track_popularity)`).
		Scan(&st.Counts.ArtistsTotal, &st.Counts.ArtistsChecked, &st.Counts.ArtistEdges, &st.Counts.TrackEdges, &st.Counts.PopularTracks)
	return st, err
}

// Start runs the job in the background. It returns ErrRunning if a run is active.
func (s *Service) Start(ctx context.Context) error {
	if !s.runningAt.CompareAndSwap(false, true) {
		return ErrRunning
	}
	go func() {
		defer s.runningAt.Store(false)
		if err := s.run(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("similarity job failed", "err", err)
		}
	}()
	return nil
}

// Run does the job synchronously, for tests.
func (s *Service) Run(ctx context.Context) error {
	if !s.runningAt.CompareAndSwap(false, true) {
		return ErrRunning
	}
	defer s.runningAt.Store(false)
	return s.run(ctx)
}

func (s *Service) setCurrent(c string) {
	s.mu.Lock()
	s.st.Current = c
	s.mu.Unlock()
}

// eligible selects the artists the job asks online sources about: library
// artists (with tracks or albums) except "Various Artists"; without a
// MusicBrainz ID only when Last.fm can be asked by name. The artists table
// must be joined as ar.
func eligible(lastfm bool) string {
	return fmt.Sprintf(`(ar.mbid IS NOT NULL OR %t) AND ar.mbid IS DISTINCT FROM '%s'::uuid AND ar.name_key <> 'various artists'
		AND `+inLibrary("ar"), lastfm, variousArtists)
}

// inLibrary is true for artists that have tracks or albums in the library.
func inLibrary(alias string) string {
	return `(EXISTS (SELECT 1 FROM tracks t WHERE t.artist_id = ` + alias + `.id)
		OR EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ` + alias + `.id))`
}

func (s *Service) run(ctx context.Context) (err error) {
	start := time.Now()
	for _, c := range []*atomic.Int64{&s.processed, &s.queued, &s.failed} {
		c.Store(0)
	}
	s.mu.Lock()
	s.st = Status{StartedAt: &start}
	s.mu.Unlock()
	defer func() {
		end := time.Now()
		st := Status{StartedAt: &start, FinishedAt: &end, Processed: s.processed.Load(), Queued: s.queued.Load(), Failed: s.failed.Load()}
		if err != nil && ctx.Err() == nil {
			st.Error = err.Error()
		}
		s.mu.Lock()
		s.st = st
		s.mu.Unlock()
		if err == nil {
			s.log.Info("similarity job finished", "took", end.Sub(start).Round(time.Second),
				"processed", st.Processed, "failed", st.Failed)
		}
	}()

	// The online sources may fail; the local one still runs afterwards.
	var errs []error
	if s.online {
		key, kerr := s.LastfmKey(ctx)
		if kerr != nil {
			return kerr
		}
		if s.lf == nil {
			key = ""
		}
		if oerr := s.runOnline(ctx, key); oerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, oerr)
		}
		// The genres of artists (for theme playlists) are collected after the
		// similar artists, with their own due list.
		if gerr := s.runGenres(ctx, key); gerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, fmt.Errorf("artist genres: %w", gerr))
		}
	}
	s.setCurrent("")
	if lerr := s.rebuildLocal(ctx); lerr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		errs = append(errs, fmt.Errorf("local similarity: %w", lerr))
	}
	if rerr := s.resolve(ctx); rerr != nil && ctx.Err() == nil {
		errs = append(errs, fmt.Errorf("resolve library artists: %w", rerr))
	}
	return errors.Join(errs...)
}

// runOnline looks up the due artists, then the tracks.
func (s *Service) runOnline(ctx context.Context, lfKey string) error {
	artists, err := s.dueArtists(ctx, lfKey != "")
	if err != nil {
		return err
	}
	tracks, err := s.dueTracks(ctx, lfKey != "")
	if err != nil {
		return err
	}
	s.queued.Store(int64(len(artists) + len(tracks)))
	if len(artists)+len(tracks) == 0 {
		return nil
	}
	s.log.Info("similarity job started", "artists", len(artists), "tracks", len(tracks))

	fails, noPop := 0, false
	for _, a := range artists {
		s.setCurrent(a.name)
		err := s.processArtist(ctx, a, lfKey, &noPop)
		s.processed.Add(1)
		if err == nil {
			fails = 0
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, lastfm.ErrBadKey) {
			return err
		}
		s.failed.Add(1)
		fails++
		s.log.Warn("similar artists lookup failed", "artist", a.name, "err", err)
		if fails >= maxFailures {
			return fmt.Errorf("giving up after %d failed artists in a row: %w", maxFailures, err)
		}
	}

	if lfKey == "" || len(tracks) == 0 {
		return nil
	}
	m := newTrackMatcher(s.pool)
	fails = 0
	for _, t := range tracks {
		s.setCurrent(t.artist + " - " + t.title)
		err := s.processTrack(ctx, t, lfKey, m)
		s.processed.Add(1)
		if err == nil {
			fails = 0
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, lastfm.ErrBadKey) {
			return err
		}
		s.failed.Add(1)
		fails++
		s.log.Warn("similar tracks lookup failed", "track", t.title, "artist", t.artist, "err", err)
		if fails >= maxFailures {
			return fmt.Errorf("giving up after %d failed tracks in a row: %w", maxFailures, err)
		}
	}
	return nil
}
