// Package discovery builds radios from the similarity graph and the
// listening history of one person: seed, candidates, scoring, sequencing.
//
// It only reads the database. The graph (artist_similarity,
// track_similarity, track_popularity) is filled by package similarity; with
// an empty graph the radio falls back to genre, decade and the person's own
// favourites, so it works on a fresh install.
package discovery

import (
	"context"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
)

// Seed kinds.
const (
	KindTrack  = "track"
	KindArtist = "artist"
	// KindCluster is the internal seed of a mix: several artists at once.
	KindCluster = "cluster"
)

// Reason codes: why a track is in the radio.
const (
	ReasonSeed          = "seed"           // the song the radio started from
	ReasonSimilarTrack  = "similar_track"  // played like the seed song
	ReasonSimilarArtist = "similar_artist" // artist similar to ArtistName
	ReasonSameArtist    = "same_artist"    // by the seed artist
	ReasonCoListened    = "co_listened"    // people here listen to both
	ReasonLiked         = "liked"          // you liked it
	ReasonOftenPlayed   = "often_played"   // you play it a lot
	ReasonNewToYou      = "new_to_you"     // never played by you
	ReasonDeepCut       = "deep_cut"       // rarely played on ListenBrainz
	ReasonGenre         = "genre"          // same genre
	ReasonFetched       = "fetched"        // loaded for you lately; ArtistName is the artist it is similar to, if known
	ReasonLibrary       = "library"        // filler: nothing more specific known
)

// Limits of Options.Limit.
const (
	DefaultLimit = 20
	MaxLimit     = 50
	// MaxRange is the last stop of the discovery range (0 favourites .. 4 uncharted).
	MaxRange = 4
)

// Seed is what a radio starts from.
type Seed struct {
	Kind string // KindTrack or KindArtist
	ID   int64
}

// Options of one radio request.
type Options struct {
	// Range is the discovery range, 0 (favourites) to 4 (uncharted).
	Range int
	// Exclude are tracks that were already queued or played, oldest first.
	Exclude []int64
	// Limit is the number of tracks, default 20, at most 50.
	Limit int
	// After is the track the batch continues after (optional); together with
	// the end of Exclude it keeps artists apart across batches.
	After int64
}

// Reason explains a pick. Which fields are set depends on Code.
type Reason struct {
	Code       string `json:"code"`
	ArtistID   int64  `json:"artistId,omitempty"`
	ArtistName string `json:"artistName,omitempty"`
	TrackID    int64  `json:"trackId,omitempty"`
	TrackTitle string `json:"trackTitle,omitempty"`
	Genre      string `json:"genre,omitempty"`
}

// Pick is a track of the radio with the reason for it.
type Pick struct {
	Track  library.Track `json:"track"`
	Reason Reason        `json:"reason"`
}

// SeedInfo describes a seed for clients.
type SeedInfo struct {
	Kind       string `json:"kind"`
	ID         int64  `json:"id"`
	Title      string `json:"title,omitempty"` // tracks
	Name       string `json:"name,omitempty"`  // artists
	ArtistID   int64  `json:"artistId"`
	ArtistName string `json:"artistName"`
}

// Context is the play context of a radio ("radio:track:12"); plays reported
// with it let the radio adapt to skips.
func (s Seed) Context() string { return "radio:" + s.Kind + ":" + strconv.FormatInt(s.ID, 10) }

// Engine creates radios and stations.
type Engine struct {
	pool *pgxpool.Pool
	lib  *library.Library
	// jitter returns a random number in [0, 1); tests replace it.
	jitter func() float64
	// now is the clock of the mixes (tests move it to the next day).
	now func() time.Time
	// mixLocks serialise the generation of mixes per person.
	mixMu    sync.Mutex
	mixLocks map[int64]*sync.Mutex
	// themeMu guards themeLocks (one generation per person at a time),
	// forYouEmpty (people for whom no ready-made theme playlist could be made
	// today) and vocabCache (the genre vocabulary of the library).
	themeMu     sync.Mutex
	themeLocks  map[int64]*sync.Mutex
	forYouEmpty map[int64]forYouMark
	vocabMu     sync.Mutex
	vocabCache  *vocab
	// statsMu guards statsCache, the genre frequencies of the library.
	statsMu    sync.Mutex
	statsCache *genreStats
}

