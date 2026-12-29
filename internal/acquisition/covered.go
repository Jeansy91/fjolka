// EPs whose songs are all on albums of the library: what Fjolka loads by itself
// leaves them out. skipped_eps notes them, so automatic jobs don't want them
// again, and an admin can load one anyway.
package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	// albumWait is the pause of an EP that waits for an album of its artist,
	// albumWaitLimit how long after it was added it waits at most.
	albumWait      = time.Hour
	albumWaitLimit = 7 * 24 * time.Hour
	// albumWaitAttempts is after how many fruitless searches an album is no
	// longer expected to arrive.
	albumWaitAttempts = 3
	// maxSkippedEPs is how many skipped EPs are listed.
	maxSkippedEPs = 200
)

// CoveredByFunc says whether every one of the tracks of a release is on an
// album of the artist in the library, and on which (cleanup.Service.CoveredBy).
type CoveredByFunc func(ctx context.Context, artistMBID, title, artist string, tracks []cleanup.SongRef) ([]cleanup.AlbumRef, bool, error)

// SetCoveredBy registers the check that keeps EPs from being downloaded;
// without it none is left out.
func (s *Service) SetCoveredBy(f CoveredByFunc) {
	s.mu.Lock()
	s.coveredBy = f
	s.mu.Unlock()
}

// skipCoveredEP decides about a claimed EP before it is searched. ok is true
// when it is not to be searched now, o then is the outcome of the search:
// dropped, because the albums have its songs, or waiting for one that may.
// Only what Fjolka loads by itself is concerned.
func (s *Service) skipCoveredEP(ctx context.Context, mbid string) (o searchOutcome, ok bool, err error) {
	s.mu.Lock()
	covered := s.coveredBy
	s.mu.Unlock()
	if covered == nil || !s.online || s.mb == nil {
		return o, false, nil
	}
	cfg, err := s.ReleaseSettings(ctx)
	if err != nil || !cfg.SkipCoveredEPs {
		return o, false, err
	}
	var artistMBID, title, artist string
	var added time.Time
	err = s.pool.QueryRow(ctx, `
		SELECT coalesce(artist_mbid::text, ''), title, artist_name, added_at FROM wanted_albums
		 WHERE release_group_mbid = $1 AND primary_type = 'EP' AND NOT upgrade AND source IN `+autoSourcesSQL, mbid).
		Scan(&artistMBID, &title, &artist, &added)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && artistMBID == "" {
		return o, false, nil
	}
	if err != nil {
		return o, false, err
	}
	var coming, owned bool
	err = s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM wanted_albums
		                WHERE artist_mbid = $1::uuid AND release_group_mbid <> $2::uuid AND primary_type = 'Album' AND NOT upgrade
		                  AND (status IN ($3, $4) OR status = $5 AND search_attempts < $6)),
		       EXISTS (SELECT 1 FROM albums al JOIN artists a ON a.id = al.artist_id WHERE a.mbid = $1::uuid)`,
		artistMBID, mbid, WantedStatusDownloading, WantedStatusSearching, WantedStatusWanted, albumWaitAttempts).Scan(&coming, &owned)
	if err != nil {
		return o, false, err
	}
	if coming && s.now().Sub(added) < albumWaitLimit {
		return searchOutcome{status: WantedStatusWanted, detail: "waits_for_album", wait: albumWait, keepAttempts: true}, true, nil
	}
	if !owned {
		return o, false, nil
	}
	albums, is, err := s.albumsWithSongs(ctx, covered, mbid, artistMBID, title, artist)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return o, false, nil
	}
	if err != nil || !is {
		return o, false, err
	}
	return s.skipEP(ctx, mbid, albums)
}

// albumsWithSongs asks MusicBrainz for the tracks of the EP's releases and
// says whether the albums of the library have all songs of every one of them
// (the official ones, when there are any): a bonus track on one edition means
// the EP is loaded.
func (s *Service) albumsWithSongs(ctx context.Context, covered CoveredByFunc, mbid, artistMBID, title, artist string) ([]cleanup.AlbumRef, bool, error) {
	releases, complete, err := s.mb.ReleasesOfGroupWithTracks(ctx, mbid)
	if err != nil || !complete {
		return nil, false, err
	}
	official := func(r musicbrainz.Release) bool { return r.Status == "Official" }
	if slices.ContainsFunc(releases, official) {
		releases = slices.DeleteFunc(releases, func(r musicbrainz.Release) bool { return !official(r) })
	}
	var albums []cleanup.AlbumRef
	var checked [][]cleanup.SongRef
	for _, r := range releases {
		songs, total := releaseSongs(r)
		if total == 0 {
			return nil, false, nil // what is on it is unknown
		}
		// Editions mostly list the same, and a video edition has no songs.
		if len(songs) == 0 || slices.ContainsFunc(checked, func(c []cleanup.SongRef) bool { return slices.Equal(c, songs) }) {
			continue
		}
		on, ok, err := covered(ctx, artistMBID, title, artist, songs)
		if err != nil || !ok {
			return nil, false, err
		}
		checked = append(checked, songs)
		for _, al := range on {
			if !slices.Contains(albums, al) {
				albums = append(albums, al)
			}
		}
	}
	return albums, len(checked) > 0, nil
}

// releaseSongs are the tracks of a release without its videos; total counts all.
func releaseSongs(r musicbrainz.Release) (songs []cleanup.SongRef, total int) {
	for _, m := range r.Media {
		tracks := m.Tracks
		if m.Pregap != nil {
			tracks = append([]musicbrainz.Track{*m.Pregap}, tracks...)
		}
		// A disc whose tracks are not listed counts as unknown. Data tracks
		// are no songs.
		if len(m.Tracks)+len(m.DataTracks) < m.TrackCount {
			return nil, 0
		}
		for _, t := range tracks {
			total++
			if t.Recording.Video {
				continue
			}
			song := cleanup.SongRef{RecordingMBID: t.Recording.ID, Title: t.Title, DurationMS: t.Length, Artist: musicbrainz.CreditName(t.ArtistCredit)}
			if song.Title == "" {
				song.Title = t.Recording.Title
			}
			if song.DurationMS <= 0 {
				song.DurationMS = t.Recording.Length
			}
			for _, credit := range [][]musicbrainz.Credit{t.Recording.ArtistCredit, r.ArtistCredit} {
				if song.Artist == "" {
					song.Artist = musicbrainz.CreditName(credit)
				}
			}
			songs = append(songs, song)
		}
	}
	return songs, total
}

// skipEP takes a claimed EP off the wanted list and notes it.
func (s *Service) skipEP(ctx context.Context, mbid string, albums []cleanup.AlbumRef) (searchOutcome, bool, error) {
	var o searchOutcome
	list, err := json.Marshal(albums)
	if err != nil {
		return o, false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return o, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Releases set aside go with the EP, out of their clients too.
	aside, err := clientItems(tx.Query(ctx, `SELECT client_id, client_ref FROM downloads WHERE release_group_mbid = $1::uuid AND status = 'set_aside'`, mbid))
	if err != nil {
		return o, false, err
	}
	var title, artist string
	// A person may have asked for it meanwhile: then it stays.
	err = tx.QueryRow(ctx, `
		WITH gone AS (DELETE FROM wanted_albums
		 WHERE release_group_mbid = $1::uuid AND status = $2 AND NOT upgrade AND source IN `+autoSourcesSQL+`
		 RETURNING release_group_mbid, title, artist_mbid, artist_name, first_release_date)
		INSERT INTO skipped_eps (release_group_mbid, title, artist_mbid, artist_name, first_release_date, albums, skipped_at)
		SELECT release_group_mbid, title, artist_mbid, artist_name, first_release_date, $3::jsonb, $4::timestamptz FROM gone
		ON CONFLICT (release_group_mbid) DO UPDATE SET albums = excluded.albums, removed = false, run_id = NULL, skipped_at = excluded.skipped_at
		RETURNING title, artist_name`, mbid, WantedStatusSearching, list, s.now()).Scan(&title, &artist)
	if errors.Is(err, pgx.ErrNoRows) {
		return searchOutcome{status: WantedStatusWanted, keepAttempts: true}, true, nil
	}
	if err != nil {
		return o, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return o, false, err
	}
	s.removeDropped(ctx, aside)
	names := make([]string, len(albums))
	for i, al := range albums {
		names[i] = al.Title
	}
	s.log.Info("EP is not downloaded, its songs are on albums of the library", "ep", title, "artist", artist, "albums", names)
	return searchOutcome{skip: true}, true, nil
}

// SkippedEP is an EP that was not downloaded because albums have its songs.
type SkippedEP struct {
	MBID   string `json:"mbid"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	// Albums have the songs; the ID is 0 when the album is gone.
	Albums    []cleanup.AlbumRef `json:"albums"`
	SkippedAt time.Time          `json:"skippedAt"`
}

