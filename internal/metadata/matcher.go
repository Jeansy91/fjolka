// Package metadata fills in MusicBrainz IDs that the tags didn't provide.
//
// A background job looks at albums and artists without an ID, searches
// MusicBrainz, and accepts only confident matches (see the thresholds in
// match.go). For a matched release it fetches the track list once and stores
// recording and release track IDs, plus artist IDs from single-artist
// credits. IDs from the tags are never overwritten; every ID records its
// source ('tags', 'matched' or 'manual').
package metadata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/job"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

var (
	// ErrRunning is returned when a run is requested while one is active.
	ErrRunning = errors.New("metadata matching already running")
	// ErrOffline is returned when online lookups are switched off.
	ErrOffline = errors.New("online metadata lookups are disabled")
)

const (
	// RetryAfter is how long "nothing found" is remembered.
	RetryAfter = 30 * 24 * time.Hour
	// batchSize is how many entities are fetched from the database at once.
	batchSize = 50
	// maxFailures aborts a run after this many failed lookups in a row
	// (server down, no network), so it doesn't grind through the library.
	maxFailures = 5
	// searchLimit is the number of search results looked at.
	searchLimit = 25
)

// Options for a run.
type Options struct {
	// RetryUnmatched also looks again at entities marked unmatched less than
	// RetryAfter ago.
	RetryUnmatched bool
}

// Counts are the entities by matching state.
type Counts struct {
	Total     int `json:"total"`
	Matched   int `json:"matched"`
	Unmatched int `json:"unmatched"`
	Pending   int `json:"pending"`
}

// Status describes the matcher: configuration, the current or last run and
// how much of the library is matched.
type Status struct {
	// Online is false when lookups are switched off.
	Online     bool       `json:"online"`
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Phase is "albums" or "artists" while running.
	Phase string `json:"phase,omitempty"`
	// Current is the album or artist being looked at.
	Current string `json:"current,omitempty"`
	// Processed and Queued count the entities of this run.
	Processed int64 `json:"processed"`
	Queued    int64 `json:"queued"`
	// Matched, Unmatched and Failed count the outcomes of this run.
	Matched   int64  `json:"matchedNow"`
	Unmatched int64  `json:"unmatchedNow"`
	Failed    int64  `json:"failed"`
	Error     string `json:"error,omitempty"`
	Albums    Counts `json:"albums"`
	Artists   Counts `json:"artists"`
}

// Matcher runs the matching job. Create it with New.
type Matcher struct {
	pool   *pgxpool.Pool
	mb     *musicbrainz.Client
	online bool
	log    *slog.Logger

	runner job.Runner
	mu     sync.Mutex
	st     Status
	after  func(context.Context)

	processed, queued, matched, unmatched, failed atomic.Int64
}

// New creates the matcher. With online false it never contacts MusicBrainz.
func New(pool *pgxpool.Pool, mb *musicbrainz.Client, online bool, log *slog.Logger) *Matcher {
	return &Matcher{pool: pool, mb: mb, online: online, log: log}
}

// OnFinish sets a function that Start calls in the background after every
// run that ended without error, for follow-up jobs such as artwork. Set it
// before the first Start.
func (m *Matcher) OnFinish(fn func(context.Context)) { m.after = fn }

// Status returns the progress of the current or last run together with the
// counts from the database.
func (m *Matcher) Status(ctx context.Context) (Status, error) {
	m.mu.Lock()
	st := m.st
	m.mu.Unlock()
	st.Online = m.online
	st.Running = m.runner.Running()
	if st.Running {
		st.Processed, st.Queued = m.processed.Load(), m.queued.Load()
		st.Matched, st.Unmatched, st.Failed = m.matched.Load(), m.unmatched.Load(), m.failed.Load()
	}
	var err error
	if st.Albums, err = m.counts(ctx, "albums"); err != nil {
		return st, err
	}
	st.Artists, err = m.counts(ctx, "artists")
	return st, err
}

