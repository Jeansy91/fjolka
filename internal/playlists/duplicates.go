package playlists

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/library"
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
	// Title keys are only computed for songs of a wanted artist: playlists can
	// have thousands of songs.
	artistKey := cachedArtistKey()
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

// cachedArtistKey is textnorm.ArtistKey, computed once per name.
func cachedArtistKey() func(string) string {
	keys := map[string]string{}
	return func(name string) string {
		k, ok := keys[name]
		if !ok {
			k = textnorm.ArtistKey(name)
			keys[name] = k
		}
		return k
	}
}

// groupDuplicates returns the songs that are in the list (a playlist in order)
// more than once, as groups of indexes: groups by their first entry, indexes
// ascending. An entry joins a group that has its id or recording id, or its
// title and artist keys with a length close to the group's.
//
// The group's length is the first known one, not that of every member: 200, 212
// and 224 s must not chain into one group, since entries of a group are offered
// for removal.
func groupDuplicates(songs []dupSong) [][]int {
	type group struct {
		entries []int
		length  int // the first known length, 0 while there is none
	}
	var groups []*group
	artistKey := cachedArtistKey()
	titleKeys := map[int64]string{}
	byID := map[int64]*group{}
	byMBID := map[string]*group{}
	byName := map[songName][]*group{}
	for i, s := range songs {
		title, ok := titleKeys[s.ID]
		if !ok {
			title = textnorm.SongKey(s.Title)
			titleKeys[s.ID] = title
		}
		name := songName{title, artistKey(s.Artist)}
		named := name.title != "" && name.artist != ""

		g := byID[s.ID]
		if g == nil && s.MBID != "" {
			g = byMBID[s.MBID]
		}
		if g == nil && named {
			for _, c := range byName[name] {
				if sameLength(s.DurationMS, c.length) {
					g = c
					break
				}
			}
		}
		if g == nil {
			g = &group{}
			groups = append(groups, g)
		}
		g.entries = append(g.entries, i)
		if g.length == 0 {
			g.length = s.DurationMS
		}
		if _, ok := byID[s.ID]; !ok {
			byID[s.ID] = g
		}
		if _, ok := byMBID[s.MBID]; !ok && s.MBID != "" {
			byMBID[s.MBID] = g
		}
		if named && !slices.Contains(byName[name], g) {
			byName[name] = append(byName[name], g)
		}
	}
	var out [][]int
	for _, g := range groups {
		if len(g.entries) > 1 {
			out = append(out, g.entries)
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

// playlistSongs reads the entries of a playlist in order.
func playlistSongs(ctx context.Context, tx pgx.Tx, id int64) ([]dupSong, error) {
	songs, err := dupSongs(ctx, tx, `
		SELECT `+dupColumns+`
		  FROM playlist_tracks pt
		  JOIN tracks t ON t.id = pt.track_id
		  JOIN artists ar ON ar.id = t.artist_id
		 WHERE pt.playlist_id = $1 ORDER BY pt.position`, id)
	if err != nil {
		return nil, fmt.Errorf("read playlist songs: %w", err)
	}
	return songs, nil
}

// checkDuplicates fails with a *DuplicatesError if a song is in the playlist
// already. It compares the songs with the playlist only, not with each other.
func checkDuplicates(ctx context.Context, tx pgx.Tx, id int64, songs []int64) error {
	have, err := playlistSongs(ctx, tx, id)
	if err != nil {
		return err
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

// DuplicateEntry is one entry of a playlist whose song is there more than once.
type DuplicateEntry struct {
	Position int           `json:"position"` // 0-based, in the list as read
	Track    library.Track `json:"track"`
}

// DuplicateGroup holds the entries of one song, in playlist order.
type DuplicateGroup struct {
	Keep    int              `json:"keep"` // the position suggested to keep
	Entries []DuplicateEntry `json:"entries"`
}

// Duplicates returns the songs that one of the person's playlists has more than
// once, also from other albums, by the rules of the check in AddSongs.
func (s *Store) Duplicates(ctx context.Context, userID, id int64) ([]DuplicateGroup, error) {
	songs, err := s.ownSongs(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	groups := groupDuplicates(songs)
	var ids []int64
	for _, g := range groups {
		for _, i := range g {
			ids = append(ids, songs[i].ID)
		}
	}
	tracks, err := s.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return nil, fmt.Errorf("load duplicate songs: %w", err)
	}
	byID := make(map[int64]library.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	out := []DuplicateGroup{}
	for _, g := range groups {
		entries := make([]DuplicateEntry, 0, len(g))
		for _, i := range g {
			// A song can leave the library between the two reads.
			if t, ok := byID[songs[i].ID]; ok {
				entries = append(entries, DuplicateEntry{Position: i, Track: t})
			}
		}
		if len(entries) > 1 {
			out = append(out, DuplicateGroup{Keep: keepPosition(entries), Entries: entries})
		}
	}
	return out, nil
}

// ownSongs reads the entries of a playlist the person may change. The lock is
// held for this read only, so TracksByIDs doesn't run inside the transaction.
func (s *Store) ownSongs(ctx context.Context, userID, id int64) ([]dupSong, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // nothing is written
	if err := lock(ctx, tx, userID, id); err != nil {
		return nil, err
	}
	return playlistSongs(ctx, tx, id)
}

// keepPosition is the first entry of the best edition: explicit over unmarked
// over clean (censored).
func keepPosition(entries []DuplicateEntry) int {
	keep, best := 0, -1
	for _, e := range entries {
		if r := edition.OfAlbumTitle(e.Track.Album.Name, e.Track.Artist.Name).Rank(); r > best {
			keep, best = e.Position, r
		}
	}
	return keep
}
