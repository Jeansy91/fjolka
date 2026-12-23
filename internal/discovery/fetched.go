package discovery

import (
	"context"
	"sort"
	"time"

	"github.com/jeansy91/fjolka/internal/acquisition"
)

// Fresh fetched music: albums the person wished for or that were loaded for
// their mixes (acquisition source discovery) and that reached the library
// lately. Their unplayed tracks get a bonus in radios and mixes, and the
// discovery mix is sure to contain some.
const (
	// boostFresh is the score bonus of an unplayed track of a fresh fetched album.
	boostFresh = 0.35
	// freshWindow is how long an imported album counts as fresh.
	freshWindow = 30 * 24 * time.Hour
	// freshMixTracks is how many tracks of fresh albums the discovery mix holds
	// at least (if there are that many unplayed ones), freshPerAlbum at most per album.
	freshMixTracks = 8
	freshPerAlbum  = 3
)

// freshTrack is a track of a fresh fetched album.
type freshTrack struct {
	albumID int64
	// via is the library artist the album was suggested for (weekly list), "" if unknown.
	via     string
	trackNo int
	listens *int64
}

// freshFetched returns the tracks of the library albums that were imported in
// the last 30 days for the person (requests, new releases of monitored
// artists and albums loaded for the mixes), by track id. Older albums of
// monitored artists (source catalog) are not new music and are left out.
func (e *Engine) freshFetched(ctx context.Context, userID int64) (map[int64]freshTrack, error) {
	out := map[int64]freshTrack{}
	if userID == 0 {
		return out, nil
	}
	rows, err := e.pool.Query(ctx, `
		SELECT t.id, t.album_id, coalesce(wp.via_name, ''), coalesce(t.track_no, 0), pop.listens
		  FROM wanted_albums w
		  JOIN albums al ON al.release_group_mbid = w.release_group_mbid
		  JOIN tracks t ON t.album_id = al.id
		  LEFT JOIN track_popularity pop ON pop.track_id = t.id
		  LEFT JOIN LATERAL (SELECT via_name FROM weekly_picks p
		                      WHERE p.user_id = $1 AND p.release_group_mbid = w.release_group_mbid AND w.source = '`+acquisition.SourceDiscovery+`'
		                      ORDER BY p.week DESC LIMIT 1) wp ON true
		 WHERE w.requested_by = $1 AND w.status = '`+acquisition.WantedStatusImported+`'
		   AND w.source IN ('`+acquisition.SourceDiscovery+`', '`+acquisition.SourceRequest+`', '`+acquisition.SourceNewRelease+`')
		   AND w.status_changed_at > $2`, userID, e.now().Add(-freshWindow))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var f freshTrack
		if err := rows.Scan(&id, &f.albumID, &f.via, &f.trackNo, &f.listens); err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, rows.Err()
}

// freshSample picks up to freshMixTracks unplayed tracks of fresh albums among
// the candidates: at most freshPerAlbum per album, spread over the albums in
// turns, lower track numbers (then better known ones) first.
func freshSample(cands map[int64]*cand) []*cand {
	byAlbum := map[int64][]*cand{}
	for _, c := range cands {
		if c.fresh != nil && c.plays == 0 && !c.liked {
			byAlbum[c.fresh.albumID] = append(byAlbum[c.fresh.albumID], c)
		}
	}
	albums := make([]int64, 0, len(byAlbum))
	for id, l := range byAlbum {
		albums = append(albums, id)
		sort.Slice(l, func(i, j int) bool {
			a, b := l[i], l[j]
			if (a.fresh.trackNo == 0) != (b.fresh.trackNo == 0) {
				return b.fresh.trackNo == 0
			}
			if a.fresh.trackNo != b.fresh.trackNo {
				return a.fresh.trackNo < b.fresh.trackNo
			}
			if la, lb := listensOf(a), listensOf(b); la != lb {
				return la > lb
			}
			return a.id < b.id
		})
	}
	sort.Slice(albums, func(i, j int) bool { return albums[i] < albums[j] })
	var out []*cand
	for round := 0; round < freshPerAlbum; round++ {
		for _, id := range albums {
			if len(out) >= freshMixTracks {
				return out
			}
			if l := byAlbum[id]; round < len(l) {
				out = append(out, l[round])
			}
		}
	}
	return out
}

// weave puts the tracks into an ordered mix, spread evenly and never next to
// a track of the same artist (as far as the mix allows).
func weave(order, ins []*cand) []*cand {
	out := append([]*cand(nil), order...)
	n := len(ins)
	for k, c := range ins {
		total := len(out) + n - k
		pos := min(len(out), (k+1)*total/(n+1))
		at := -1
		for d := 0; d <= len(out) && at < 0; d++ {
			p := (pos + d) % (len(out) + 1)
			if (p == 0 || out[p-1].artistID != c.artistID) && (p == len(out) || out[p].artistID != c.artistID) {
				at = p
			}
		}
		if at < 0 {
			at = pos
		}
		out = append(out, nil)
		copy(out[at+1:], out[at:])
		out[at] = c
	}
	return out
}
