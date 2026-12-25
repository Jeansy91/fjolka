package playlistimport

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// idleInterval is how often the job wakes up with nothing to do; a new
	// import, a switch or an imported album wakes it earlier.
	idleInterval = 10 * time.Minute
	// mbDownWait is the pause after MusicBrainz didn't answer.
	mbDownWait = 5 * time.Minute
	// busyWait separates two batches of lookups; the MusicBrainz client paces the requests itself.
	busyWait = time.Second
	// syncRetry is when a failed read of the source is tried again.
	syncRetry = 2 * time.Hour
)

// Run is the background job. It works through what waits in the database
// (songs to look up, albums to load, arrivals to put in place, sources to read
// again), so a restart loses nothing. It returns when ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		wait := s.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// RunOnce does one round of work and returns how long to wait before the next.
func (s *Service) RunOnce(ctx context.Context) time.Duration {
	wait := idleInterval
	// Looking at all unresolved songs by name again is for when the library
	// changed; once a day and at start in any case, never more often than deepEvery.
	deep := s.deep.Load() || s.lastDeep.IsZero() || s.now().Sub(s.lastDeep) >= 24*time.Hour
	if deep && !s.lastDeep.IsZero() && s.now().Sub(s.lastDeep) < s.deepEvery {
		deep = false
		wait = min(wait, max(s.deepEvery-s.now().Sub(s.lastDeep), time.Second))
	}
	if deep {
		s.deep.Store(false)
		s.lastDeep = s.now()
	}
	if err := s.resolveArrivals(ctx, deep); err != nil && ctx.Err() == nil {
		s.log.Warn("playlist import: put arrived songs in place", "err", logsafe.Err(err))
	}
	if n, down, err := s.resolveTitles(ctx); err != nil {
		if ctx.Err() == nil {
			s.log.Warn("playlist import: look up titles", "err", logsafe.Err(err))
		}
	} else if down {
		wait = min(wait, mbDownWait)
	} else if n > 0 {
		wait = busyWait
	}
	n, down, err := s.lookupPending(ctx)
	switch {
	case err != nil:
		if ctx.Err() == nil {
			s.log.Warn("playlist import: look up songs", "err", logsafe.Err(err))
		}
		wait = min(wait, mbDownWait)
	case down:
		wait = min(wait, mbDownWait)
	case n > 0:
		wait = busyWait
		if err := s.resolveArrivals(ctx, false); err != nil && ctx.Err() == nil { // matches of this batch
			s.log.Warn("playlist import: put found songs in place", "err", logsafe.Err(err))
		}
	}
	if err := s.fetchMissing(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("playlist import: load missing albums", "err", logsafe.Err(err))
	}
	if s.now().Sub(s.lastClean) >= time.Hour {
		s.lastClean = s.now()
		if _, err := s.pool.Exec(ctx, `DELETE FROM import_archives WHERE uploaded_at < $1`, s.now().Add(-archiveTTL)); err != nil && ctx.Err() == nil {
			s.log.Warn("playlist import: remove old uploads", "err", logsafe.Err(err))
		}
	}
	did, err := s.syncNext(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("playlist import: read source again", "err", logsafe.Err(err))
	}
	if did {
		wait = min(wait, busyWait)
	} else if next, err := s.nextSyncIn(ctx); err == nil && next > 0 {
		wait = min(wait, next)
	}
	return max(wait, time.Second)
}

// pendingRow is a song that waits for its lookup.
type pendingRow struct {
	importID int64
	position int
	attempts int
	track    SourceTrack
}

