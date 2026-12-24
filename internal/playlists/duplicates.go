package playlists

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// maxDurationDiff is how much the lengths of the same song on two albums may
// differ (the same tolerance as playlist import).
const maxDurationDiff = 12000

// Duplicate is a song to be added that the playlist has already.
type Duplicate struct {
	TrackID  int64 // the song to be added
	Existing int64 // the song of the playlist it matches
}

// DuplicatesError is returned by AddSongs when it was asked to check and some
// songs are in the playlist already. Nothing was added.
type DuplicatesError struct {
	Duplicates []Duplicate
}

func (e *DuplicatesError) Error() string { return "some songs are in the playlist already" }

// dupSong is what tells whether two tracks are the same song.
type dupSong struct {
	ID         int64
	Title      string
	Artist     string // track artist
	DurationMS int
	MBID       string // recording id, may be empty
}

// songName is the key of a song across albums.
type songName struct{ title, artist string }

// findDuplicates returns the songs of want that are in have (the playlist in
// order), in the order of want. Two tracks are the same song when they have the
// same id or recording id, or the same title and artist keys and about the same
// length. The entry of the same id is preferred, else the first one.
func findDuplicates(have, want []dupSong) []Duplicate {
	// Keys are cached per artist, and title keys are only computed for songs
	// of a wanted artist: playlists can have thousands of songs.
	artistKeys := map[string]string{}
	artistKey := func(name string) string {
		k, ok := artistKeys[name]
		if !ok {
			k = textnorm.ArtistKey(name)
			artistKeys[name] = k
		}
		return k
	}
	wanted := map[string]bool{}
	for _, w := range want {
		if k := artistKey(w.Artist); k != "" {
			wanted[k] = true
		}
	}

	// Indexes into have; a repeated id adds nothing to its first entry.
	byID := map[int64]int{}
	byMBID := map[string]int{}
	byName := map[songName][]int{}
	for i, h := range have {
		if _, ok := byID[h.ID]; ok {
			continue
		}
		byID[h.ID] = i
		if h.MBID != "" {
			if _, ok := byMBID[h.MBID]; !ok {
				byMBID[h.MBID] = i
			}
		}
		if a := artistKey(h.Artist); wanted[a] {
			if t := textnorm.SongKey(h.Title); t != "" {
				byName[songName{t, a}] = append(byName[songName{t, a}], i)
			}
		}
	}

	var out []Duplicate
	for _, w := range want {
		if _, ok := byID[w.ID]; ok {
			out = append(out, Duplicate{TrackID: w.ID, Existing: w.ID})
			continue
		}
		first := len(have)
		if i, ok := byMBID[w.MBID]; ok && w.MBID != "" {
			first = i
		}
		// An empty artist or title key is never in byName.
		for _, i := range byName[songName{textnorm.SongKey(w.Title), artistKey(w.Artist)}] {
			if sameLength(w.DurationMS, have[i].DurationMS) {
				first = min(first, i)
				break
			}
		}
		if first < len(have) {
			out = append(out, Duplicate{TrackID: w.ID, Existing: have[first].ID})
		}
	}
	return out
}

// sameLength reports whether two lengths fit; an unknown one (0) always does.
func sameLength(a, b int) bool {
	return a == 0 || b == 0 || max(a-b, b-a) <= maxDurationDiff
}

const dupColumns = `t.id, t.title, ar.name, t.duration_ms, coalesce(t.mbid::text, '')`

func dupSongs(ctx context.Context, tx pgx.Tx, sql string, arg any) ([]dupSong, error) {
	rows, err := tx.Query(ctx, sql, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[dupSong])
}

// checkDuplicates fails with a *DuplicatesError if a song is in the playlist
// already. It compares the songs with the playlist only, not with each other.
func checkDuplicates(ctx context.Context, tx pgx.Tx, id int64, songs []int64) error {
	have, err := dupSongs(ctx, tx, `
		SELECT `+dupColumns+`
		  FROM playlist_tracks pt
		  JOIN tracks t ON t.id = pt.track_id
		  JOIN artists ar ON ar.id = t.artist_id
		 WHERE pt.playlist_id = $1 ORDER BY pt.position`, id)
	if err != nil {
		return fmt.Errorf("read playlist songs: %w", err)
	}
	want, err := dupSongs(ctx, tx, `
		SELECT `+dupColumns+`
		  FROM unnest($1::bigint[]) WITH ORDINALITY AS w(id, ord)
		  JOIN tracks t ON t.id = w.id
		  JOIN artists ar ON ar.id = t.artist_id
		 ORDER BY w.ord`, songs)
	if err != nil {
		return fmt.Errorf("read songs to add: %w", err)
	}
	if d := findDuplicates(have, want); len(d) > 0 {
		return &DuplicatesError{Duplicates: d}
	}
	return nil
}
