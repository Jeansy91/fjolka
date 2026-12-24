package discovery

import (
	"context"
	"math/rand/v2"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/metadata"
)

// FreshAlbum is an album offered on the Discover page. Reason is nil for
// random albums (no listening history to relate them to).
type FreshAlbum struct {
	Album  library.Album `json:"album"`
	Reason *Reason       `json:"reason"`
}

const (
	freshTasteArtists = 12
	freshPool         = 24
)

// Fresh returns albums by library artists the person never played (and doesn't
// dislike) that are
// similar to the artists they listen to most, each with the artist it is
// similar to. Without such artists (no history, no similarity data) random
// albums without a reason fill up.
func (e *Engine) Fresh(ctx context.Context, userID int64, limit int) ([]FreshAlbum, error) {
	limit = min(max(limit, 1), 20)
	taste, err := e.taste(ctx, userID)
	if err != nil {
		return nil, err
	}
	dis, err := e.loadDislikes(ctx, userID)
	if err != nil {
		return nil, err
	}
	var base []int64
	for _, t := range taste[:min(len(taste), freshTasteArtists)] {
		base = append(base, t.id)
	}
	type pickedAlbum struct {
		albumID, via int64
		viaName      string
	}
	var picked []pickedAlbum
	if len(base) > 0 {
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
			 WHERE other <> ALL($1) AND other <> ALL($4)
			   AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = other)
			   AND NOT EXISTS (SELECT 1 FROM plays p JOIN tracks t ON t.id = p.track_id WHERE p.user_id = $2 AND t.artist_id = other)
			   AND NOT EXISTS (SELECT 1 FROM likes l JOIN tracks t ON t.id = l.track_id WHERE l.user_id = $2 AND t.artist_id = other)
			 GROUP BY other
			 ORDER BY sum(w) DESC, other
			 LIMIT $3`, base, userID, freshPool, dis.dislikedArtists())
		if err != nil {
			return nil, err
		}
		type art struct {
			id, via int64
			viaName string
		}
		var arts []art
		for rows.Next() {
			var a art
			var name string
			if err := rows.Scan(&a.id, &a.via, &a.viaName, &name); err != nil {
				rows.Close()
				return nil, err
			}
			if metadata.IsVarious(name) || metadata.IsUnknown(name) {
				continue
			}
			arts = append(arts, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		// The best fit leads, the rest varies from visit to visit.
		if len(arts) > 1 {
			rest := arts[1:]
			rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		}
		if len(arts) > limit {
			arts = arts[:limit]
		}
		ids := make([]int64, len(arts))
		for i, a := range arts {
			ids[i] = a.id
		}
		// One album per artist: one with a cover, a big one.
		arows, err := e.pool.Query(ctx, `
			SELECT DISTINCT ON (artist_id) artist_id, id FROM albums
			 WHERE artist_id = ANY($1)
			 ORDER BY artist_id, (cover_path IS NOT NULL OR art_path IS NOT NULL) DESC, track_count DESC, id`, ids)
		if err != nil {
			return nil, err
		}
		albumOf := map[int64]int64{}
		for arows.Next() {
			var aid, id int64
			if err := arows.Scan(&aid, &id); err != nil {
				arows.Close()
				return nil, err
			}
			albumOf[aid] = id
		}
		arows.Close()
		if err := arows.Err(); err != nil {
			return nil, err
		}
		for _, a := range arts {
			if id, ok := albumOf[a.id]; ok {
				picked = append(picked, pickedAlbum{id, a.via, a.viaName})
			}
		}
	}

	var ids []int64
	why := map[int64]pickedAlbum{}
	for _, p := range picked {
		ids = append(ids, p.albumID)
		why[p.albumID] = p
	}
	if len(ids) < limit {
		more, err := e.lib.RandomAlbums(ctx, limit)
		if err != nil {
			return nil, err
		}
		for _, a := range more {
			if len(ids) >= limit {
				break
			}
			if _, dup := why[a.ID]; !dup && !contains(ids, a.ID) && dis.artists[a.Artist.ID] == 0 {
				ids = append(ids, a.ID)
			}
		}
	}
	albums, err := e.lib.AlbumsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]FreshAlbum, 0, len(albums))
	for _, a := range albums {
		f := FreshAlbum{Album: a}
		if p, ok := why[a.ID]; ok {
			f.Reason = &Reason{Code: ReasonSimilarArtist, ArtistID: p.via, ArtistName: p.viaName}
		}
		out = append(out, f)
	}
	return out, nil
}
