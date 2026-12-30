package library

import (
	"context"
	"slices"
	"sort"
	"strconv"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// MaxSimilar is the number of similar artists shown on an artist page.
const MaxSimilar = 12

// similarWeights say how much each source of the similarity graph counts
// when the sources are merged.
var similarWeights = []struct {
	source string
	weight float64
}{{"listenbrainz", 1.0}, {"lastfm", 0.9}, {"local", 0.7}}

// SimilarArtist is an artist that sounds like another one. Artists in the
// library carry the fields of an artist list item (id, cover, photo); the
// others only a name and, if known, a MusicBrainz ID.
type SimilarArtist struct {
	ID        *int64  `json:"id,omitempty"`
	Name      string  `json:"name"`
	MBID      *string `json:"mbid,omitempty"`
	InLibrary bool    `json:"inLibrary"`
	// CoverAlbumID, CoverRev, HasImage and ImageRev are as in Artist.
	CoverAlbumID *int64 `json:"coverAlbumId,omitempty"`
	CoverRev     int    `json:"coverRev"`
	HasImage     bool   `json:"hasImage"`
	ImageRev     int    `json:"imageRev"`
	// Sources are the services that call the artist similar.
	Sources []string `json:"sources"`
}

type similarGroup struct {
	id      int64
	mbid    string
	name    string
	score   float64
	sources map[string]bool
}

// SimilarArtists returns up to limit artists similar to the given one,
// merged over all sources: the weighted scores are added up, so an artist
// that several sources agree on ranks higher. Artists in the library come
// first, then the others, each by score.
func (l *Library) SimilarArtists(ctx context.Context, artistID int64, limit int) ([]SimilarArtist, error) {
	artistID, err := l.MainArtist(ctx, artistID)
	if err != nil {
		return nil, err
	}
	// The artist's own names, which a source may list as someone similar.
	var own []string
	if err := l.pool.QueryRow(ctx, `SELECT coalesce((SELECT array_append(string_to_array(alt_keys, E'\n'), name_key)
		FROM artists WHERE id = $1), '{}')`, artistID).Scan(&own); err != nil {
		return nil, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT s.source, coalesce(s.similar_mbid::text, ''), s.similar_name, s.score, coalesce(main_artist(s.similar_artist_id), 0)
		  FROM artist_similarity s
		 WHERE s.artist_id = $1`, artistID)
	if err != nil {
		return nil, err
	}
	type row struct {
		source, mbid, name string
		score              float64
		id                 int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.source, &r.mbid, &r.name, &r.score, &r.id); err != nil {
			rows.Close()
			return nil, err
		}
		if r.id == artistID || r.id == 0 && slices.Contains(own, textnorm.Fold(r.name)) {
			continue
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []SimilarArtist{}
	if len(all) == 0 {
		return out, nil
	}

	// Which resolved artists are still in the library, and how to show them.
	var ids []int64
	for _, r := range all {
		if r.id != 0 {
			ids = append(ids, r.id)
		}
	}
	lib := map[int64]Artist{}
	if len(ids) > 0 {
		arows, err := l.pool.Query(ctx, `
			SELECT `+artistCols+` FROM artists ar
			 WHERE ar.id = ANY($1)
			   AND (EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
			        OR EXISTS (SELECT 1 FROM tracks t WHERE t.artist_id = ar.id))`, ids)
		if err != nil {
			return nil, err
		}
		for arows.Next() {
			var a Artist
			if err := scanArtist(arows, &a); err != nil {
				arows.Close()
				return nil, err
			}
			lib[a.ID] = a
		}
		arows.Close()
		if err := arows.Err(); err != nil {
			return nil, err
		}
	}

	weight := map[string]float64{}
	for _, w := range similarWeights {
		weight[w.source] = w.weight
	}
	// Group the rows that name the same artist: by library ID, else by
	// MusicBrainz ID, else by folded name. Rows with a better identity go
	// first so that name-only rows can join their groups.
	groups := map[string]*similarGroup{}
	byName := map[string]*similarGroup{}
	for pass := 0; pass < 3; pass++ {
		for _, r := range all {
			_, inLib := lib[r.id]
			var key string
			switch {
			case pass == 0 && inLib:
				key = "i" + strconv.FormatInt(r.id, 10)
			case pass == 1 && !inLib && r.mbid != "":
				key = "m" + r.mbid
			case pass == 2 && !inLib && r.mbid == "":
				key = "n" + textnorm.Fold(r.name)
			default:
				continue
			}
			nameKey := textnorm.Fold(r.name)
			g := groups[key]
			if g == nil && pass > 0 {
				g = byName[nameKey] // the same artist under another identity
			}
			if g == nil {
				g = &similarGroup{name: r.name, mbid: r.mbid, sources: map[string]bool{}}
				if inLib {
					g.id = r.id
				}
				byName[nameKey] = g
			}
			groups[key] = g
			g.score += weight[r.source] * r.score
			g.sources[r.source] = true
		}
	}
	// A group can be reachable under several keys; list each once.
	seen := map[*similarGroup]bool{}
	var list []*similarGroup
	for _, g := range groups {
		if !seen[g] {
			seen[g] = true
			list = append(list, g)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a.id != 0) != (b.id != 0) {
			return a.id != 0
		}
		if a.score != b.score {
			return a.score > b.score
		}
		return a.name < b.name
	})
	for _, g := range list {
		if len(out) >= limit {
			break
		}
		it := SimilarArtist{Name: g.name, Sources: []string{}}
		for _, w := range similarWeights {
			if g.sources[w.source] {
				it.Sources = append(it.Sources, w.source)
			}
		}
		if g.id != 0 {
			a := lib[g.id]
			it.ID, it.Name, it.InLibrary = &a.ID, a.Name, true
			it.CoverAlbumID, it.CoverRev, it.HasImage, it.ImageRev = a.CoverAlbumID, a.CoverRev, a.HasImage, a.ImageRev
			if a.MBID != nil {
				it.MBID = a.MBID
			}
		}
		if it.MBID == nil && g.mbid != "" {
			m := g.mbid
			it.MBID = &m
		}
		out = append(out, it)
	}
	return out, nil
}
