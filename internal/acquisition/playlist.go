package acquisition

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// SourcePlaylist marks wanted albums that were added by a playlist import:
// the songs of the list that the library lacks. Like discovery albums they
// have no request row.
const SourcePlaylist = "playlist"

// CanFetch reports whether albums can be loaded for the person without asking:
// they have no request limits (see noLimits) and downloads are set up.
func (s *Service) CanFetch(ctx context.Context, userID int64) (bool, error) {
	var admin bool
	err := s.pool.QueryRow(ctx, `SELECT role = 'admin' FROM users WHERE id = $1`, userID).Scan(&admin)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	free, err := s.noLimits(ctx, s.pool, Actor{ID: userID, Admin: admin})
	if err != nil || !free {
		return false, err
	}
	return s.Configured(ctx)
}

// QueueAlbums makes release groups wanted for a person (source playlist),
// skipping the ones that are in the library, wanted already or deleted by an
// admin, and wakes the download job. It does not check CanFetch; the caller does. It returns the
// MBIDs that are wanted now and not yet imported, whether this call added them
// or somebody else had: the caller can tell its songs "on the way".
func (s *Service) QueueAlbums(ctx context.Context, userID int64, albums []Album) ([]string, error) {
	if len(albums) == 0 {
		return nil, nil
	}
	groups := make([]musicbrainz.ReleaseGroup, 0, len(albums))
	ids := make([]string, 0, len(albums))
	for _, a := range albums {
		a.MBID = strings.ToLower(a.MBID)
		groups = append(groups, musicbrainz.ReleaseGroup{
			ID: a.MBID, Title: a.Title, PrimaryType: a.PrimaryType, SecondaryTypes: a.SecondaryTypes,
			FirstReleaseDate: a.FirstReleaseDate, ArtistCredit: creditFor(a),
		})
		ids = append(ids, a.MBID)
	}
	// The catalog knows the albums, so a request for one of them later needs no MusicBrainz call.
	if err := s.cacheGroups(ctx, groups); err != nil {
		return nil, err
	}
	added := false
	for _, a := range albums {
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source)
			SELECT $1::uuid, $2, $3::uuid, $4, $5, $6, $7, $8
			 WHERE NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = $1::uuid)
			   AND NOT EXISTS (SELECT 1 FROM deleted_albums d WHERE d.release_group_mbid = $1::uuid)
			ON CONFLICT (release_group_mbid) DO UPDATE SET source = excluded.source, requested_by = excluded.requested_by
			 WHERE `+takenOver+` AND wanted_albums.status <> 'imported'`,
			strings.ToLower(a.MBID), a.Title, a.ArtistMBID, a.Artist, a.PrimaryType, a.FirstReleaseDate, userID, SourcePlaylist)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() > 0 {
			added = true
			// Wanted now, so no longer one that was left out.
			if _, err := s.pool.Exec(ctx, `DELETE FROM skipped_eps WHERE release_group_mbid = $1`, strings.ToLower(a.MBID)); err != nil {
				return nil, err
			}
		}
	}
	if added {
		s.Kick()
	}
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text FROM wanted_albums
		 WHERE release_group_mbid = ANY($1::uuid[]) AND status IN `+ActiveWantedSQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RetryAlbums searches again for the release groups that are wanted but not on
// their way: given up, gone from the library again, or waiting for the next
// search. Albums in the library or with a download in progress (also one that
// waits for an admin's decision) are left alone. Failed releases stay blocked,
// so another one is tried. It does not check CanFetch; the caller does.
func (s *Service) RetryAlbums(ctx context.Context, mbids []string) error {
	// An album that was imported before starts over like a new wish (see apply).
	tag, err := s.pool.Exec(ctx, `
		UPDATE wanted_albums w SET status = '`+WantedStatusWanted+`', status_detail = '', search_attempts = 0, next_search_at = NULL, upgrade = false,
		       last_searched_at = CASE WHEN w.status = '`+WantedStatusImported+`' THEN NULL ELSE w.last_searched_at END,
		       upgrade_retry_at = CASE WHEN w.status = '`+WantedStatusImported+`' THEN NULL ELSE w.upgrade_retry_at END,
		       status_changed_at = $2
		 WHERE w.release_group_mbid = ANY($1::uuid[])
		   AND w.status IN ('`+WantedStatusFailed+`', '`+WantedStatusImported+`', '`+WantedStatusWanted+`')
		   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = w.release_group_mbid)
		   AND NOT EXISTS (SELECT 1 FROM downloads d WHERE d.release_group_mbid = w.release_group_mbid AND d.status IN `+ActiveDownloadSQL+`)`,
		mbids, s.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		s.Kick()
	}
	return nil
}

// AlbumOfGroup turns a MusicBrainz release group into an Album.
func AlbumOfGroup(g musicbrainz.ReleaseGroup) Album { return albumFromGroup(g) }

// ReleaseTier ranks a release as the album of a song, 0 being best (see releaseTier).
func ReleaseTier(r musicbrainz.Release) int { return releaseTier(r) }

// SetOnImported registers a function that is called after an album was
// imported into the library (and scanned). It must return quickly.
func (s *Service) SetOnImported(f func()) {
	s.mu.Lock()
	s.onImported = f
	s.mu.Unlock()
}

func (s *Service) notifyImported() {
	s.mu.Lock()
	f := s.onImported
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// SetOnAlbum registers a function that is called with the folder of each album
// an import put into the library. It must return quickly.
func (s *Service) SetOnAlbum(f func(ctx context.Context, albumDir string)) {
	s.mu.Lock()
	s.onAlbum = f
	s.mu.Unlock()
}

func (s *Service) notifyAlbum(ctx context.Context, albumDir string) {
	s.mu.Lock()
	f := s.onAlbum
	s.mu.Unlock()
	if f != nil {
		f(ctx, albumDir)
	}
}

// SearchQuery builds a Lucene query in which every word of text has to match
// one of the fields, with the special characters escaped.
func SearchQuery(text string, fields ...string) string { return searchQuery(text, fields...) }