func New(pool *pgxpool.Pool, lib *library.Library) *Engine {
	return &Engine{pool: pool, lib: lib, jitter: rand.Float64, now: time.Now, mixLocks: map[int64]*sync.Mutex{},
		themeLocks: map[int64]*sync.Mutex{}, forYouEmpty: map[int64]forYouMark{}}
}

// SetJitter replaces the source of randomness (tests use a constant).
func (e *Engine) SetJitter(f func() float64) { e.jitter = f }

// SetClock replaces the clock of the mixes (tests move it to the next day).
func (e *Engine) SetClock(f func() time.Time) { e.now = f }

// Describe looks up a seed; unknown seeds give library.ErrNotFound.
func (e *Engine) Describe(ctx context.Context, seed Seed) (SeedInfo, error) {
	sc, err := e.resolve(ctx, 0, seed)
	if err != nil {
		return SeedInfo{}, err
	}
	return sc.info, nil
}

// Radio returns the next batch of a radio for the user.
func (e *Engine) Radio(ctx context.Context, userID int64, seed Seed, o Options) ([]Pick, error) {
	o.Range = min(max(o.Range, 0), MaxRange)
	if o.Limit <= 0 {
		o.Limit = DefaultLimit
	}
	o.Limit = min(o.Limit, MaxLimit)

	sc, err := e.resolve(ctx, userID, seed)
	if err != nil {
		return nil, err
	}
	cands, err := e.candidates(ctx, userID, sc, o)
	if err != nil {
		return nil, err
	}
	if err := e.score(ctx, userID, sc, o, cands); err != nil {
		return nil, err
	}
	hist, err := e.recentArtists(ctx, o)
	if err != nil {
		return nil, err
	}
	order := e.sequence(sc, o, hist, pool{cands: values(cands), quota: o.Limit, raw: true})
	return e.picks(ctx, userID, sc, o, order)
}