// lookupPending looks up a batch of pending songs. It reports how many it
// settled and whether MusicBrainz was down.
func (s *Service) lookupPending(ctx context.Context) (int, bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT import_id, position, title, artists, album, isrc, duration_ms, explicit, external_id, attempts
		  FROM playlist_import_tracks WHERE status = 'pending' ORDER BY import_id, position LIMIT $1`, s.lookupBatch)
	if err != nil {
		return 0, false, err
	}
	var batch []pendingRow
	for rows.Next() {
		var p pendingRow
		var attempts int16
		if err := rows.Scan(&p.importID, &p.position, &p.track.Title, &p.track.Artists, &p.track.Album, &p.track.ISRC, &p.track.DurationMs,
			&p.track.Explicit, &p.track.ExternalID, &attempts); err != nil {
			rows.Close()
			return 0, false, err
		}
		p.attempts = int(attempts)
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	done := 0
	for _, p := range batch {
		if ctx.Err() != nil {
			return done, false, ctx.Err()
		}
		o, err := s.resolveTrack(ctx, p.track)
		if errors.Is(err, errMBDown) {
			if p.attempts+1 >= maxAttempts {
				err = s.setOutcome(ctx, p.importID, p.position, outcome{status: StatusNotFound}, StatusPending)
			} else {
				_, err = s.pool.Exec(ctx, `UPDATE playlist_import_tracks SET attempts = attempts + 1 WHERE import_id = $1 AND position = $2`, p.importID, p.position)
			}
			return done, true, err
		}
		if err != nil {
			return done, false, err
		}
		if err := s.setOutcome(ctx, p.importID, p.position, o, StatusPending); err != nil {
			return done, false, err
		}
		done++
	}
	return done, false, nil
}

// setOutcome stores what a lookup found, if the row still has the state it had.
func (s *Service) setOutcome(ctx context.Context, importID int64, position int, o outcome, from string) error {
	var song *int64
	if o.songID != 0 {
		song = &o.songID
	}
	var rec, group, artistMBID *string
	var title, artist, typ, date string
	if o.recording != "" {
		rec = &o.recording
	}
	if g := o.group; g != nil {
		group, title, artist, typ, date = &g.MBID, g.Title, g.Artist, g.PrimaryType, g.FirstReleaseDate
		artistMBID = g.ArtistMBID
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks
		   SET status = $4, song_id = $5, recording_mbid = $6::uuid, release_group_mbid = $7::uuid, rg_title = $8, rg_artist = $9,
		       rg_artist_mbid = $10::uuid, rg_type = $11, rg_date = $12, inserted = false, attempts = 0
		 WHERE import_id = $1 AND position = $2 AND status = $3`,
		importID, position, from, o.status, song, rec, group, title, artist, artistMBID, typ, date)
	return err
}

// resolveArrivals puts songs in their place: songs whose album is in the
// library now (or that are found by name, with deep), then every matched
// song that is not in its playlist yet.
func (s *Service) resolveArrivals(ctx context.Context, deep bool) error {
	if err := s.matchArrivedAlbums(ctx); err != nil {
		return err
	}
	if err := s.syncWanted(ctx); err != nil {
		return err
	}
	if deep {
		if err := s.rematch(ctx); err != nil {
			return err
		}
	}
	if err := s.likeMatched(ctx); err != nil {
		return err
	}
	return s.insertMatched(ctx)
}

// likeMatched likes the matched songs of imports that like songs, once each:
// a song the person unlikes later is not liked again, an existing like is
// left alone, and a disliked song is not liked. The date of the like is the
// date the person added the song at the source, else now (a little earlier for
// later rows, so the order of the source is kept).
func (s *Service) likeMatched(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialises with a dislike made at the same moment (library.LockRatedTracks).
		if _, err := tx.Exec(ctx, `
			SELECT id FROM tracks
			 WHERE id IN (SELECT r.song_id FROM playlist_import_tracks r JOIN playlist_imports i ON i.id = r.import_id
			               WHERE i.like_songs AND r.status = 'matched' AND r.song_id IS NOT NULL AND NOT r.liked)
			 ORDER BY id FOR NO KEY UPDATE`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			WITH t AS (
				UPDATE playlist_import_tracks r SET liked = true
				  FROM playlist_imports i
				 WHERE r.import_id = i.id AND i.like_songs AND r.status = 'matched' AND r.song_id IS NOT NULL AND NOT r.liked
				RETURNING i.user_id, r.song_id, r.position, r.added_at
			)
			INSERT INTO likes (user_id, track_id, created_at)
			SELECT user_id, song_id, coalesce(min(added_at), $1::timestamptz - min(position) * interval '1 millisecond')
			  FROM t WHERE NOT EXISTS (SELECT 1 FROM dislikes d WHERE d.user_id = t.user_id AND d.track_id = t.song_id)
			 GROUP BY user_id, song_id
			ON CONFLICT DO NOTHING`, s.now())
		return err
	})
}

// archiveTTL is how long an uploaded export is kept.
const archiveTTL = 30 * 24 * time.Hour

// matchArrivedAlbums matches missing and queued songs whose album is in the
// library now. A song the album doesn't have under its title is not found.
func (s *Service) matchArrivedAlbums(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `
		SELECT r.import_id, r.position, r.title, r.artists, r.album, r.duration_ms, coalesce(r.recording_mbid::text, ''), r.release_group_mbid::text
		  FROM playlist_import_tracks r
		 WHERE r.status IN ('missing', 'queued') AND r.release_group_mbid IS NOT NULL
		   AND EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = r.release_group_mbid)
		 ORDER BY r.import_id, r.position LIMIT 5000`)
	if err != nil {
		return err
	}
	type arrived struct {
		importID   int64
		position   int
		rec, group string
		track      SourceTrack
	}
	var list []arrived
	for rows.Next() {
		var a arrived
		if err := rows.Scan(&a.importID, &a.position, &a.track.Title, &a.track.Artists, &a.track.Album, &a.track.DurationMs, &a.rec, &a.group); err != nil {
			rows.Close()
			return err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range list {
		k := keysOf(a.track)
		id, err := s.songInGroup(ctx, a.group, a.rec, a.track, k)
		if err != nil {
			return err
		}
		o := outcome{status: StatusMatched, songID: id}
		if id == 0 {
			o.status = StatusNotFound
		}
		if err := s.setArrived(ctx, a.importID, a.position, o); err != nil {
			return err
		}
	}
	return nil
}

// setArrived changes a missing or queued row to matched or not found and keeps its album.
func (s *Service) setArrived(ctx context.Context, importID int64, position int, o outcome) error {
	var song *int64
	if o.songID != 0 {
		song = &o.songID
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks SET status = $3, song_id = $4, inserted = false
		 WHERE import_id = $1 AND position = $2 AND status IN ('missing', 'queued', 'not_found')`, importID, position, o.status, song)
	return err
}

