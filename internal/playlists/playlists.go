// Package playlists stores the playlists of a person. The JSON API of the web
// app and the Subsonic API share it, so both write the same rows the same way.
//
// A playlist is rewritten as a whole when its songs change in the middle (one
// delete and one insert from an array, in one transaction). That is as fast
// for 5,000 songs as for 5 and keeps the positions gap-free. Count and length
// are computed when read, so they stay right when songs disappear.
package playlists

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Limits of what one person can store.
const (
	MaxSongs     = 10000
	MaxPlaylists = 1000
	MaxName      = 200
	MaxComment   = 2000
)

// Errors. The first four are bad requests; they say what is wrong.
var (
	ErrNameMissing    = fmt.Errorf("%w: name is required", library.ErrBadRequest)
	ErrNameTooLong    = fmt.Errorf("%w: name is too long", library.ErrBadRequest)
	ErrCommentTooLong = fmt.Errorf("%w: comment is too long", library.ErrBadRequest)
	ErrTooLong        = fmt.Errorf("%w: too many songs", library.ErrBadRequest)
	ErrTooMany        = fmt.Errorf("%w: too many playlists", library.ErrBadRequest)
	ErrBadBlend       = fmt.Errorf("%w: invalid blend", library.ErrBadRequest)
	// ErrUnknownSong means a song id is not in the library.
	ErrUnknownSong = errors.New("unknown song")
	// ErrForbidden means the playlist is somebody else's (and public).
	ErrForbidden = errors.New("only the owner can change a playlist")
	// ErrConflict means the list changed since the client read it.
	ErrConflict = errors.New("the playlist changed")
)

// ValidName checks a trimmed name.
func ValidName(s string) error {
	if s == "" {
		return ErrNameMissing
	}
	if utf8.RuneCountInString(s) > MaxName {
		return ErrNameTooLong
	}
	return nil
}

// ValidComment checks a trimmed comment.
func ValidComment(s string) error {
	if utf8.RuneCountInString(s) > MaxComment {
		return ErrCommentTooLong
	}
	return nil
}

// Album is one cover of the collage (the same shape as a mix cover).
type Album struct {
	ID       int64 `json:"id"`
	HasCover bool  `json:"hasCover"`
	CoverRev int   `json:"coverRev"`
}

// Playlist describes a playlist without its songs.
type Playlist struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Comment string `json:"comment"`
	Public  bool   `json:"public"`
	// Blend is the switch for suggestions in this playlist.
	Blend      bool      `json:"blend"`
	Owner      string    `json:"owner"`
	Own        bool      `json:"own"`
	SongCount  int       `json:"songCount"`
	DurationMS int64     `json:"durationMs"`
	Albums     []Album   `json:"albums"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Patch holds optional changes; nil fields stay as they are.
type Patch struct {
	Name    *string
	Comment *string
	Public  *bool
	Blend   *bool
}

// Store reads and writes playlists.
type Store struct {
	pool *pgxpool.Pool
	lib  *library.Library
}

func New(pool *pgxpool.Pool, lib *library.Library) *Store { return &Store{pool: pool, lib: lib} }

// CheckSongs fails with ErrUnknownSong unless every id is a song.
func CheckSongs(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE id = ANY($1::bigint[])`, ids).Scan(&n); err != nil {
		return err
	}
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	if n != len(seen) {
		return ErrUnknownSong
	}
	return nil
}

// replaceSongs writes the songs of a playlist anew inside the caller's
// transaction.
func replaceSongs(ctx context.Context, tx pgx.Tx, id int64, songs []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = $1`, id); err != nil {
		return err
	}
	if len(songs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO playlist_tracks (playlist_id, position, track_id)
		SELECT $1, (w.ord - 1)::int, w.id FROM unnest($2::bigint[]) WITH ORDINALITY AS w(id, ord)`, id, songs)
	return err
}

