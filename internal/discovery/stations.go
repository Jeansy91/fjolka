package discovery

import (
	"context"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/metadata"
)

// Codes of station reasons.
const (
	StationTopArtist = "top_artist" // you played the artist a lot lately
	StationLikedSong = "liked_song" // you liked a song of the artist
	StationNew       = "new_for_you"
)

const (
	topWindow      = 90 * 24 * time.Hour
	maxStations    = 12
	maxNewStations = 8
)

// StationReason says why a station is offered.
type StationReason struct {
	Code string `json:"code"`
	// PlayCount (top_artist): plays that were not skipped in the last 90 days.
	PlayCount int `json:"playCount,omitempty"`
	// TrackTitle (liked_song): the song liked most recently.
	TrackTitle string `json:"trackTitle,omitempty"`
	// ArtistID and ArtistName (new_for_you): the artist it is similar to.
	ArtistID   int64  `json:"artistId,omitempty"`
	ArtistName string `json:"artistName,omitempty"`
}

// Station is a seed for the radio page. Only artist stations exist so far.
type Station struct {
	Kind   string         `json:"kind"`
	Artist library.Artist `json:"artist"`
	Reason StationReason  `json:"reason"`
}

// Stations are the seeds offered on the radio page. An artist appears in
// the first section that has it.
type Stations struct {
	// Top are the most played artists of the last 90 days.
	Top []Station `json:"top"`
	// Liked are artists of recently liked songs.
	Liked []Station `json:"liked"`
	// LikedMore says whether more liked artists follow the ones in Liked.
	LikedMore bool `json:"likedMore"`
	// Fresh are library artists the person never played that are similar to
	// the ones they play most.
	Fresh []Station `json:"fresh"`
}