// syncWanted keeps missing and queued in line with the wanted albums: an album
// somebody wants (a request that was approved, a wish) makes its songs queued,
// and queued songs whose album is not wanted any more are missing again.
func (s *Service) syncWanted(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks r SET status = 'queued'
		 WHERE r.status = 'missing' AND r.release_group_mbid IS NOT NULL
		   AND EXISTS (SELECT 1 FROM wanted_albums w WHERE w.release_group_mbid = r.release_group_mbid AND w.status IN `+acquisition.ActiveWantedSQL+`)`); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks r SET status = 'missing'
		 WHERE r.status = 'queued'
		   AND NOT EXISTS (SELECT 1 FROM wanted_albums w WHERE w.release_group_mbid = r.release_group_mbid AND w.status IN `+acquisition.ActiveWantedSQL+`)
		   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = r.release_group_mbid)`)
	return err
}

// rematch looks at the songs without a library match by name again: the
// library may have got them in another way than through the album that was
// asked for.
func (s *Service) rematch(ctx context.Context) error {
	ids, err := s.importsWith(ctx, `status IN ('missing', 'queued', 'not_found')`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		rows, err := s.pool.Query(ctx, `
			SELECT position, title, artists, album, isrc, duration_ms, explicit, external_id
			  FROM playlist_import_tracks WHERE import_id = $1 AND status IN ('missing', 'queued', 'not_found') ORDER BY position LIMIT 3000`, id)
		if err != nil {
			return err
		}
		var tracks []SourceTrack
		var pos []int
		for rows.Next() {
			var t SourceTrack
			var p int
			if err := rows.Scan(&p, &t.Title, &t.Artists, &t.Album, &t.ISRC, &t.DurationMs, &t.Explicit, &t.ExternalID); err != nil {
				rows.Close()
				return err
			}
			tracks, pos = append(tracks, t), append(pos, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		ms, err := s.matchLocal(ctx, tracks, 100)
		if err != nil {
			return err
		}
		for i, m := range ms {
			if m == 0 {
				continue
			}
			if err := s.setArrived(ctx, id, pos[i], outcome{status: StatusMatched, songID: m}); err != nil {
				return err
			}
		}
	}
	return nil
}

// importsWith lists the imports that have rows where the condition holds.
func (s *Service) importsWith(ctx context.Context, cond string) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT import_id FROM playlist_import_tracks WHERE `+cond+` ORDER BY import_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// placeRow is a matched song of the source list, in source order.
type placeRow struct {
	Position int
	Song     int64
	// Inserted: the song is in the playlist already.
	Inserted bool
}

// placeSongs inserts the songs that are not in the playlist yet at their
// place and returns the new list and the positions it inserted. The place is
// after the nearest earlier source song that is in the playlist; if there is
// none, before the nearest later one; if the playlist has none of them, at
// the end. rows must be in source order.
func placeSongs(cur []int64, rows []placeRow) (next []int64, placed []int) {
	next = slices.Clone(cur)
	present := make(map[int]bool, len(rows))
	for _, r := range rows {
		if r.Inserted {
			present[r.Position] = true
		}
	}
	for i, r := range rows {
		if r.Inserted {
			continue
		}
		at, found := len(next), false
		for j := i - 1; j >= 0 && !found; j-- {
			if present[rows[j].Position] {
				if idx := slices.Index(next, rows[j].Song); idx >= 0 {
					at, found = idx+1, true
				}
			}
		}
		for j := i + 1; j < len(rows) && !found; j++ {
			if present[rows[j].Position] {
				if idx := slices.Index(next, rows[j].Song); idx >= 0 {
					at, found = idx, true
				}
			}
		}
		next = slices.Insert(next, at, r.Song)
		present[r.Position] = true
		placed = append(placed, r.Position)
	}
	return next, placed
}

// insertMatched puts every matched song that is not in its playlist yet in place.
func (s *Service) insertMatched(ctx context.Context) error {
	ids, err := s.importsWith(ctx, `status = 'matched' AND NOT inserted AND song_id IS NOT NULL AND import_id IN (SELECT id FROM playlist_imports WHERE playlist_id IS NOT NULL)`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.insertFor(ctx, id); err != nil {
			s.log.Warn("playlist import: put songs in the playlist", "import", id, "err", logsafe.Err(err))
		}
	}
	return nil
}

func (s *Service) insertFor(ctx context.Context, importID int64) error {
	var userID, playlistID int64
	if err := s.pool.QueryRow(ctx, `SELECT user_id, playlist_id FROM playlist_imports WHERE id = $1`, importID).Scan(&userID, &playlistID); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT position, song_id, inserted FROM playlist_import_tracks
		 WHERE import_id = $1 AND status = 'matched' AND song_id IS NOT NULL ORDER BY position`, importID)
	if err != nil {
		return err
	}
	var list []placeRow
	for rows.Next() {
		var r placeRow
		if err := rows.Scan(&r.Position, &r.Song, &r.Inserted); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return s.pl.Mutate(ctx, userID, playlistID, func(tx pgx.Tx, cur []int64) ([]int64, error) {
		next, placed := placeSongs(cur, list)
		if len(placed) == 0 {
			return cur, nil
		}
		_, err := tx.Exec(ctx, `
			UPDATE playlist_import_tracks SET inserted = true, inserted_at = $3 WHERE import_id = $1 AND position = ANY($2::int[])`,
			importID, placed, s.now())
		return next, err
	})
}

// fetchMissing loads the albums of missing songs, up to MaxQueuedAlbums
// outstanding per import, for people who may: for imports with fetch_missing,
// and once for those somebody asked to search again.
func (s *Service) fetchMissing(ctx context.Context) error {
	if s.acq == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.user_id, i.search_requested FROM playlist_imports i
		 WHERE i.search_requested
		    OR i.fetch_missing AND EXISTS (SELECT 1 FROM playlist_import_tracks r WHERE r.import_id = i.id AND r.status = 'missing' AND r.release_group_mbid IS NOT NULL)
		 ORDER BY i.id`)
	if err != nil {
		return err
	}
	type imp struct {
		id, user  int64
		requested bool
	}
	var list []imp
	for rows.Next() {
		var i imp
		if err := rows.Scan(&i.id, &i.user, &i.requested); err != nil {
			rows.Close()
			return err
		}
		list = append(list, i)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, i := range list {
		may, more, err := s.fetchFor(ctx, i.id, i.user)
		if err != nil {
			return err
		}
		if !i.requested || more {
			continue
		}
		// The request is done when every song was looked up and its album offered.
		if _, err := s.pool.Exec(ctx, `
			UPDATE playlist_imports SET search_requested = false
			 WHERE id = $1 AND ($2 OR NOT EXISTS (SELECT 1 FROM playlist_import_tracks r WHERE r.import_id = $1 AND r.status IN ('unresolved', 'pending')))`,
			i.id, !may); err != nil {
			return err
		}
	}
	return nil
}

// fetchFor loads missing albums of one import. may says whether the person may
// load albums, more that some are waiting for room.
func (s *Service) fetchFor(ctx context.Context, importID, userID int64) (may, more bool, err error) {
	may, err = s.acq.CanFetch(ctx, userID)
	if err != nil || !may {
		return may, false, err
	}
	var out int
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT release_group_mbid)::int FROM playlist_import_tracks WHERE import_id = $1 AND status = 'queued'`, importID).Scan(&out); err != nil {
		return may, false, err
	}
	room := max(MaxQueuedAlbums-out, 0)
	// Albums an admin deleted are never loaded; they must not take the room of others.
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text, max(rg_title), max(rg_artist), (array_agg(rg_artist_mbid))[1]::text, max(rg_type), max(rg_date)
		  FROM playlist_import_tracks r
		 WHERE import_id = $1 AND status = 'missing' AND release_group_mbid IS NOT NULL
		   AND NOT EXISTS (SELECT 1 FROM deleted_albums d WHERE d.release_group_mbid = r.release_group_mbid)
		 GROUP BY release_group_mbid ORDER BY min(position) LIMIT $2`, importID, room+1)
	if err != nil {
		return may, false, err
	}
	var albums []acquisition.Album
	for rows.Next() {
		var a acquisition.Album
		var artistMBID *string
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &artistMBID, &a.PrimaryType, &a.FirstReleaseDate); err != nil {
			rows.Close()
			return may, false, err
		}
		a.ArtistMBID = artistMBID
		albums = append(albums, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return may, false, err
	}
	over := len(albums) > room
	if over {
		albums = albums[:room]
	}
	if len(albums) == 0 {
		return may, over, nil
	}
	wanted, err := s.acq.QueueAlbums(ctx, userID, albums)
	if err != nil {
		return may, false, err
	}
	// Albums that can't be wanted stay in front: without progress nothing more
	// would ever be offered.
	if len(wanted) == 0 {
		return may, false, nil
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks SET status = 'queued'
		 WHERE import_id = $1 AND status = 'missing' AND release_group_mbid = ANY($2::uuid[])`, importID, wanted)
	return may, over, err
}

// ---- reading the source again ----

// errorCode is the short code kept in playlist_imports.last_error.
func errorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotFound):
		return "playlist_not_found"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrUnreachable):
		return "provider_unreachable"
	case errors.Is(err, ErrUnsupported):
		return "unsupported_url"
	case errors.Is(err, ErrEmpty):
		return "empty_playlist"
	case errors.Is(err, ErrNeedsAccount):
		return "account_required"
	case errors.Is(err, ErrProfilePrivate):
		return "profile_private"
	case errors.Is(err, ErrProfileNotFound):
		return "profile_not_found"
	}
	return "error"
}

// nextSyncIn is the time until the next daily read is due, 0 if none is planned.
func (s *Service) nextSyncIn(ctx context.Context) (time.Duration, error) {
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT min(last_checked_at) FROM playlist_imports WHERE sync`).Scan(&at); err != nil || at == nil {
		return 0, err
	}
	return max(at.Add(s.syncInterval).Sub(s.now()), time.Second), nil
}