// selectPlaylists reads playlists with count, length and the albums of the first
// songs for the cover. $1 is the person asking.
const selectPlaylists = `
	SELECT p.id, p.name, p.comment, p.public, p.blend, u.username, p.user_id = $1, p.created_at, p.updated_at,
	       agg.n, agg.dur,
	       coalesce(cv.albums, '{}'), coalesce(cv.revs, '{}')
	  FROM playlists p
	  JOIN users u ON u.id = p.user_id
	  LEFT JOIN LATERAL (SELECT count(*)::int AS n, coalesce(sum(t.duration_ms), 0)::bigint AS dur
	                       FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id
	                      WHERE pt.playlist_id = p.id) agg ON true
	  LEFT JOIN LATERAL (SELECT array_agg(x.id ORDER BY x.first) AS albums, array_agg(x.rev ORDER BY x.first) AS revs
	                       FROM (SELECT al.id, al.art_rev AS rev, min(s.position) AS first
	                               FROM (SELECT pt.position, pt.track_id FROM playlist_tracks pt
	                                      WHERE pt.playlist_id = p.id ORDER BY pt.position LIMIT 60) s
	                               JOIN tracks t ON t.id = s.track_id
	                               JOIN albums al ON al.id = t.album_id
	                              WHERE al.cover_path IS NOT NULL OR al.art_path IS NOT NULL
	                              GROUP BY al.id, al.art_rev
	                              ORDER BY min(s.position) LIMIT 4) x) cv ON true`

