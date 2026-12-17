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
	// Fresh are library artists the person never played that are similar to
	// the ones they play most.
	Fresh []Station `json:"fresh"`
}

// Stations lists the radio seeds for a user.
func (e *Engine) Stations(ctx context.Context, userID int64) (Stations, error) {
	out := Stations{Top: []Station{}, Liked: []Station{}, Fresh: []Station{}}

	// Top artists.
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, count(*)::int, ar.name
		  FROM plays p JOIN tracks t ON t.id = p.track_id JOIN artists ar ON ar.id = t.artist_id
		 WHERE p.user_id = $1 AND NOT p.skipped AND p.started_at > now() - $2::interval
		 GROUP BY t.artist_id, ar.name
		 ORDER BY count(*) DESC, t.artist_id
		 LIMIT $3`, userID, "90 days", maxStations*2)
	if err != nil {
		return out, err
	}
	var topIDs []int64
	topCount := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		var name string
		if err := rows.Scan(&id, &n, &name); err != nil {
			rows.Close()
			return out, err
		}
		if metadata.IsVarious(name) || metadata.IsUnknown(name) || len(topIDs) >= maxStations {
			continue
		}
		topIDs = append(topIDs, id)
		topCount[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	seen := map[int64]bool{}
	for _, id := range topIDs {
		seen[id] = true
	}

	// Artists of liked songs.
	rows, err = e.pool.Query(ctx, `
		SELECT artist_id, title, name FROM (
		  SELECT DISTINCT ON (t.artist_id) t.artist_id, t.title, ar.name, l.created_at
		    FROM likes l JOIN tracks t ON t.id = l.track_id JOIN artists ar ON ar.id = t.artist_id
		   WHERE l.user_id = $1
		   ORDER BY t.artist_id, l.created_at DESC) x
		 ORDER BY created_at DESC
		 LIMIT $2`, userID, maxStations*3)
	if err != nil {
		return out, err
	}
	var likedIDs []int64
	likedTitle := map[int64]string{}
	for rows.Next() {
		var id int64
		var title, name string
		if err := rows.Scan(&id, &title, &name); err != nil {
			rows.Close()
			return out, err
		}
		if metadata.IsVarious(name) || metadata.IsUnknown(name) {
			continue
		}
		likedTitle[id] = title
		if seen[id] || len(likedIDs) >= maxStations {
			continue
		}
		likedIDs = append(likedIDs, id)
		seen[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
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
		seenList := make([]int64, 0, len(seen))
		for id := range seen {
			seenList = append(seenList, id)
		}
		rows, err = e.pool.Query(ctx, `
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

	all := make([]int64, 0, len(topIDs)+len(likedIDs)+len(freshList))
	all = append(all, topIDs...)
	all = append(all, likedIDs...)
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
	for _, id := range likedIDs {
		if a, ok := byID[id]; ok {
			out.Liked = append(out.Liked, Station{Kind: KindArtist, Artist: a, Reason: StationReason{Code: StationLikedSong, TrackTitle: likedTitle[id]}})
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
