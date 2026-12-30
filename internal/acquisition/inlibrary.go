package acquisition

// Whether a downloaded album is in the library already. MusicBrainz IDs alone
// don't tell: it merges release groups, and it has albums twice.

import (
	"context"
	"slices"
	"strings"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// sameSongMS is how far the lengths of one song may differ between two
// release groups of the same album.
const sameSongMS = 5000

// inLibrary reports whether the library has the album already: by the wanted
// release group, by the group or ID of the release (the wanted group may have
// been merged into it), by artist and title, or as the same songs under
// another release group. The last is a guess, so a release an admin chose by
// hand (byHand) isn't held back by it.
func (s *Service) inLibrary(ctx context.Context, group string, rel *musicbrainz.Release, byHand bool) (bool, error) {
	key := textnorm.Fold(musicbrainz.CreditName(rel.ArtistCredit)) + "\x1f" + textnorm.Fold(rel.Title)
	var hit bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid OR release_group_mbid = nullif($4::text, '')::uuid
		                  OR mbid = $2::uuid OR album_key = $3 OR album_key = 'mb:' || $2)`,
		group, rel.ID, key, rel.ReleaseGroup.ID).Scan(&hit)
	if err != nil || hit || byHand {
		return hit, err
	}
	return s.sameAlbumInLibrary(ctx, rel)
}

// chosenByHand reports whether an admin chose the release of this download.
// Leftover items (Files set) always come with a release, mostly one the
// matcher chose, and don't record who did: they count as not chosen.
func (j importJob) chosenByHand() bool { return j.Forced != "" && j.Files == nil }

type song struct {
	title string // folded
	ms    int    // 0 if unknown
}

// sameAlbumInLibrary reports whether an album of the same artist and title has
// the songs of the release, with or without its videos. Artist and title alone don't make it the same
// album: there are several self-titled albums, live versions and re-recordings.
func (s *Service) sameAlbumInLibrary(ctx context.Context, rel *musicbrainz.Release) (bool, error) {
	tracks := importer.Tracks(rel)
	if len(tracks) == 0 {
		return false, nil
	}
	songs := slices.DeleteFunc(slices.Clone(tracks), func(t importer.Track) bool { return t.Video })
	name := textnorm.Fold(musicbrainz.CreditName(rel.ArtistCredit))
	var artistID string
	if len(rel.ArtistCredit) > 0 {
		artistID = rel.ArtistCredit[0].Artist.ID
	}
	title := textnorm.Fold(rel.Title)
	rows, err := s.pool.Query(ctx, `
		SELECT al.id, al.title, ar.name, coalesce(ar.alt_keys, ''), coalesce(ar.mbid::text, ''), t.title, t.duration_ms
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id JOIN tracks t ON t.album_id = al.id
		 WHERE al.title_key IN ($1, '')`, title)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	albums := map[int64][]song{}
	for rows.Next() {
		var id int64
		var albumTitle, artist, others, mbid, trackTitle string
		var ms int
		if err := rows.Scan(&id, &albumTitle, &artist, &others, &mbid, &trackTitle, &ms); err != nil {
			return false, err
		}
		sameArtist := textnorm.Fold(artist) == name || slices.Contains(strings.Split(others, "\n"), name)
		if mbid != "" && artistID != "" {
			sameArtist = strings.EqualFold(mbid, artistID)
		}
		if sameArtist && textnorm.Fold(albumTitle) == title {
			albums[id] = append(albums[id], song{textnorm.Fold(trackTitle), ms})
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, have := range albums {
		if sameSongs(tracks, have) || sameSongs(songs, have) {
			return true, nil
		}
	}
	return false, nil
}

// sameSongs reports whether an album with the songs have is the one with the
// tracks: about as many songs (10 % apart at most), and at least 90 % of the
// tracks are among them by title and, where both are known, length.
func sameSongs(tracks []importer.Track, have []song) bool {
	n := len(tracks)
	if max(n-len(have), len(have)-n)*10 > n {
		return false
	}
	used := make([]bool, len(have))
	found := 0
	for _, t := range tracks {
		title := textnorm.Fold(t.Title)
		for i, h := range have {
			if !used[i] && h.title == title && (h.ms == 0 || t.LengthMS == 0 || max(h.ms-t.LengthMS, t.LengthMS-h.ms) <= sameSongMS) {
				used[i] = true
				found++
				break
			}
		}
	}
	return found*10 >= n*9
}