func (m *Matcher) counts(ctx context.Context, table string) (c Counts, err error) {
	err = m.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE mb_status = 'matched'),
		       count(*) FILTER (WHERE mb_status = 'unmatched'),
		       count(*) FILTER (WHERE mb_status = 'pending')
		  FROM `+table).Scan(&c.Total, &c.Matched, &c.Unmatched, &c.Pending)
	return c, err
}

// Start runs the matcher in the background. It returns ErrRunning if a run is
// active and ErrOffline if online lookups are disabled.
func (m *Matcher) Start(ctx context.Context, o Options) error {
	if !m.online {
		return ErrOffline
	}
	return m.runner.Start(ErrRunning, func() func() {
		err := m.run(ctx, o)
		return func() {
			if err != nil {
				if ctx.Err() == nil {
					m.log.Error("metadata matching failed", "err", err)
				}
				return
			}
			if m.after != nil && ctx.Err() == nil {
				m.after(ctx)
			}
		}
	})
}

// Run matches synchronously, for tests.
func (m *Matcher) Run(ctx context.Context, o Options) error {
	if !m.online {
		return ErrOffline
	}
	return m.runner.Run(ErrRunning, func() error { return m.run(ctx, o) })
}

func (m *Matcher) setPhase(phase, current string) {
	m.mu.Lock()
	m.st.Phase, m.st.Current = phase, current
	m.mu.Unlock()
}

func (m *Matcher) run(ctx context.Context, o Options) (err error) {
	start := time.Now()
	for _, c := range []*atomic.Int64{&m.processed, &m.queued, &m.matched, &m.unmatched, &m.failed} {
		c.Store(0)
	}
	m.mu.Lock()
	m.st = Status{StartedAt: &start}
	m.mu.Unlock()
	defer func() {
		end := time.Now()
		st := Status{
			StartedAt: &start, FinishedAt: &end, Processed: m.processed.Load(), Queued: m.queued.Load(),
			Matched: m.matched.Load(), Unmatched: m.unmatched.Load(), Failed: m.failed.Load(),
		}
		if err != nil && ctx.Err() == nil {
			st.Error = err.Error()
		}
		m.mu.Lock()
		m.st = st
		m.mu.Unlock()
		if err == nil {
			m.log.Info("metadata matching finished", "took", end.Sub(start).Round(time.Second),
				"processed", st.Processed, "matched", st.Matched, "unmatched", st.Unmatched, "failed", st.Failed)
		}
	}()
	// New IDs can show that two rows are one artist.
	defer func() {
		if ctx.Err() == nil {
			err = errors.Join(err, artistnames.Reconcile(ctx, m.pool))
		}
	}()

	todo, err := m.todo(ctx, o)
	if err != nil {
		return err
	}
	m.queued.Store(todo)
	if todo == 0 {
		return nil
	}
	m.log.Info("metadata matching started", "queued", todo, "retryUnmatched", o.RetryUnmatched)

	if err := m.albums(ctx, o); err != nil {
		return err
	}
	return m.artists(ctx, o)
}

// todo counts the entities this run will look at.
func (m *Matcher) todo(ctx context.Context, o Options) (n int64, err error) {
	err = m.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM albums WHERE `+dueSQL("albums", "$1")+`)
		     + (SELECT count(*) FROM artists WHERE mbid IS NULL AND `+dueSQL("artists", "$1")+`)`,
		o.RetryUnmatched).Scan(&n)
	return n, err
}

// dueSQL selects rows that are pending, or unmatched long enough ago (or
// whenever retry is set).
func dueSQL(table, retry string) string {
	return fmt.Sprintf(`(%[1]s.mb_status = 'pending' OR (%[1]s.mb_status = 'unmatched' AND
		(%[2]s OR %[1]s.mb_checked_at IS NULL OR %[1]s.mb_checked_at < now() - interval '%[3]d seconds')))`,
		table, retry, int(RetryAfter.Seconds()))
}

