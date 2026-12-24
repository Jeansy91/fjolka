package acquisition

import (
	"cmp"
	"context"
	"strings"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// SongHit is a recording from a MusicBrainz search.
type SongHit struct {
	MBID       string  `json:"mbid"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	ArtistMBID *string `json:"artistMbid"`
	LengthMs   int     `json:"lengthMs"`
	Score      int     `json:"score"`
	// Album is the album (release group) the song is best known from; nil
	// when MusicBrainz lists no release of the recording.
	Album *Album `json:"album"`
	// LibraryTrackID is set when a track of the library has the recording's ID
	// (Deezer hits: the same title and artist).
	LibraryTrackID *int64 `json:"libraryTrackId"`
	// DeezerID is only set in Deezer search results.
	DeezerID string `json:"deezerId,omitempty"`
}

// searchSongs looks up recordings for a Lucene query, drops duplicates and
// marks the albums and the songs that are in the library.
func (s *Service) searchSongs(ctx context.Context, query string, limit int) ([]SongHit, error) {
	key := cacheKey("mb-recording", query, limit)
	var recs []musicbrainz.Recording
	hit := s.found.get(key, s.now(), &recs)
	if !hit {
		// Ask for more than needed; duplicates are dropped afterwards.
		var err error
		if recs, err = s.mb.SearchRecordings(ctx, query, min(limit*2, 25)); err != nil {
			return nil, s.mbError(ctx, err)
		}
	}
	songs := dedupeSongs(recs)
	if len(songs) > limit {
		songs = songs[:limit]
	}

	var albums []Album
	var groups []musicbrainz.ReleaseGroup
	ids := make([]string, 0, len(songs))
	for _, h := range songs {
		ids = append(ids, h.MBID)
		if h.Album != nil {
			albums = append(albums, *h.Album)
		}
	}
	if err := s.markAlbums(ctx, albums, nil); err != nil {
		return nil, err
	}
	// markAlbums works on a copy; hand the marks back and remember the groups.
	status := map[string]Album{}
	for _, a := range albums {
		status[a.MBID] = a
	}
	for _, h := range songs {
		if h.Album == nil {
			continue
		}
		a := status[h.Album.MBID]
		h.Album.Status, h.Album.Library = a.Status, a.Library
		groups = append(groups, musicbrainz.ReleaseGroup{
			ID: a.MBID, Title: a.Title, PrimaryType: a.PrimaryType, SecondaryTypes: a.SecondaryTypes,
			FirstReleaseDate: a.FirstReleaseDate, ArtistCredit: creditFor(a),
		})
	}
	// An answer from memory was stored when it came.
	if !hit {
		if err := s.cacheGroups(ctx, groups); err != nil {
			return nil, err
		}
		s.found.put(key, s.now(), recs)
	}

	if len(ids) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT mbid::text, min(id) FROM tracks WHERE mbid = ANY($1::uuid[]) GROUP BY mbid`, ids)
		if err != nil {
			return nil, err
		}
		inLib := map[string]int64{}
		for rows.Next() {
			var id string
			var t int64
			if err := rows.Scan(&id, &t); err != nil {
				rows.Close()
				return nil, err
			}
			inLib[id] = t
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for i := range songs {
			if t, ok := inLib[songs[i].MBID]; ok {
				songs[i].LibraryTrackID = &t
			}
		}
	}
	return songs, nil
}

// creditFor rebuilds the artist credit that cacheGroups stores.
func creditFor(a Album) []musicbrainz.Credit {
	c := musicbrainz.Credit{Name: a.Artist}
	if a.ArtistMBID != nil {
		c.Artist = musicbrainz.Artist{ID: *a.ArtistMBID, Name: a.Artist}
	}
	return []musicbrainz.Credit{c}
}

// dedupeSongs turns recordings into hits. Recordings with the same title and
// artist count once; the best score wins, and on a tie the one with an album.
// The order of the first appearance is kept.
func dedupeSongs(recs []musicbrainz.Recording) []SongHit {
	out := []SongHit{}
	at := map[string]int{}
	for _, r := range recs {
		h := songFromRecording(r)
		key := titleKey(h.Title) + "\x00" + textnorm.Fold(h.Artist)
		i, seen := at[key]
		if !seen {
			at[key] = len(out)
			out = append(out, h)
			continue
		}
		if h.Score > out[i].Score || (h.Score == out[i].Score && out[i].Album == nil && h.Album != nil) {
			out[i] = h
		}
	}
	return out
}

func songFromRecording(r musicbrainz.Recording) SongHit {
	h := SongHit{
		MBID: strings.ToLower(r.ID), Title: r.Title, Artist: musicbrainz.CreditName(r.ArtistCredit),
		LengthMs: r.Length, Score: r.Score,
	}
	if len(r.ArtistCredit) > 0 && r.ArtistCredit[0].Artist.ID != "" {
		id := strings.ToLower(r.ArtistCredit[0].Artist.ID)
		h.ArtistMBID = &id
	}
	if rel, ok := pickRelease(r.Releases); ok {
		g := rel.ReleaseGroup
		if len(g.ArtistCredit) == 0 {
			g.ArtistCredit = r.ArtistCredit
		}
		if g.FirstReleaseDate == "" {
			g.FirstReleaseDate = cmp.Or(rel.Date, r.FirstReleaseDate)
		}
		a := albumFromGroup(g)
		h.Album = &a
	}
	return h
}

// releaseTier ranks a release as the album of a song, 0 being best: an
// official album without secondary types (so no compilation or live album),
// then an official single or EP, then the same unofficially, then the rest.
func releaseTier(r musicbrainz.Release) int {
	g := r.ReleaseGroup
	plain := len(g.SecondaryTypes) == 0
	official := r.Status == "Official"
	switch {
	case official && plain && g.PrimaryType == "Album":
		return 0
	case official && plain && (g.PrimaryType == "Single" || g.PrimaryType == "EP"):
		return 1
	case plain && (g.PrimaryType == "Album" || g.PrimaryType == "Single" || g.PrimaryType == "EP"):
		return 2
	}
	return 3
}

// pickRelease chooses the release a song is shown with: the best tier, then
// the explicit edition over an unmarked one over a clean, edited or censored
// one, then the earliest date (releases without a date come last), then MusicBrainz's order.
func pickRelease(rels []musicbrainz.Release) (musicbrainz.Release, bool) {
	best := -1
	for i, r := range rels {
		if r.ReleaseGroup.ID == "" {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		b := rels[best]
		if c := cmp.Compare(releaseTier(r), releaseTier(b)); c != 0 {
			if c < 0 {
				best = i
			}
			continue
		}
		if c := cmp.Compare(edition.OfDisambiguation(r.Disambiguation).Rank(), edition.OfDisambiguation(b.Disambiguation).Rank()); c != 0 {
			if c > 0 {
				best = i
			}
			continue
		}
		if r.Date != "" && (b.Date == "" || r.Date < b.Date) {
			best = i
		}
	}
	if best < 0 {
		return musicbrainz.Release{}, false
	}
	return rels[best], true
}