// syncNext reads the source of one import that is due (a daily read or one
// that was asked for).
func (s *Service) syncNext(ctx context.Context) (bool, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM playlist_imports
		 WHERE sync_requested OR (sync AND last_checked_at <= $1)
		 ORDER BY sync_requested DESC, last_checked_at LIMIT 1`, s.now().Add(-s.syncInterval)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.syncImport(ctx, id)
}

// trackKey identifies a song of a source list across reads.
func trackKey(t SourceTrack) string {
	if t.ExternalID != "" {
		return "x:" + t.ExternalID
	}
	first := ""
	if len(t.Artists) > 0 {
		first = t.Artists[0]
	}
	return "t:" + textnorm.SongKey(t.Title) + "|" + textnorm.ArtistKey(first)
}

// syncImport reads the source again and appends the songs that are new.
func (s *Service) syncImport(ctx context.Context, id int64) error {
	var userID, playlistID int64
	var provider, ref string
	err := s.pool.QueryRow(ctx, `SELECT user_id, coalesce(playlist_id, 0), provider, external_ref FROM playlist_imports WHERE id = $1`, id).Scan(&userID, &playlistID, &provider, &ref)
	if err != nil {
		return err
	}
	fail := func(code string, retry bool) error {
		// A failed read is tried again sooner than a day.
		checked := s.now()
		if retry {
			checked = checked.Add(-s.syncInterval + syncRetry)
		}
		_, err := s.pool.Exec(ctx, `UPDATE playlist_imports SET last_error = $2, last_checked_at = $3, sync_requested = false WHERE id = $1`, id, code, checked)
		return err
	}
	p, ok := s.reg.Get(provider)
	if !ok || noSync(provider, ref) {
		return fail("unsupported_url", false)
	}
	src, err := fetchWith(ctx, p, userID, ref)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.Info("playlist import: reading the source failed", "import", id, "provider", provider, "err", logsafe.Err(err))
		return fail(errorCode(err), true)
	}
	n, code, err := s.appendFresh(ctx, id, userID, src.Tracks)
	if err != nil {
		return err
	}
	if playlistID != 0 {
		if _, err := s.pool.Exec(ctx, `
			UPDATE playlist_import_tracks r SET status = 'removed'
			 WHERE r.import_id = $1 AND r.status = 'matched' AND r.inserted AND r.song_id IS NOT NULL
			   AND NOT EXISTS (SELECT 1 FROM playlist_tracks pt WHERE pt.playlist_id = $2 AND pt.track_id = r.song_id)`, id, playlistID); err != nil {
			return err
		}
	}
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE playlist_imports SET source_name = $2, image_url = coalesce(nullif($3, ''), image_url), truncated = $4,
		       last_synced_at = $5, last_checked_at = $5, last_error = $6, sync_requested = false WHERE id = $1`,
		id, src.Name, safeImage(src.ImageURL), src.Truncated, now, code); err != nil {
		return err
	}
	if n > 0 {
		s.LibraryChanged() // new songs may be missing: look them up, then load
	}
	return nil
}

