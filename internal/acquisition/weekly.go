package acquisition

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	// weeklySeeds is how many of a person's top artists the suggestions start from.
	weeklySeeds = 12
	// weeklyPicks is the length of the list; weeklyTries bounds the candidates looked at for it.
	weeklyPicks = 10
	weeklyTries = 30
	// weeklyLookups bounds the discographies fetched from MusicBrainz for one list.
	weeklyLookups = 12
	// weeklyRepeat is how many weeks an artist isn't suggested again.
	weeklyRepeat = 4
)

// ratingPrior pulls the rating of an album with few votes towards the middle:
// it counts as ratingPriorVotes votes of ratingPriorValue.
const (
	ratingPriorValue = 3.5
	ratingPriorVotes = 3
)

// ratedGroup is a release group with its MusicBrainz rating.
type ratedGroup struct {
	groupRef
	Rating *float64
	Votes  int
}

// pickBest chooses the album that introduces an artist: among studio albums
// (primary type Album, no secondary type, with a date) the one with the best
// rating, where a few votes count for little (see ratingPrior). Without ratings
// the earliest studio album wins, and so do ties. ok is false when the artist
// has no studio album.
func pickBest(groups []ratedGroup) (ratedGroup, bool) {
	var best ratedGroup
	var bestScore float64
	var bestDate string
	found := false
	for _, g := range groups {
		if g.Primary != "Album" || len(g.Secondary) > 0 {
			continue
		}
		if _, ok := parseRelDate(g.Date); !ok {
			continue
		}
		score := float64(ratingPriorValue)
		if g.Rating != nil && g.Votes > 0 {
			score = (*g.Rating*float64(g.Votes) + ratingPriorValue*ratingPriorVotes) / float64(g.Votes+ratingPriorVotes)
		}
		better := !found || score > bestScore+1e-9 ||
			(score > bestScore-1e-9 && (g.Date < bestDate || (g.Date == bestDate && g.MBID < best.MBID)))
		if better {
			best, bestScore, bestDate, found = g, score, g.Date, true
		}
	}
	return best, found
}