// topArtists returns the most played artists of the last 90 days, with their
// play counts. Various and unknown artists are skipped.
func (e *Engine) topArtists(ctx context.Context, userID int64) ([]int64, map[int64]int, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, count(*)::int, ar.name
		  FROM plays p JOIN tracks t ON t.id = p.track_id JOIN artists ar ON ar.id = t.artist_id
		 WHERE p.user_id = $1 AND NOT p.skipped AND p.started_at > now() - $2::interval
		 GROUP BY t.artist_id, ar.name
		 ORDER BY count(*) DESC, t.artist_id
		 LIMIT $3`, userID, "90 days", maxStations*2)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	topIDs := []int64{}
	topCount := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		var name string
		if err := rows.Scan(&id, &n, &name); err != nil {
			return nil, nil, err
		}
		if metadata.IsVarious(name) || metadata.IsUnknown(name) || len(topIDs) >= maxStations {
			continue
		}
		topIDs = append(topIDs, id)
		topCount[id] = n
	}
	return topIDs, topCount, rows.Err()
}

// LikedStations lists artists of liked songs, newest like first (by day, so
// likes synced one by one still count as one batch), then by the number of
// liked songs, then in a stable per-user shuffled order (so a bulk
// import with one timestamp does not come out alphabetical). Artists of the
// top section are left out. more says whether items follow after this page.
func (e *Engine) LikedStations(ctx context.Context, userID int64, offset, limit int) ([]Station, bool, error) {
	topIDs, _, err := e.topArtists(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	return e.likedStations(ctx, userID, topIDs, offset, limit)
}

// likedStations is LikedStations with the top artists already known. Various
// and unknown artists are dropped while reading, so offset and limit count
// only artists that are offered.
func (e *Engine) likedStations(ctx context.Context, userID int64, topIDs []int64, offset, limit int) ([]Station, bool, error) {
	if offset < 0 {
		offset = 0
	}
	if limit < 1 {
		return []Station{}, false, nil
	}
	if topIDs == nil {
		topIDs = []int64{}
	}
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, ar.name,
		       (array_agg(t.title ORDER BY l.created_at DESC, t.id))[1],
		       max(l.created_at) AS last_liked, count(*) AS n
		  FROM likes l JOIN tracks t ON t.id = l.track_id JOIN artists ar ON ar.id = t.artist_id
		 WHERE l.user_id = $1 AND t.artist_id <> ALL($2)
		 GROUP BY t.artist_id, ar.name
		 ORDER BY date_trunc('day', max(l.created_at)) DESC, n DESC, md5(t.artist_id::text || ':' || $1::bigint::text), t.artist_id`,
		userID, topIDs)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var ids []int64
	title := map[int64]string{}
	more := false
	skipped := 0
	for rows.Next() {
		var id int64
		var name, t string
		var last time.Time
		var n int
		if err := rows.Scan(&id, &name, &t, &last, &n); err != nil {
			return nil, false, err
		}
		if metadata.IsVarious(name) || metadata.IsUnknown(name) {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		if len(ids) >= limit {
			more = true
			break
		}
		ids = append(ids, id)
		title[id] = t
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	artists, err := e.lib.ArtistsByIDs(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	byID := make(map[int64]library.Artist, len(artists))
	for _, a := range artists {
		byID[a.ID] = a
	}
	out := make([]Station, 0, len(ids))
	for _, id := range ids {
		if a, ok := byID[id]; ok {
			out = append(out, Station{Kind: KindArtist, Artist: a, Reason: StationReason{Code: StationLikedSong, TrackTitle: title[id]}})
		}
	}
	return out, more, nil
}

// Stations lists the radio seeds for a user.
func (e *Engine) Stations(ctx context.Context, userID int64) (Stations, error) {
	out := Stations{Top: []Station{}, Liked: []Station{}, Fresh: []Station{}}

	topIDs, topCount, err := e.topArtists(ctx, userID)
	if err != nil {
		return out, err
	}
	seen := map[int64]bool{}
	for _, id := range topIDs {
		seen[id] = true
	}

	// Artists of liked songs: the first page.
	liked, more, err := e.likedStations(ctx, userID, topIDs, 0, maxStations)
	if err != nil {
		return out, err
	}
	out.Liked, out.LikedMore = liked, more
	likedIDs := make([]int64, 0, len(liked))
	for _, st := range liked {
		likedIDs = append(likedIDs, st.Artist.ID)
		seen[st.Artist.ID] = true
	}

	// New for you: similar to the favourite artists, never played.
	base := topIDs
	if len(base) == 0 {
		base = likedIDs
	}
	if len(base) > 8 {
		base = base[:8]
	}
	type fresh struct {
		id, via int64
		viaName string
	}
	var freshList []fresh
	if len(base) > 0 {
		dis, err := e.loadDislikes(ctx, userID)
		if err != nil {
			return out, err
		}
		seenList := dis.dislikedArtists() // artists with net dislikes are not new for you
		for id := range seen {
			seenList = append(seenList, id)
		}
		rows, err := e.pool.Query(ctx, `
			SELECT other, (array_agg(via ORDER BY w DESC))[1], (array_agg(via_name ORDER BY w DESC))[1], max(oname)
			  FROM (SELECT s.similar_artist_id AS other, s.artist_id AS via, vn.name AS via_name, o.name AS oname,
			               (CASE s.source WHEN 'listenbrainz' THEN 1.0 WHEN 'lastfm' THEN 0.9 ELSE 0.7 END * s.score) AS w
			          FROM artist_similarity s
			          JOIN artists vn ON vn.id = s.artist_id JOIN artists o ON o.id = s.similar_artist_id
			         WHERE s.artist_id = ANY($1) AND s.similar_artist_id IS NOT NULL
			        UNION ALL
			        SELECT s.artist_id, s.similar_artist_id, vn.name, o.name,
			               (CASE s.source WHEN 'listenbrainz' THEN 1.0 WHEN 'lastfm' THEN 0.9 ELSE 0.7 END * s.score)
			          FROM artist_similarity s
			          JOIN artists vn ON vn.id = s.similar_artist_id JOIN artists o ON o.id = s.artist_id
			         WHERE s.similar_artist_id = ANY($1)) x
			 WHERE other <> ALL($2)
			   AND EXISTS (SELECT 1 FROM tracks t WHERE t.artist_id = other)
			   AND NOT EXISTS (SELECT 1 FROM plays p JOIN tracks t ON t.id = p.track_id WHERE p.user_id = $3 AND t.artist_id = other)
			 GROUP BY other
			 ORDER BY sum(w) DESC, other
			 LIMIT $4`, base, seenList, userID, maxNewStations*3)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var f fresh
			var oname string
			if err := rows.Scan(&f.id, &f.via, &f.viaName, &oname); err != nil {
				rows.Close()
				return out, err
			}
			if metadata.IsVarious(oname) || metadata.IsUnknown(oname) || len(freshList) >= maxNewStations {
				continue
			}
			freshList = append(freshList, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}

	all := make([]int64, 0, len(topIDs)+len(freshList))
	all = append(all, topIDs...)
	for _, f := range freshList {
		all = append(all, f.id)
	}
	artists, err := e.lib.ArtistsByIDs(ctx, all)
	if err != nil {
		return out, err
	}
	byID := make(map[int64]library.Artist, len(artists))
	for _, a := range artists {
		byID[a.ID] = a
	}
	for _, id := range topIDs {
		if a, ok := byID[id]; ok {
			out.Top = append(out.Top, Station{Kind: KindArtist, Artist: a, Reason: StationReason{Code: StationTopArtist, PlayCount: topCount[id]}})
		}
	}
	for _, f := range freshList {
		if a, ok := byID[f.id]; ok {
			out.Fresh = append(out.Fresh, Station{Kind: KindArtist, Artist: a,
				Reason: StationReason{Code: StationNew, ArtistID: f.via, ArtistName: f.viaName}})
		}
	}
	return out, nil
}