// SkippedEPs lists the EPs that were not downloaded, newest first. Those the
// cleanup removed from the library are not among them.
func (s *Service) SkippedEPs(ctx context.Context) ([]SkippedEP, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.release_group_mbid::text, e.title, e.artist_name,
		       coalesce((SELECT jsonb_agg(jsonb_build_object('id', coalesce(al.id, 0), 'title', x.a->>'title') ORDER BY x.n)
		                   FROM jsonb_array_elements(e.albums) WITH ORDINALITY x(a, n)
		                   LEFT JOIN albums al ON al.id = (x.a->>'id')::bigint), '[]'),
		       e.skipped_at
		  FROM skipped_eps e WHERE NOT e.removed
		 ORDER BY e.skipped_at DESC, e.release_group_mbid LIMIT $1`, maxSkippedEPs)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SkippedEP])
	if out == nil {
		out = []SkippedEP{}
	}
	return out, err
}

// LoadSkippedEP makes a skipped EP wanted after all, as the admin's own wish,
// so it is not skipped again. ErrNotFound when it is not in the list.
func (s *Service) LoadSkippedEP(ctx context.Context, adminID int64, mbid string) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var title, artist, date string
	var artistMBID *string
	err = tx.QueryRow(ctx, `
		DELETE FROM skipped_eps WHERE release_group_mbid = $1 AND NOT removed
		RETURNING title, artist_mbid::text, artist_name, first_release_date`, mbid).Scan(&title, &artistMBID, &artist, &date)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// Somebody may have asked for it meanwhile, or it has arrived.
	if _, err := tx.Exec(ctx, `
		INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source, added_at, status_changed_at)
		SELECT $1::uuid, $2, $3::uuid, $4, 'EP', $5, $6::bigint, $7, $8::timestamptz, $8::timestamptz
		 WHERE NOT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid)
		ON CONFLICT (release_group_mbid) DO UPDATE SET source = excluded.source, requested_by = excluded.requested_by
		 WHERE `+takenOver+` AND wanted_albums.status <> 'imported'`,
		mbid, title, artistMBID, artist, date, adminID, SourceRequest, s.now()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Kick()
	return nil
}