// appendFresh adds the songs of tracks that the import doesn't have yet (by
// the service's song id, else title and artist) to the import, and the ones
// the library has to the end of the playlist, if there is one. It returns how
// many songs were new and a code when the playlist could not take them.
func (s *Service) appendFresh(ctx context.Context, id, userID int64, tracks []SourceTrack) (int, string, error) {
	var playlistID int64
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(playlist_id, 0) FROM playlist_imports WHERE id = $1`, id).Scan(&playlistID); err != nil {
		return 0, "", err
	}
	rows, err := s.pool.Query(ctx, `SELECT position, title, artists, external_id FROM playlist_import_tracks WHERE import_id = $1 ORDER BY position`, id)
	if err != nil {
		return 0, "", err
	}
	have := map[string]int{}
	next := 0
	for rows.Next() {
		var pos int
		var t SourceTrack
		if err := rows.Scan(&pos, &t.Title, &t.Artists, &t.ExternalID); err != nil {
			rows.Close()
			return 0, "", err
		}
		have[trackKey(t)]++
		next = pos + 1
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	var fresh []SourceTrack
	for _, t := range tracks {
		k := trackKey(t)
		if have[k] > 0 {
			have[k]--
			continue
		}
		fresh = append(fresh, t)
	}
	if room := MaxTracks - next; len(fresh) > room {
		fresh = fresh[:max(room, 0)]
	}
	if len(fresh) == 0 {
		return 0, "", nil
	}
	if err := s.appendSongs(ctx, id, userID, playlistID, next, fresh); err != nil {
		if ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		s.log.Warn("playlist import: append new songs", "import", id, "err", logsafe.Err(err))
		return 0, "playlist_full", nil
	}
	return len(fresh), "", nil
}

// appendSongs adds new source songs to the import and the ones the library has to the end of the playlist
// (playlistID 0: there is none, the import only likes).
func (s *Service) appendSongs(ctx context.Context, importID, userID, playlistID int64, from int, fresh []SourceTrack) error {
	ms, err := s.matchTracks(ctx, fresh, createFallbacks)
	if err != nil {
		return err
	}
	rows := make([][]any, len(fresh))
	for i, t := range fresh {
		rows[i] = s.trackRow(importID, from+i, t, ms[i])
	}
	if playlistID == 0 {
		if _, err := s.pool.CopyFrom(ctx, pgx.Identifier{"playlist_import_tracks"}, trackColumns, pgx.CopyFromRows(rows)); err != nil {
			return err
		}
		return s.likeMatched(ctx)
	}
	err = s.pl.Mutate(ctx, userID, playlistID, func(tx pgx.Tx, cur []int64) ([]int64, error) {
		next := slices.Clone(cur)
		for _, m := range ms {
			if m != 0 {
				next = append(next, m)
			}
		}
		_, err := tx.CopyFrom(ctx, pgx.Identifier{"playlist_import_tracks"}, trackColumns, pgx.CopyFromRows(rows))
		return next, err
	})
	if err != nil {
		return err
	}
	return s.likeMatched(ctx)
}