// failures tracks lookups that failed in a row.
type failures int

func (m *Matcher) handle(ctx context.Context, f *failures, what string, err error) error {
	if err == nil {
		*f = 0
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.failed.Add(1)
	*f++
	m.log.Warn("metadata lookup failed", "what", what, "err", err)
	if int(*f) >= maxFailures {
		return fmt.Errorf("giving up after %d failed lookups in a row: %w", maxFailures, err)
	}
	return nil
}

type albumRow struct {
	id          int64
	title       string
	artistID    int64
	artist      string
	year        int
	tracks      int
	mbid, rg    string
	mbSource    string
	needsLookup bool
}

func (m *Matcher) albums(ctx context.Context, o Options) error {
	m.setPhase("albums", "")
	var fails failures
	var last int64
	for {
		rows, err := m.pool.Query(ctx, `
			SELECT al.id, al.title, ar.id, ar.name, coalesce(al.year, 0), al.track_count,
			       coalesce(al.mbid::text, ''), coalesce(al.release_group_mbid::text, ''), coalesce(al.mb_source, ''),
			       al.mbid IS NULL OR al.release_group_mbid IS NULL
			       OR EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = al.id
			                   AND (t.mbid IS NULL OR t.release_track_mbid IS NULL))
			  FROM albums al JOIN artists ar ON ar.id = coalesce(al.credited_artist_id, al.artist_id)
			 WHERE al.id > $1 AND `+dueSQL("al", "$2")+`
			 ORDER BY al.id LIMIT $3`, last, o.RetryUnmatched, batchSize)
		if err != nil {
			return err
		}
		var batch []albumRow
		for rows.Next() {
			var a albumRow
			if err := rows.Scan(&a.id, &a.title, &a.artistID, &a.artist, &a.year, &a.tracks,
				&a.mbid, &a.rg, &a.mbSource, &a.needsLookup); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, a := range batch {
			last = a.id
			m.setPhase("albums", a.artist+" – "+a.title)
			err := m.album(ctx, a)
			m.processed.Add(1)
			if err := m.handle(ctx, &fails, a.artist+" – "+a.title, err); err != nil {
				return err
			}
			if n := m.processed.Load(); n%100 == 0 {
				m.log.Info("metadata matching progress", "done", n, "of", m.queued.Load(),
					"matched", m.matched.Load(), "unmatched", m.unmatched.Load())
			}
		}
	}
}

// album matches one album (when it has no ID yet) and then fetches the
// release once for its release group, track IDs and artist IDs.
func (m *Matcher) album(ctx context.Context, a albumRow) error {
	score := -1.0
	if a.mbid == "" {
		if IsUnknown(a.title) {
			return m.markAlbum(ctx, a.id, "unmatched")
		}
		best, ok, err := m.searchAlbum(ctx, a)
		if err != nil {
			return err
		}
		if !ok {
			m.unmatched.Add(1)
			return m.markAlbum(ctx, a.id, "unmatched")
		}
		a.mbid, a.rg, score = best.Release.ID, best.Release.ReleaseGroup.ID, best.Total
		// Keep the match even if the lookup below fails; the next run
		// continues with the lookup.
		if _, err := m.pool.Exec(ctx, `
			UPDATE albums SET mbid = $2::uuid, release_group_mbid = nullif($3, '')::uuid,
			       mb_source = 'matched', mb_status = 'pending', mb_score = $4, mb_checked_at = now()
			 WHERE id = $1 AND mbid IS NULL`, a.id, a.mbid, a.rg, score); err != nil {
			return err
		}
		m.matched.Add(1)
		a.needsLookup = true
	}
	if !a.needsLookup {
		return m.markAlbum(ctx, a.id, "matched")
	}
	rel, err := m.mb.Release(ctx, a.mbid)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		// An ID from the tags that MusicBrainz doesn't have (any more).
		return m.markAlbum(ctx, a.id, "matched")
	}
	if err != nil {
		return err
	}
	return m.applyRelease(ctx, a, rel, score)
}

// searchAlbum asks MusicBrainz for the album and picks the best release.
func (m *Matcher) searchAlbum(ctx context.Context, a albumRow) (Candidate, bool, error) {
	info := Album{Title: a.title, Artist: a.artist, Year: a.year, Tracks: a.tracks}
	titles := []string{a.title}
	if s := stripEdition(a.title); s != a.title {
		titles = append(titles, s)
	}
	for _, title := range titles {
		q := "release:" + musicbrainz.Quote(title)
		if !info.Various() {
			q += " AND artist:" + musicbrainz.Quote(a.artist)
		}
		releases, err := m.mb.SearchReleases(ctx, q, searchLimit)
		if err != nil {
			return Candidate{}, false, err
		}
		if best, ok := BestRelease(info, releases); ok {
			return best, true, nil
		}
	}
	return Candidate{}, false, nil
}

func (m *Matcher) markAlbum(ctx context.Context, id int64, status string) error {
	_, err := m.pool.Exec(ctx, `UPDATE albums SET mb_status = $2, mb_checked_at = now() WHERE id = $1`, id, status)
	return err
}

// applyRelease stores the result of a release lookup. matchScore is the
// score of the match, or negative for an ID that came from the tags.
func (m *Matcher) applyRelease(ctx context.Context, a albumRow, rel *musicbrainz.Release, matchScore float64) error {
	rows, err := m.pool.Query(ctx, `
		SELECT t.id, t.title, ar.name, ar.id, coalesce(t.disc_no, 0), coalesce(t.track_no, 0)
		  FROM tracks t JOIN artists ar ON ar.id = coalesce(t.credited_artist_id, t.artist_id)
		 WHERE t.album_id = $1`, a.id)
	if err != nil {
		return err
	}
	var local []LocalTrack
	for rows.Next() {
		var t LocalTrack
		if err := rows.Scan(&t.ID, &t.Title, &t.Artist, &t.ArtistID, &t.DiscNo, &t.TrackNo); err != nil {
			rows.Close()
			return err
		}
		local = append(local, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	matches := MapTracks(local, rel)
	ids, recs, rts := make([]int64, len(matches)), make([]string, len(matches)), make([]string, len(matches))
	for i, tm := range matches {
		ids[i], recs[i], rts[i] = tm.TrackID, tm.Recording, tm.ReleaseTrack
	}
	artistScore := matchScore
	if artistScore < 0 {
		artistScore = 1
	}
	artists := m.artistsFromCredits(a, local, matches, rel)

	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		UPDATE albums SET release_group_mbid = coalesce(release_group_mbid, nullif($2, '')::uuid),
		       mb_status = 'matched', mb_checked_at = now()
		 WHERE id = $1`, a.id, rel.ReleaseGroup.ID); err != nil {
		return err
	}
	if len(matches) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE tracks t
			   SET mbid = coalesce(t.mbid, nullif(u.rec, '')::uuid),
			       release_track_mbid = coalesce(t.release_track_mbid, nullif(u.rt, '')::uuid),
			       mb_source = coalesce(t.mb_source, 'matched')
			  FROM unnest($1::bigint[], $2::text[], $3::text[]) AS u(id, rec, rt)
			 WHERE t.id = u.id AND (t.mbid IS NULL OR t.release_track_mbid IS NULL)`, ids, recs, rts); err != nil {
			return err
		}
	}
	for artistID, mbid := range artists {
		if err := setArtist(ctx, tx, artistID, mbid, artistScore); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// artistsFromCredits finds artist IDs for the album artist and the track
// artists of the album. Only credits naming a single artist whose name
// agrees with the library's are used.
func (m *Matcher) artistsFromCredits(a albumRow, local []LocalTrack, matches []TrackMatch, rel *musicbrainz.Release) map[int64]string {
	out := map[int64]string{}
	use := func(artistID int64, name string, cs []musicbrainz.Credit) {
		if _, done := out[artistID]; done {
			return
		}
		c, ok := SingleCredit(cs)
		if !ok {
			return
		}
		if IsVarious(name) {
			if c.Artist.ID == musicbrainz.VariousArtistsID {
				out[artistID] = c.Artist.ID
			}
			return
		}
		if IsUnknown(name) {
			return
		}
		if creditSimilarity(name, cs) >= minCreditName {
			out[artistID] = c.Artist.ID
		}
	}
	use(a.artistID, a.artist, rel.ArtistCredit)
	byID := make(map[int64]LocalTrack, len(local))
	for _, t := range local {
		byID[t.ID] = t
	}
	for _, tm := range matches {
		t := byID[tm.TrackID]
		cs := tm.Track.ArtistCredit
		if len(cs) == 0 {
			cs = tm.Track.Recording.ArtistCredit
		}
		if len(cs) == 0 {
			cs = rel.ArtistCredit
		}
		use(t.ArtistID, t.Artist, cs)
	}
	return out
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// setArtist stores a matched artist ID unless the artist already has one.
func setArtist(ctx context.Context, db execer, id int64, mbid string, score float64) error {
	_, err := db.Exec(ctx, `
		UPDATE artists SET mbid = $2::uuid, mb_source = 'matched', mb_status = 'matched',
		       mb_score = $3, mb_checked_at = now()
		 WHERE id = $1 AND mbid IS NULL`, id, mbid, score)
	return err
}

// artists looks up artists that still have no ID and no matched album.
func (m *Matcher) artists(ctx context.Context, o Options) error {
	m.setPhase("artists", "")
	// The albums of these artists are matched, so their IDs were taken from
	// the credits where possible; searching by name wouldn't add much.
	if _, err := m.pool.Exec(ctx, `
		UPDATE artists ar SET mb_status = 'unmatched', mb_checked_at = now()
		 WHERE ar.mbid IS NULL AND ar.mb_status = 'pending'
		   AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id AND al.mb_status = 'matched')`); err != nil {
		return err
	}
	var fails failures
	var last int64
	for {
		rows, err := m.pool.Query(ctx, `
			SELECT ar.id, ar.name FROM artists ar
			 WHERE ar.id > $1 AND ar.mbid IS NULL AND `+dueSQL("ar", "$2")+`
			   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id AND al.mb_status = 'matched')
			 ORDER BY ar.id LIMIT $3`, last, o.RetryUnmatched, batchSize)
		if err != nil {
			return err
		}
		type row struct {
			id   int64
			name string
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.name); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, r := range batch {
			last = r.id
			m.setPhase("artists", r.name)
			err := m.artist(ctx, r.id, r.name)
			m.processed.Add(1)
			if err := m.handle(ctx, &fails, r.name, err); err != nil {
				return err
			}
		}
	}
}

func (m *Matcher) artist(ctx context.Context, id int64, name string) error {
	if IsVarious(name) {
		m.matched.Add(1)
		return setArtist(ctx, m.pool, id, musicbrainz.VariousArtistsID, 1)
	}
	if IsUnknown(name) {
		return m.markArtist(ctx, id)
	}
	found, err := m.mb.SearchArtists(ctx, "artist:"+musicbrainz.Quote(name), 5)
	if err != nil {
		return err
	}
	best, ok := BestArtist(name, found)
	if !ok {
		m.unmatched.Add(1)
		return m.markArtist(ctx, id)
	}
	m.matched.Add(1)
	return setArtist(ctx, m.pool, id, best.ID, float64(best.Score)/100)
}

func (m *Matcher) markArtist(ctx context.Context, id int64) error {
	_, err := m.pool.Exec(ctx, `UPDATE artists SET mb_status = 'unmatched', mb_checked_at = now() WHERE id = $1 AND mbid IS NULL`, id)
	return err
}