func (s *Store) query(ctx context.Context, viewer int64, where string, args ...any) ([]Playlist, error) {
	rows, err := s.pool.Query(ctx, selectPlaylists+` WHERE `+where+` ORDER BY lower(p.name), p.id`,
		append([]any{viewer}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		var ids []int64
		var revs []int32
		if err := rows.Scan(&p.ID, &p.Name, &p.Comment, &p.Public, &p.Blend, &p.Owner, &p.Own, &p.CreatedAt, &p.UpdatedAt,
			&p.SongCount, &p.DurationMS, &ids, &revs); err != nil {
			return nil, err
		}
		p.Albums = make([]Album, len(ids))
		for i, id := range ids {
			p.Albums[i] = Album{ID: id, HasCover: true, CoverRev: int(revs[i])}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// List returns the person's own playlists, by name.
func (s *Store) List(ctx context.Context, userID int64) ([]Playlist, error) {
	return s.query(ctx, userID, `p.user_id = $1`)
}

// Shared returns the public playlists of the other people, by name.
func (s *Store) Shared(ctx context.Context, viewer int64) ([]Playlist, error) {
	return s.query(ctx, viewer, `p.public AND p.user_id <> $1`)
}

// maxSearchTokens is how many words of a query count, as in the library search.
const maxSearchTokens = 8

// Search returns the playlists the person may see (their own and the public
// ones) whose name contains every word of q, their own first, then by name, at
// most limit of them, and the number of all matches.
//
// Only ids and names are read to find them, so that songs and covers are looked
// at for the hits alone.
func (s *Store) Search(ctx context.Context, viewer int64, q string, limit int) ([]Playlist, int, error) {
	tokens := textnorm.Tokens(q)
	if len(tokens) == 0 {
		return []Playlist{}, 0, nil
	}
	if len(tokens) > maxSearchTokens {
		tokens = tokens[:maxSearchTokens]
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM playlists WHERE user_id = $1 OR public ORDER BY (user_id <> $1), lower(name), id`, viewer)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	ids := []int64{}
	total := 0
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, 0, err
		}
		folded := textnorm.Fold(name)
		if slices.ContainsFunc(tokens, func(t string) bool { return !strings.Contains(folded, t) }) {
			continue
		}
		total++
		if len(ids) < limit {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return []Playlist{}, total, nil
	}
	// The visibility is checked again: a playlist may have changed meanwhile.
	out, err := s.query(ctx, viewer, `p.id = ANY($2::bigint[]) AND (p.user_id = $1 OR p.public)`, ids)
	if err != nil {
		return nil, 0, err
	}
	slices.SortStableFunc(out, func(a, b Playlist) int {
		switch {
		case a.Own == b.Own:
			return 0
		case a.Own:
			return -1
		}
		return 1
	})
	return out, total, nil
}

// Get returns one playlist: the person's own or a public one. Others are not found.
func (s *Store) Get(ctx context.Context, viewer, id int64) (Playlist, error) {
	l, err := s.query(ctx, viewer, `p.id = $2 AND (p.user_id = $1 OR p.public)`, id)
	if err != nil {
		return Playlist{}, err
	}
	if len(l) == 0 {
		return Playlist{}, library.ErrNotFound
	}
	return l[0], nil
}

// SongIDs returns the song ids of a playlist in order.
func (s *Store) SongIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT track_id FROM playlist_tracks WHERE playlist_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		ids = append(ids, t)
	}
	return ids, rows.Err()
}

// Songs returns the playlist with its songs as the person sees them (their
// likes), in order. The playlist is the person's own or public.
func (s *Store) Songs(ctx context.Context, viewer, id int64) (Playlist, []library.Track, error) {
	p, err := s.Get(ctx, viewer, id)
	if err != nil {
		return p, nil, err
	}
	ids, err := s.SongIDs(ctx, id)
	if err != nil {
		return p, nil, err
	}
	tracks, err := s.lib.TracksByIDs(ctx, viewer, ids)
	return p, tracks, err
}

// Create makes a playlist with the given songs and returns its id.
func (s *Store) Create(ctx context.Context, userID int64, name string, songs []int64) (int64, error) {
	if err := ValidName(name); err != nil {
		return 0, err
	}
	if len(songs) > MaxSongs {
		return 0, ErrTooLong
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := CheckSongs(ctx, tx, songs); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM playlists WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxPlaylists {
		return 0, ErrTooMany
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO playlists (user_id, name) VALUES ($1, $2) RETURNING id`, userID, name).Scan(&id); err != nil {
		return 0, err
	}
	if err := replaceSongs(ctx, tx, id, songs); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// lock locks the row of a playlist the person wants to change: not found if
// it doesn't exist or is private and somebody else's (so that its existence
// isn't given away), ErrForbidden if it is public and somebody else's.
func lock(ctx context.Context, tx pgx.Tx, userID, id int64) error {
	var owner int64
	var public bool
	err := tx.QueryRow(ctx, `SELECT user_id, public FROM playlists WHERE id = $1 FOR UPDATE`, id).Scan(&owner, &public)
	if errors.Is(err, pgx.ErrNoRows) {
		return library.ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner != userID {
		if public {
			return ErrForbidden
		}
		return library.ErrNotFound
	}
	return nil
}

// Update changes name, comment, visibility and the suggestions switch.
func (s *Store) Update(ctx context.Context, userID, id int64, p Patch) error {
	return s.Edit(ctx, userID, id, Changes{Patch: p})
}

// Changes is what Edit does to a playlist in one go.
type Changes struct {
	Patch
	// Remove holds 0-based indexes in the list as read; indexes past the end
	// are ignored.
	Remove map[int]bool
	// Add holds songs to put at the end, after the removals.
	Add []int64
}

// Edit removes and adds songs and applies the patch, all or nothing.
// updated_at is set even if nothing else changes.
func (s *Store) Edit(ctx context.Context, userID, id int64, ch Changes) error {
	if ch.Name != nil {
		if err := ValidName(*ch.Name); err != nil {
			return err
		}
	}
	if ch.Comment != nil {
		if err := ValidComment(*ch.Comment); err != nil {
			return err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	if err := CheckSongs(ctx, tx, ch.Add); err != nil {
		return err
	}
	switch {
	case len(ch.Remove) > 0:
		err = removeAndAdd(ctx, tx, id, ch.Remove, ch.Add)
	case len(ch.Add) > 0:
		err = appendSongs(ctx, tx, id, ch.Add)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE playlists SET name = coalesce($2, name), comment = coalesce($3, comment), public = coalesce($4, public),
		       blend = coalesce($5, blend), updated_at = now()
		 WHERE id = $1`, id, ch.Name, ch.Comment, ch.Public, ch.Blend); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// removeAndAdd rewrites the list without the removed entries and with the new
// songs at the end. Every stored entry is a listed one: entries of songs that
// leave the library are deleted with them.
func removeAndAdd(ctx context.Context, tx pgx.Tx, id int64, remove map[int]bool, add []int64) error {
	cur, err := currentSongs(ctx, tx, id)
	if err != nil {
		return err
	}
	next := make([]int64, 0, len(cur)+len(add))
	for i, t := range cur {
		if !remove[i] {
			next = append(next, t)
		}
	}
	next = append(next, add...)
	if len(next) > MaxSongs {
		return ErrTooLong
	}
	return replaceSongs(ctx, tx, id, next)
}

// appendSongs puts songs after the last position, without rewriting the list.
func appendSongs(ctx context.Context, tx pgx.Tx, id int64, add []int64) error {
	var count int
	var last *int
	if err := tx.QueryRow(ctx, `SELECT count(*), max(position) FROM playlist_tracks WHERE playlist_id = $1`, id).Scan(&count, &last); err != nil {
		return err
	}
	if count+len(add) > MaxSongs {
		return ErrTooLong
	}
	next := 0
	if last != nil {
		next = *last + 1
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO playlist_tracks (playlist_id, position, track_id)
		SELECT $1, $3::int + (w.ord - 1)::int, w.id FROM unnest($2::bigint[]) WITH ORDINALITY AS w(id, ord)`, id, add, next)
	return err
}

// Overwrite replaces all songs of a playlist and, unless name is nil, renames
// it. Unlike Edit it checks the songs before the playlist.
func (s *Store) Overwrite(ctx context.Context, userID, id int64, name *string, songs []int64) error {
	if name != nil {
		if err := ValidName(*name); err != nil {
			return err
		}
	}
	if len(songs) > MaxSongs {
		return ErrTooLong
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := CheckSongs(ctx, tx, songs); err != nil {
		return err
	}
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET name = coalesce($2, name), updated_at = now() WHERE id = $1`, id, name); err != nil {
		return err
	}
	if err := replaceSongs(ctx, tx, id, songs); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Delete removes one of the person's playlists.
func (s *Store) Delete(ctx context.Context, userID, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM playlists WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// currentSongs reads the song ids of a playlist inside a transaction.
func currentSongs(ctx context.Context, tx pgx.Tx, id int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT track_id FROM playlist_tracks WHERE playlist_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		ids = append(ids, t)
	}
	return ids, rows.Err()
}

// AddSongs adds songs at the end or, with position (0-based, counted in the
// list as read), in front of the song at that position. Positions stay
// gap-free. With unique nothing is added and a *DuplicatesError returned if a
// song is in the playlist already, also from another album.
func (s *Store) AddSongs(ctx context.Context, userID, id int64, songs []int64, position *int, unique bool) error {
	if len(songs) > MaxSongs {
		return ErrTooLong
	}
	if position != nil && *position < 0 {
		return fmt.Errorf("%w: invalid position", library.ErrBadRequest)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	if err := CheckSongs(ctx, tx, songs); err != nil {
		return err
	}
	// Under the lock, so two adds can't both find the song missing.
	if unique {
		if err := checkDuplicates(ctx, tx, id, songs); err != nil {
			return err
		}
	}
	cur, err := currentSongs(ctx, tx, id)
	if err != nil {
		return err
	}
	if len(cur)+len(songs) > MaxSongs {
		return ErrTooLong
	}
	at := len(cur)
	if position != nil && *position < at {
		at = *position
	}
	next := make([]int64, 0, len(cur)+len(songs))
	next = append(next, cur[:at]...)
	next = append(next, songs...)
	next = append(next, cur[at:]...)
	if err := replaceSongs(ctx, tx, id, next); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RemoveSong removes the entry at the 0-based index of the list as read. With
// song > 0 the entry must be that song, otherwise ErrConflict (the list
// changed meanwhile).
func (s *Store) RemoveSong(ctx context.Context, userID, id int64, index int, song int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	cur, err := currentSongs(ctx, tx, id)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(cur) {
		return library.ErrNotFound
	}
	if song > 0 && cur[index] != song {
		return ErrConflict
	}
	next := slices.Delete(cur, index, index+1)
	if err := replaceSongs(ctx, tx, id, next); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Entry names an entry of a playlist by its place and song.
type Entry struct {
	Position int   `json:"position"` // 0-based, in the list as read
	TrackID  int64 `json:"trackId"`
}

// RemoveSongs removes several entries at once, all or nothing: if one of them
// no longer holds its song the list changed meanwhile (ErrConflict).
func (s *Store) RemoveSongs(ctx context.Context, userID, id int64, entries []Entry) error {
	if len(entries) == 0 {
		return fmt.Errorf("%w: entries is required", library.ErrBadRequest)
	}
	remove := make(map[int]bool, len(entries))
	for _, e := range entries {
		if e.Position < 0 || remove[e.Position] {
			return fmt.Errorf("%w: invalid position", library.ErrBadRequest)
		}
		remove[e.Position] = true
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	cur, err := currentSongs(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Position >= len(cur) || cur[e.Position] != e.TrackID {
			return ErrConflict
		}
	}
	if err := removeAndAdd(ctx, tx, id, remove, nil); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Mutate rewrites the songs of one of the person's playlists inside a
// transaction: fn gets the current song ids and the transaction (so the caller
// can keep its own bookkeeping atomic) and returns the new list. It is for
// callers that insert songs at several places at once (playlist import).
// fn returning an error rolls everything back.
func (s *Store) Mutate(ctx context.Context, userID, id int64, fn func(tx pgx.Tx, cur []int64) ([]int64, error)) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lock(ctx, tx, userID, id); err != nil {
		return err
	}
	cur, err := currentSongs(ctx, tx, id)
	if err != nil {
		return err
	}
	next, err := fn(tx, cur)
	if err != nil {
		return err
	}
	if len(next) > MaxSongs {
		return ErrTooLong
	}
	if err := CheckSongs(ctx, tx, next); err != nil {
		return err
	}
	if err := replaceSongs(ctx, tx, id, next); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
