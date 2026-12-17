package acquisition

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reasons an item is on a person's radar.
const (
	RadarListen    = "listen"    // they play or like the artist
	RadarLibrary   = "library"   // the artist is in the library
	RadarMonitored = "monitored" // the artist is monitored
)

const (
	// radarTTL is how long a person's radar is used before it is rebuilt when they look at it.
	radarTTL = 6 * time.Hour
	// radarDays is how far back a release counts as new, radarAhead how far ahead one is announced.
	radarDays  = 56
	radarAhead = 120
	// radarMax is the length of a radar.
	radarMax = 40
	// listenWindow is how far back plays count as "listens to".
	listenWindow = 365 * 24 * time.Hour
)

// RadarItem is a release on a person's radar.
type RadarItem struct {
	Album
	// Reason is listen, library or monitored.
	Reason string `json:"reason"`
	// Upcoming is true while the release date is in the future.
	Upcoming bool `json:"upcoming"`
}

// radarRow is a cached radar entry.
type radarRow struct {
	groupRef
	ArtistMBID string
	Reason     string
}

// inRadarWindow reports whether a release date belongs on the radar: a date
// of at least month precision (a bare year says too little: it would flood the
// radar in the last months of the year), no older than radarDays and no more than
// radarAhead in the future. It also returns the first day, for sorting.
func inRadarWindow(date string, now time.Time) (time.Time, bool) {
	d, ok := parseRelDate(date)
	if !ok || d.Precision < precisionMonth {
		return time.Time{}, false
	}
	day := today(now)
	if !d.NotBefore(day.AddDate(0, 0, -radarDays)) || d.Start.After(day.AddDate(0, 0, radarAhead)) {
		return time.Time{}, false
	}
	return d.Start, true
}

// BuildRadar rebuilds the radar of one person from the cached discographies of
// the artists they listen to, the artists in the library and the monitored
// ones. It costs a few queries and no MusicBrainz request.
func (s *Service) BuildRadar(ctx context.Context, userID int64) error {
	cutoff := today(s.now()).AddDate(0, 0, -radarDays)
	rows, err := s.pool.Query(ctx, `
		WITH src AS (
		  SELECT ar.mbid, 1 AS prio, 'listen' AS reason FROM artists ar
		   WHERE ar.mbid IS NOT NULL AND EXISTS (
		     SELECT 1 FROM tracks t WHERE t.artist_id = ar.id AND (
		       EXISTS (SELECT 1 FROM plays p WHERE p.track_id = t.id AND p.user_id = $1 AND NOT p.skipped AND p.started_at > $2)
		       OR EXISTS (SELECT 1 FROM likes l WHERE l.track_id = t.id AND l.user_id = $1)))
		  UNION ALL
		  SELECT ar.mbid, 2, 'library' FROM artists ar
		   WHERE ar.mbid IS NOT NULL AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		  UNION ALL
		  SELECT artist_mbid, 3, 'monitored' FROM monitored_artists)
		SELECT DISTINCT ON (g.mbid) g.mbid::text, g.title, g.artist_name, g.primary_type, g.first_release_date, src.mbid::text, src.reason
		  FROM src JOIN catalog_release_groups g ON g.artist_mbids @> ARRAY[src.mbid]
		 WHERE g.primary_type IN ('Album', 'EP') AND cardinality(g.secondary_types) = 0 AND g.first_release_date >= $3
		 ORDER BY g.mbid, src.prio`, userID, s.now().Add(-listenWindow), cutoff.Format("2006-01"))
	if err != nil {
		return err
	}
	type dated struct {
		radarRow
		start time.Time
	}
	var list []dated
	for rows.Next() {
		var r dated
		if err := rows.Scan(&r.MBID, &r.Title, &r.Artist, &r.Primary, &r.Date, &r.ArtistMBID, &r.Reason); err != nil {
			rows.Close()
			return err
		}
		start, ok := inRadarWindow(r.Date, s.now())
		if !ok {
			continue
		}
		r.start = start
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Newest first, so what is about to come out leads.
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].start.Equal(list[j].start) {
			return list[i].start.After(list[j].start)
		}
		return list[i].MBID < list[j].MBID
	})
	if len(list) > radarMax {
		list = list[:radarMax]
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `DELETE FROM radar_items WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for i, r := range list {
		if _, err := tx.Exec(ctx, `
			INSERT INTO radar_items (user_id, release_group_mbid, artist_mbid, artist_name, title, primary_type, first_release_date, reason, position)
			VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9)`,
			userID, r.MBID, r.ArtistMBID, r.Artist, r.Title, r.Primary, r.Date, r.Reason, i); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO radar_state (user_id, radar_at) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET radar_at = excluded.radar_at`, userID, s.now()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Radar returns the person's release radar, rebuilding it first when it is
// older than six hours (a rebuild is cheap). The status of each album (in the
// library, wanted, requested) is current.
func (s *Service) Radar(ctx context.Context, userID int64) ([]RadarItem, error) {
	var at *time.Time
	err := s.pool.QueryRow(ctx, `SELECT radar_at FROM radar_state WHERE user_id = $1`, userID).Scan(&at)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if at == nil || s.now().Sub(*at) > radarTTL {
		if err := s.BuildRadar(ctx, userID); err != nil {
			return nil, err
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text, title, artist_name, artist_mbid::text, primary_type, first_release_date, reason
		  FROM radar_items WHERE user_id = $1 ORDER BY position`, userID)
	if err != nil {
		return nil, err
	}
	var items []RadarItem
	for rows.Next() {
		var it RadarItem
		a := &it.Album
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.ArtistMBID, &a.PrimaryType, &a.FirstReleaseDate, &it.Reason); err != nil {
			rows.Close()
			return nil, err
		}
		a.SecondaryTypes, a.Status = []string{}, StatusNone
		if y, ok := atoi(a.FirstReleaseDate[:min(4, len(a.FirstReleaseDate))]); ok && len(a.FirstReleaseDate) >= 4 {
			a.Year = &y
		}
		if d, ok := parseRelDate(a.FirstReleaseDate); ok {
			it.Upcoming = d.Upcoming(s.now())
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	albums := make([]Album, len(items))
	for i := range items {
		albums[i] = items[i].Album
	}
	if err := s.markAlbums(ctx, albums, nil); err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Album = albums[i]
	}
	if items == nil {
		items = []RadarItem{}
	}
	return items, nil
}