// recentArtists returns the artists (see cand.artists) of the last tracks
// before the batch, oldest first: the end of o.Exclude, which clients send in playback order,
// and o.After.
func (e *Engine) recentArtists(ctx context.Context, o Options) ([][]int64, error) {
	ids := slices.Clone(o.Exclude[max(0, len(o.Exclude)-(artistGap-1)):])
	if o.After > 0 && (len(ids) == 0 || ids[len(ids)-1] != o.After) {
		ids = append(ids, o.After)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, ar.credit_ids
		  FROM unnest($1::bigint[]) WITH ORDINALITY AS u(id, ord)
		  JOIN tracks t ON t.id = u.id
		  JOIN artists ar ON ar.id = t.artist_id
		 ORDER BY u.ord`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) ([]int64, error) {
		c := &cand{}
		err := row.Scan(&c.artistID, &c.credits)
		return c.artists(), err
	})
}

func values(cands map[int64]*cand) []*cand {
	return slices.Collect(maps.Values(cands))
}

// picks loads the tracks and builds the reasons.
func (e *Engine) picks(ctx context.Context, userID int64, sc *seedCtx, o Options, order []*cand) ([]Pick, error) {
	ids := make([]int64, len(order))
	for i, c := range order {
		ids[i] = c.id
	}
	tracks, err := e.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]library.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	names, err := e.names(ctx, order, sc)
	if err != nil {
		return nil, err
	}
	out := make([]Pick, 0, len(order))
	for _, c := range order {
		t, ok := byID[c.id]
		if !ok {
			continue // deleted meanwhile
		}
		out = append(out, Pick{Track: t, Reason: reasonFor(c, sc, o.Range, names)})
	}
	return out, nil
}

// lookups holds the names reasons refer to.
type lookups struct {
	artists map[int64]string
	tracks  map[int64]string
}

func (e *Engine) names(ctx context.Context, order []*cand, sc *seedCtx) (lookups, error) {
	l := lookups{artists: map[int64]string{sc.artistID: sc.artistName}, tracks: map[int64]string{}}
	for id, title := range sc.trackTitles {
		l.tracks[id] = title
	}
	var aids, tids []int64
	for _, c := range order {
		if c.via != 0 {
			if _, ok := l.artists[c.via]; !ok {
				aids = append(aids, c.via)
			}
		}
		if c.secVia != 0 {
			if _, ok := l.artists[c.secVia]; !ok {
				aids = append(aids, c.secVia)
			}
		}
		if c.trackVia != 0 {
			if _, ok := l.tracks[c.trackVia]; !ok {
				tids = append(tids, c.trackVia)
			}
		}
	}
	if len(aids) > 0 {
		rows, err := e.pool.Query(ctx, `SELECT id, name FROM artists WHERE id = ANY($1)`, aids)
		if err != nil {
			return l, err
		}
		for rows.Next() {
			var id int64
			var n string
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return l, err
			}
			l.artists[id] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return l, err
		}
	}
	if len(tids) > 0 {
		rows, err := e.pool.Query(ctx, `SELECT id, title FROM tracks WHERE id = ANY($1)`, tids)
		if err != nil {
			return l, err
		}
		for rows.Next() {
			var id int64
			var n string
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return l, err
			}
			l.tracks[id] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return l, err
		}
	}
	return l, nil
}

// reasonFor picks the most informative reason. What the person asked for
// (the range) decides whether their own history or the relation to the seed
// comes first.
func reasonFor(c *cand, sc *seedCtx, rng int, n lookups) Reason {
	if sc.kind == KindCluster {
		return clusterReason(c, sc, rng, n)
	}
	if c.isSeed {
		return Reason{Code: ReasonSeed}
	}
	if c.fresh != nil && c.plays == 0 {
		return Reason{Code: ReasonFetched, ArtistName: c.fresh.via}
	}
	if c.sameArtist {
		return Reason{Code: ReasonSameArtist, ArtistID: sc.artistID, ArtistName: sc.artistName}
	}
	switch {
	case rng <= 1 && c.liked:
		return Reason{Code: ReasonLiked}
	case rng <= 1 && c.plays >= 5:
		return Reason{Code: ReasonOftenPlayed}
	case rng >= 3 && c.listens != nil && *c.listens < deepCutListens && c.plays == 0:
		return Reason{Code: ReasonDeepCut}
	}
	if c.trackExt >= 0.3 {
		return Reason{Code: ReasonSimilarTrack, TrackID: c.trackVia, TrackTitle: n.tracks[c.trackVia]}
	}
	if c.trackLocal >= 0.3 {
		return Reason{Code: ReasonCoListened, TrackID: c.trackVia, TrackTitle: n.tracks[c.trackVia]}
	}
	if c.artExt >= 0.2 {
		return Reason{Code: ReasonSimilarArtist, ArtistID: sc.artistID, ArtistName: sc.artistName}
	}
	if c.artLocal >= 0.2 {
		return Reason{Code: ReasonCoListened, ArtistID: sc.artistID, ArtistName: sc.artistName}
	}
	if c.second > 0 {
		return Reason{Code: ReasonSimilarArtist, ArtistID: c.secVia, ArtistName: n.artists[c.secVia]}
	}
	switch {
	case c.liked:
		return Reason{Code: ReasonLiked}
	case c.genreMatch:
		return Reason{Code: ReasonGenre, Genre: sc.genreLabel}
	case c.plays == 0:
		return Reason{Code: ReasonNewToYou}
	case c.plays >= 3:
		return Reason{Code: ReasonOftenPlayed}
	}
	return Reason{Code: ReasonLibrary}
}

// deepCutListens: a recording with fewer ListenBrainz listens than this
// counts as rarely played.
const deepCutListens = 20000