// weekStart is the Monday of t's week.
func weekStart(t time.Time) time.Time {
	d := today(t)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// minSimilarity is the lowest similarity score a suggestion needs for a
// discovery range from 0 (favourites) to 4 (uncharted).
func minSimilarity(rng int) float64 {
	switch {
	case rng <= 0:
		return 0.6
	case rng == 1:
		return 0.45
	case rng == 2:
		return 0.3
	case rng == 3:
		return 0.15
	}
	return 0
}

// WeeklyItem is a suggested album outside the library.
type WeeklyItem struct {
	Album
	// Via is the artist of the library the suggestion is similar to.
	Via string `json:"via"`
}

// Weekly is the person's list of this week.
type Weekly struct {
	Items []WeeklyItem `json:"items"`
	// Week is the Monday the list was made for.
	Week string `json:"week"`
	// Pending is true while this week's list isn't made yet; it is on its way.
	Pending bool `json:"pending"`
}

// Weekly returns the latest list of suggestions of the person. When this
// week's list doesn't exist yet the job is asked to make it, and the list of
// last week (if any) is returned with Pending set.
func (s *Service) Weekly(ctx context.Context, userID int64) (Weekly, error) {
	out := Weekly{Items: []WeeklyItem{}}
	var week *time.Time
	err := s.pool.QueryRow(ctx, `SELECT weekly_week FROM radar_state WHERE user_id = $1`, userID).Scan(&week)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	cur := weekStart(s.now())
	if week == nil || !today(*week).Equal(cur) {
		out.Pending = true
		s.queueUser(userID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text, title, artist_name, artist_mbid::text, primary_type, first_release_date, via_name, week
		  FROM weekly_picks WHERE user_id = $1 AND week = (SELECT max(week) FROM weekly_picks WHERE user_id = $1 AND ($2::boolean OR week = $3::date))
		 ORDER BY position`, userID, out.Pending, cur)
	if err != nil {
		return out, err
	}
	var wk time.Time
	for rows.Next() {
		var it WeeklyItem
		a := &it.Album
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.ArtistMBID, &a.PrimaryType, &a.FirstReleaseDate, &it.Via, &wk); err != nil {
			rows.Close()
			return out, err
		}
		a.SecondaryTypes, a.Status = []string{}, StatusNone
		if len(a.FirstReleaseDate) >= 4 {
			if y, ok := atoi(a.FirstReleaseDate[:4]); ok {
				a.Year = &y
			}
		}
		out.Items = append(out.Items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > 0 {
		out.Week = wk.Format("2006-01-02")
	}
	albums := make([]Album, len(out.Items))
	for i := range out.Items {
		albums[i] = out.Items[i].Album
	}
	if err := s.markAlbums(ctx, albums, nil); err != nil {
		return out, err
	}
	for i := range out.Items {
		out.Items[i].Album = albums[i]
	}
	return out, nil
}

type seed struct {
	id     int64
	weight float64
}

// topArtists are the person's most listened artists of the library, with a weight
// from 1 down: plays of the last year (skipped ones don't count) plus three
// per liked track and minus three per disliked one, in order.
func (s *Service) topArtists(ctx context.Context, userID int64) ([]seed, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT x.artist_id, ar.name FROM (
		  SELECT artist_id, sum(w) AS w FROM (
		    SELECT t.artist_id, 1.0 AS w FROM plays p JOIN tracks t ON t.id = p.track_id
		     WHERE p.user_id = $1 AND NOT p.skipped AND p.started_at > $2
		    UNION ALL
		    SELECT t.artist_id, 3.0 FROM likes l JOIN tracks t ON t.id = l.track_id WHERE l.user_id = $1
		    UNION ALL
		    SELECT t.artist_id, -3.0 FROM dislikes d JOIN tracks t ON t.id = d.track_id WHERE d.user_id = $1) y
		  GROUP BY artist_id HAVING sum(w) > 0) x JOIN artists ar ON ar.id = x.artist_id
		ORDER BY x.w DESC, x.artist_id LIMIT $3`, userID, s.now().Add(-listenWindow), weeklySeeds*2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []seed
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if metadata.IsVarious(name) || metadata.IsUnknown(name) || len(out) >= weeklySeeds {
			continue
		}
		out = append(out, seed{id: id, weight: 1 / (1 + 0.15*float64(len(out)))})
	}
	return out, rows.Err()
}

// outsider is an artist outside the library that is similar to the person's taste.
type outsider struct {
	MBID, Name, Via string
}

// outsiders lists artists the library doesn't have that are similar to the
// seeds, best first, leaving out those suggested in the last weeks (not this one: a rebuild may repeat itself).
func (s *Service) outsiders(ctx context.Context, userID int64, seeds []seed, rng int) ([]outsider, error) {
	ids, ws := make([]int64, len(seeds)), make([]float64, len(seeds))
	for i, sd := range seeds {
		ids[i], ws[i] = sd.id, sd.weight
	}
	rows, err := s.pool.Query(ctx, `
		SELECT s.similar_mbid::text, max(s.similar_name),
		       (array_agg(vn.name ORDER BY sw.w * s.score * (CASE s.source WHEN 'listenbrainz' THEN 1.0 WHEN 'lastfm' THEN 0.9 ELSE 0.7 END) DESC))[1]
		  FROM artist_similarity s
		  JOIN unnest($1::bigint[], $2::float8[]) AS sw(id, w) ON sw.id = s.artist_id
		  JOIN artists vn ON vn.id = s.artist_id
		 WHERE s.similar_artist_id IS NULL AND s.similar_mbid IS NOT NULL AND s.score >= $3 AND s.similar_mbid <> $4::uuid
		   AND NOT EXISTS (SELECT 1 FROM artists ar WHERE ar.mbid = s.similar_mbid AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id))
		   AND NOT EXISTS (SELECT 1 FROM weekly_picks wp WHERE wp.user_id = $5 AND wp.artist_mbid = s.similar_mbid AND wp.week > $6::date AND wp.week < $8::date)
		   AND NOT EXISTS (SELECT 1 FROM monitored_artists m WHERE m.artist_mbid = s.similar_mbid)
		 GROUP BY s.similar_mbid
		 ORDER BY sum(sw.w * s.score * (CASE s.source WHEN 'listenbrainz' THEN 1.0 WHEN 'lastfm' THEN 0.9 ELSE 0.7 END)) DESC, s.similar_mbid
		 LIMIT $7`, ids, ws, minSimilarity(rng), musicbrainz.VariousArtistsID, userID, weekStart(s.now()).AddDate(0, 0, -7*weeklyRepeat), weeklyTries, weekStart(s.now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []outsider
	for rows.Next() {
		var c outsider
		if err := rows.Scan(&c.MBID, &c.Name, &c.Via); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ratedGroups reads the cached release groups of an artist, without the albums
// an admin deleted from the library.
func (s *Service) ratedGroups(ctx context.Context, mbid string) ([]ratedGroup, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT mbid::text, title, artist_name, primary_type, secondary_types, first_release_date, rating, rating_votes
		  FROM catalog_release_groups c WHERE artist_mbids @> ARRAY[$1::uuid]
		   AND NOT EXISTS (SELECT 1 FROM deleted_albums d WHERE d.release_group_mbid = c.mbid)`, mbid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ratedGroup
	for rows.Next() {
		var g ratedGroup
		if err := rows.Scan(&g.MBID, &g.Title, &g.Artist, &g.Primary, &g.Secondary, &g.Date, &g.Rating, &g.Votes); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// BuildWeekly makes this week's list for a person. Artists come from the
// similarity graph (ListenBrainz, Last.fm, listening of the people here), seeded
// by the person's top artists and filtered by their discovery range; the album is
// the artist's best studio album, see pickBest. Discographies come from the catalog
// cache; missing ones are fetched from MusicBrainz (a few per list, at its rate
// limit), and without online lookups only cached ones are used.
func (s *Service) BuildWeekly(ctx context.Context, userID int64) error {
	var rng int
	if err := s.pool.QueryRow(ctx, `SELECT discovery_range FROM users WHERE id = $1`, userID).Scan(&rng); err != nil {
		return err
	}
	seeds, err := s.topArtists(ctx, userID)
	if err != nil {
		return err
	}
	var picks []WeeklyItem
	if len(seeds) > 0 {
		cands, err := s.outsiders(ctx, userID, seeds, rng)
		if err != nil {
			return err
		}
		lookups := 0
		for _, c := range cands {
			if len(picks) >= weeklyPicks {
				break
			}
			var fetched *time.Time
			err := s.pool.QueryRow(ctx, `SELECT discography_fetched_at FROM catalog_artists WHERE mbid = $1`, c.MBID).Scan(&fetched)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if fetched == nil {
				if !s.online || lookups >= weeklyLookups {
					continue
				}
				lookups++
				if err := s.refreshDiscography(ctx, c.MBID, false); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					continue
				}
			}
			groups, err := s.ratedGroups(ctx, c.MBID)
			if err != nil {
				return err
			}
			g, ok := pickBest(groups)
			if !ok {
				continue
			}
			it := WeeklyItem{Via: c.Via}
			it.MBID, it.Title, it.Artist, it.PrimaryType, it.FirstReleaseDate = g.MBID, g.Title, g.Artist, g.Primary, g.Date
			mb := c.MBID
			it.ArtistMBID = &mb
			if it.Artist == "" {
				it.Artist = c.Name
			}
			picks = append(picks, it)
		}
		// Albums that are wanted or in the library already say nothing new.
		albums := make([]Album, len(picks))
		for i := range picks {
			albums[i] = picks[i].Album
			albums[i].SecondaryTypes, albums[i].Status = []string{}, StatusNone
		}
		if err := s.markAlbums(ctx, albums, nil); err != nil {
			return err
		}
		kept := picks[:0]
		for i, p := range picks {
			if albums[i].Status == StatusNone {
				kept = append(kept, p)
			}
		}
		picks = kept
	}
	week := weekStart(s.now())
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `DELETE FROM weekly_picks WHERE user_id = $1 AND (week = $2::date OR week < $3::date)`, userID, week, week.AddDate(0, 0, -7*8)); err != nil {
		return err
	}
	for i, p := range picks {
		if _, err := tx.Exec(ctx, `
			INSERT INTO weekly_picks (user_id, week, position, artist_mbid, artist_name, release_group_mbid, title, primary_type, first_release_date, via_name, created_at)
			VALUES ($1, $2::date, $3, $4::uuid, $5, $6::uuid, $7, $8, $9, $10, $11)`,
			userID, week, i, *p.ArtistMBID, p.Artist, p.MBID, p.Title, p.PrimaryType, p.FirstReleaseDate, p.Via, s.now()); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO radar_state (user_id, weekly_week, weekly_at) VALUES ($1, $2::date, $3)
		ON CONFLICT (user_id) DO UPDATE SET weekly_week = excluded.weekly_week, weekly_at = excluded.weekly_at`, userID, week, s.now()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if err := s.autoFetch(ctx, userID, week); err != nil && ctx.Err() == nil {
		s.log.Warn("radar: load new music", "user", userID, "err", err)
	}
	return nil
}

// ---- the job -----------------------------------------------------------------

// queueUser asks the radar job to make a person's lists soon.
func (s *Service) queueUser(id int64) {
	s.mu.Lock()
	if s.radarQueue == nil {
		s.radarQueue = map[int64]bool{}
	}
	s.radarQueue[id] = true
	s.mu.Unlock()
	select {
	case s.radarWake <- struct{}{}:
	default:
	}
}

// RunRadar is the job that keeps the release radar and the weekly lists of
// everybody up to date: hourly, and at once for a person whose list was asked for. It returns when ctx ends.
func (s *Service) RunRadar(ctx context.Context) {
	for {
		s.radarPass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.radarWake:
		case <-time.After(time.Hour):
		}
	}
}

// radarPass makes what is due: queued people first, then everybody whose radar
// is stale or whose list for this week is missing.
func (s *Service) radarPass(ctx context.Context) {
	s.mu.Lock()
	queued := s.radarQueue
	s.radarQueue = nil
	s.mu.Unlock()
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, rs.radar_at, rs.weekly_week FROM users u LEFT JOIN radar_state rs ON rs.user_id = u.id
		 WHERE u.last_login_at > $1 OR EXISTS (SELECT 1 FROM plays p WHERE p.user_id = u.id AND p.started_at > $1) ORDER BY u.id`, s.now().AddDate(0, 0, -60))
	if err != nil {
		s.log.Warn("radar: list people", "err", err)
		return
	}
	type who struct {
		id    int64
		radar bool
		week  bool
	}
	var list []who
	cur := weekStart(s.now())
	for rows.Next() {
		var id int64
		var at, week *time.Time
		if err := rows.Scan(&id, &at, &week); err != nil {
			rows.Close()
			return
		}
		w := who{id: id, radar: at == nil || s.now().Sub(*at) > radarTTL || queued[id], week: week == nil || !today(*week).Equal(cur)}
		if w.radar || w.week {
			list = append(list, w)
		}
	}
	rows.Close()
	for id := range queued { // somebody who asked for a list is always served
		found := false
		for _, w := range list {
			found = found || w.id == id
		}
		if !found {
			list = append(list, who{id: id, radar: true, week: true})
		}
	}
	for _, w := range list {
		if ctx.Err() != nil {
			return
		}
		if w.radar {
			if err := s.BuildRadar(ctx, w.id); err != nil && ctx.Err() == nil {
				s.log.Warn("radar: build", "user", w.id, "err", err)
			}
		}
		if w.week {
			if err := s.BuildWeekly(ctx, w.id); err != nil && ctx.Err() == nil {
				s.log.Warn("radar: weekly list", "user", w.id, "err", err)
			}
		}
	}
}
