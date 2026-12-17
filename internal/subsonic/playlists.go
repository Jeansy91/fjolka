package subsonic

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/discovery"
)

const (
	prefixPlaylist = "pl"
	prefixMix      = "mx"

	// maxPlaylistSongs and maxPlaylists bound what one person can store.
	maxPlaylistSongs = 10000
	maxPlaylists     = 1000
	// maxListedPlaylists bounds getPlaylists (own, shared by others, mixes).
	maxListedPlaylists = 1000
	maxPlaylistName    = 200
	maxPlaylistComment = 2000
)

func playlistID(id int64) string { return formatID(prefixPlaylist, id) }
func mixID(id int64) string      { return formatID(prefixMix, id) }

// Mixer provides the generated mixes of a person (discovery.Engine).
type Mixer interface {
	// Mixes returns the mixes of the person, making new ones first when
	// they are from another day.
	Mixes(ctx context.Context, userID int64, rng int) ([]discovery.Mix, error)
}

func (s *Server) registerPlaylists() {
	s.register("getPlaylists", s.getPlaylists)
	s.register("getPlaylist", s.getPlaylist)
	s.register("createPlaylist", s.createPlaylist)
	s.register("updatePlaylist", s.updatePlaylist)
	s.register("deletePlaylist", s.deletePlaylist)
}

// playlistRow is a playlist of a person or a generated mix.
type playlistRow struct {
	Key        string // pl-12 or mx-34
	Name       string
	Comment    string
	Owner      string
	Public     bool
	Readonly   bool
	Created    time.Time
	Changed    time.Time
	Songs      int
	DurationMS int64
	CoverArt   string
}

func (p playlistRow) dto() Playlist {
	return Playlist{
		ID: p.Key, Name: p.Name, Comment: p.Comment, Owner: p.Owner, Public: p.Public, SongCount: p.Songs,
		Duration: int((p.DurationMS + 500) / 1000), Created: formatTime(p.Created), Changed: formatTime(p.Changed),
		CoverArt: p.CoverArt, Readonly: p.Readonly,
	}
}

// playlistSelect reads playlists with their count, length and cover (the
// cover of the first song's album). $1 is the person asking.
const playlistSelect = `
	SELECT p.id, p.name, p.comment, p.public, u.username, p.user_id = $1, p.created_at, p.updated_at,
	       agg.n, agg.dur, cv.id, coalesce(cv.rev, 0)
	  FROM playlists p
	  JOIN users u ON u.id = p.user_id
	  LEFT JOIN LATERAL (SELECT count(*)::int AS n, coalesce(sum(t.duration_ms), 0)::bigint AS dur
	                       FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id
	                      WHERE pt.playlist_id = p.id) agg ON true
	  LEFT JOIN LATERAL (SELECT al.id, al.art_rev AS rev
	                       FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id JOIN albums al ON al.id = t.album_id
	                      WHERE pt.playlist_id = p.id AND ` + hasCover + `
	                      ORDER BY pt.position LIMIT 1) cv ON true`

func (s *Server) queryPlaylists(ctx context.Context, userID int64, where string, args ...any) ([]playlistRow, error) {
	rows, err := s.db.Query(ctx, playlistSelect+` WHERE `+where+` ORDER BY lower(p.name), p.id LIMIT `+strconv.Itoa(maxListedPlaylists),
		append([]any{userID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []playlistRow
	for rows.Next() {
		var p playlistRow
		var id int64
		var own bool
		var cover *int64
		var rev int
		if err := rows.Scan(&id, &p.Name, &p.Comment, &p.Public, &p.Owner, &own, &p.Created, &p.Changed, &p.Songs, &p.DurationMS, &cover, &rev); err != nil {
			return nil, err
		}
		p.Key, p.Readonly = playlistID(id), !own
		if cover != nil {
			p.CoverArt = coverID(prefixAlbum, *cover, rev)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// playlistSongs returns the songs of a playlist in order, as the person sees
// them (their stars and ratings). Songs that are gone from the library are left out.
func (s *Server) playlistSongs(ctx context.Context, userID, id int64) ([]songRow, error) {
	ids, err := s.ids(ctx, `SELECT track_id FROM playlist_tracks WHERE playlist_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	return s.songsByIDs(ctx, userID, ids)
}

var mixTexts = map[bool]struct{ mix, discovery, discoverySub, two, more string }{
	false: {"Mix %d", "Discovery mix", "Only artists you have never played", "%s and %s", "%s, %s and more"},
	true:  {"Mix %d", "Entdeckungs-Mix", "Nur Künstler, die du noch nie gehört hast", "%s und %s", "%s, %s und mehr"},
}

// mixPlaylist describes a generated mix as a read-only playlist. The texts
// are those of the web app, in the language of the request.
func mixPlaylist(m discovery.Mix, owner string, de bool) playlistRow {
	t := mixTexts[de]
	p := playlistRow{
		Key: mixID(m.ID), Owner: owner, Readonly: true, Created: m.CreatedAt, Changed: m.CreatedAt,
		Songs: m.TrackCount, DurationMS: m.DurationMS,
	}
	if m.Kind == discovery.MixDiscovery {
		p.Name, p.Comment = t.discovery, t.discoverySub
	} else {
		p.Name = strings.Replace(t.mix, "%d", strconv.Itoa(m.Position), 1)
		names := make([]string, len(m.Artists))
		for i, a := range m.Artists {
			names[i] = a.Name
		}
		switch len(names) {
		case 0:
		case 1:
			p.Comment = names[0]
		case 2:
			p.Comment = replaceTwice(t.two, names[0], names[1])
		default:
			p.Comment = replaceTwice(t.more, names[0], names[1])
		}
	}
	for _, a := range m.Albums {
		if a.HasCover {
			p.CoverArt = coverID(prefixAlbum, a.ID, a.CoverRev)
			break
		}
	}
	return p
}

// replaceTwice fills the two %s of a format without interpreting % in names.
func replaceTwice(format, a, b string) string {
	first, rest, _ := strings.Cut(format, "%s")
	second, tail, _ := strings.Cut(rest, "%s")
	return first + a + second + b + tail
}

// mixes returns the person's mixes (none if the server has no discovery
// engine; a failing engine doesn't take the playlists down with it).
func (s *Server) mixes(c *call) []discovery.Mix {
	if s.mixer == nil {
		return nil
	}
	list, err := s.mixer.Mixes(c.ctx(), c.user.ID, c.user.DiscoveryRange)
	if err != nil {
		if c.ctx().Err() == nil {
			s.log.Warn("subsonic: mixes unavailable", "err", err)
		}
		return nil
	}
	return list
}

// getPlaylists lists the person's playlists, the public playlists of others
// and the generated mixes. An admin can ask for another person's playlists
// (all of them) with username.
func (s *Server) getPlaylists(c *call) error {
	out := &Playlists{}
	c.resp.Playlists = out
	name := strings.TrimSpace(c.p.str("username"))
	if name != "" && !strings.EqualFold(name, c.user.Username) {
		if !c.user.IsAdmin() {
			return &Error{CodeNotAuthorized, "Only admins can list the playlists of other users"}
		}
		rows, err := s.queryPlaylists(c.ctx(), c.user.ID, `p.user_id = (SELECT id FROM users WHERE username_key = lower($2))`, name)
		if err != nil {
			return err
		}
		for _, p := range rows {
			out.Playlist = append(out.Playlist, p.dto())
		}
		return nil
	}
	de := preferGerman(c)
	for _, m := range s.mixes(c) {
		out.Playlist = append(out.Playlist, mixPlaylist(m, c.user.Username, de).dto())
	}
	rows, err := s.queryPlaylists(c.ctx(), c.user.ID, `(p.user_id = $1 OR p.public)`)
	if err != nil {
		return err
	}
	for _, p := range rows {
		out.Playlist = append(out.Playlist, p.dto())
	}
	return nil
}

// playlistParam reads the playlist id of a request: kind is prefixPlaylist or
// prefixMix, id the number.
func playlistParam(c *call, name string) (kind string, id int64, err error) {
	raw := c.p.str(name)
	if raw == "" {
		return "", 0, errMissing(name)
	}
	prefix, id, ok := parseID(raw)
	if !ok || (prefix != prefixPlaylist && prefix != prefixMix) {
		return "", 0, errNotFound("Playlist")
	}
	return prefix, id, nil
}

var errReadonly = &Error{CodeNotAuthorized, "This playlist can't be changed"}

// ownPlaylist parses the id of a playlist the person is about to change:
// mixes and playlists of others are error 50.
func ownPlaylist(c *call, name string) (int64, error) {
	kind, id, err := playlistParam(c, name)
	if err != nil {
		return 0, err
	}
	if kind == prefixMix {
		return 0, errReadonly
	}
	return id, nil
}

// readPlaylist answers with one playlist and its songs.
func (s *Server) readPlaylist(c *call, id int64) error {
	rows, err := s.queryPlaylists(c.ctx(), c.user.ID, `p.id = $2 AND (p.user_id = $1 OR p.public)`, id)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return errNotFound("Playlist")
	}
	songs, err := s.playlistSongs(c.ctx(), c.user.ID, id)
	if err != nil {
		return err
	}
	c.resp.Playlist = &PlaylistWithSongs{Playlist: rows[0].dto(), Entry: songChildren(songs)}
	return nil
}

func (s *Server) getPlaylist(c *call) error {
	kind, id, err := playlistParam(c, "id")
	if err != nil {
		return err
	}
	if kind == prefixPlaylist {
		return s.readPlaylist(c, id)
	}
	for _, m := range s.mixes(c) {
		if m.ID != id {
			continue
		}
		ids, err := s.ids(c.ctx(), `
			SELECT mt.track_id FROM mix_tracks mt JOIN mixes m ON m.id = mt.mix_id
			 WHERE mt.mix_id = $1 AND m.user_id = $2 ORDER BY mt.pos`, id, c.user.ID)
		if err != nil {
			return err
		}
		songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
		if err != nil {
			return err
		}
		c.resp.Playlist = &PlaylistWithSongs{Playlist: mixPlaylist(m, c.user.Username, preferGerman(c)).dto(), Entry: songChildren(songs)}
		return nil
	}
	return errNotFound("Playlist")
}

// songIDParams reads the song ids of a repeated parameter.
func songIDParams(c *call, name string) ([]int64, error) {
	raw := c.p.all(name)
	if len(raw) > maxPlaylistSongs {
		return nil, errGeneric("Too many songs")
	}
	out := make([]int64, len(raw))
	for i, r := range raw {
		id, ok := parseKind(r, prefixTrack)
		if !ok {
			return nil, errNotFound("Song")
		}
		out[i] = id
	}
	return out, nil
}

// checkSongs fails with error 70 unless every id is a song.
func checkSongs(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE id = ANY($1::bigint[])`, ids).Scan(&n); err != nil {
		return err
	}
	if n != len(uniq(append([]int64(nil), ids...))) {
		return errNotFound("Song")
	}
	return nil
}

// replaceSongs writes the songs of a playlist anew: one delete and one insert
// from an array, inside the caller's transaction. That is as fast for 5,000
// songs as for 5 and leaves no gaps in the positions.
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

func validName(s string) error {
	if s == "" {
		return errMissing("name")
	}
	if utf8.RuneCountInString(s) > maxPlaylistName {
		return errGeneric("The name is too long")
	}
	return nil
}

func validComment(s string) error {
	if utf8.RuneCountInString(s) > maxPlaylistComment {
		return errGeneric("The comment is too long")
	}
	return nil
}

// createPlaylist makes a playlist (name, songId...) or, with playlistId,
// replaces the songs of one of the person's playlists (and renames it if a
// name is given). It answers with the playlist.
func (s *Server) createPlaylist(c *call) error {
	songs, err := songIDParams(c, "songId")
	if err != nil {
		return err
	}
	name := strings.TrimSpace(c.p.str("name"))
	tx, err := s.db.Begin(c.ctx())
	if err != nil {
		return err
	}
	defer tx.Rollback(c.ctx()) //nolint:errcheck // no-op after commit
	if err := checkSongs(c.ctx(), tx, songs); err != nil {
		return err
	}
	var id int64
	if c.p.has("playlistId") {
		if id, err = ownPlaylist(c, "playlistId"); err != nil {
			return err
		}
		if name != "" {
			if err := validName(name); err != nil {
				return err
			}
		}
		if err := lockOwned(c, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(c.ctx(), `UPDATE playlists SET name = coalesce(nullif($2, ''), name), updated_at = now() WHERE id = $1`, id, name); err != nil {
			return err
		}
	} else {
		if err := validName(name); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(c.ctx(), `SELECT count(*) FROM playlists WHERE user_id = $1`, c.user.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPlaylists {
			return errGeneric("Too many playlists")
		}
		if err := tx.QueryRow(c.ctx(), `INSERT INTO playlists (user_id, name) VALUES ($1, $2) RETURNING id`, c.user.ID, name).Scan(&id); err != nil {
			return err
		}
	}
	if err := replaceSongs(c.ctx(), tx, id, songs); err != nil {
		return err
	}
	if err := tx.Commit(c.ctx()); err != nil {
		return err
	}
	return s.readPlaylist(c, id)
}

// lockOwned locks a playlist row for the transaction and checks that the
// person owns it (error 70 if it doesn't exist, 50 if it is someone else's).
func lockOwned(c *call, tx pgx.Tx, id int64) error {
	var owner int64
	err := tx.QueryRow(c.ctx(), `SELECT user_id FROM playlists WHERE id = $1 FOR UPDATE`, id).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("Playlist")
	}
	if err != nil {
		return err
	}
	if owner != c.user.ID {
		return &Error{CodeNotAuthorized, "Only the owner can change a playlist"}
	}
	return nil
}

// updatePlaylist changes name, comment and visibility and adds songs
// (songIdToAdd) or removes them by their 0-based index in the list as the
// app last saw it (songIndexToRemove). Removals are applied before adds.
func (s *Server) updatePlaylist(c *call) error {
	id, err := ownPlaylist(c, "playlistId")
	if err != nil {
		return err
	}
	var name, comment *string
	var public *bool
	if c.p.has("name") {
		n := strings.TrimSpace(c.p.str("name"))
		if err := validName(n); err != nil {
			return err
		}
		name = &n
	}
	if c.p.has("comment") {
		cm := strings.TrimSpace(c.p.str("comment"))
		if err := validComment(cm); err != nil {
			return err
		}
		comment = &cm
	}
	if c.p.has("public") {
		v, err := strconv.ParseBool(strings.TrimSpace(c.p.str("public")))
		if err != nil {
			return errGeneric("public must be true or false")
		}
		public = &v
	}
	add, err := songIDParams(c, "songIdToAdd")
	if err != nil {
		return err
	}
	remove := map[int]bool{}
	for _, raw := range c.p.all("songIndexToRemove") {
		i, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || i < 0 {
			return errGeneric("Invalid songIndexToRemove")
		}
		remove[i] = true
	}

	tx, err := s.db.Begin(c.ctx())
	if err != nil {
		return err
	}
	defer tx.Rollback(c.ctx()) //nolint:errcheck // no-op after commit
	if err := lockOwned(c, tx, id); err != nil {
		return err
	}
	if err := checkSongs(c.ctx(), tx, add); err != nil {
		return err
	}
	var count int
	var last *int
	if err := tx.QueryRow(c.ctx(), `SELECT count(*), max(position) FROM playlist_tracks WHERE playlist_id = $1`, id).Scan(&count, &last); err != nil {
		return err
	}
	switch {
	case len(remove) > 0:
		// Indexes count the entries as listed (songs that are gone from the
		// library are skipped by getPlaylist, so they are skipped here too).
		rows, err := tx.Query(c.ctx(), `
			SELECT pt.track_id FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id
			 WHERE pt.playlist_id = $1 ORDER BY pt.position`, id)
		if err != nil {
			return err
		}
		var kept []int64
		for i := 0; rows.Next(); i++ {
			var t int64
			if err := rows.Scan(&t); err != nil {
				rows.Close()
				return err
			}
			if !remove[i] {
				kept = append(kept, t)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		kept = append(kept, add...)
		if len(kept) > maxPlaylistSongs {
			return errGeneric("The playlist would get too long")
		}
		if err := replaceSongs(c.ctx(), tx, id, kept); err != nil {
			return err
		}
	case len(add) > 0:
		if count+len(add) > maxPlaylistSongs {
			return errGeneric("The playlist would get too long")
		}
		next := 0
		if last != nil {
			next = *last + 1
		}
		if _, err := tx.Exec(c.ctx(), `
			INSERT INTO playlist_tracks (playlist_id, position, track_id)
			SELECT $1, $3::int + (w.ord - 1)::int, w.id FROM unnest($2::bigint[]) WITH ORDINALITY AS w(id, ord)`, id, add, next); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(c.ctx(), `
		UPDATE playlists SET name = coalesce($2, name), comment = coalesce($3, comment), public = coalesce($4, public), updated_at = now()
		 WHERE id = $1`, id, name, comment, public); err != nil {
		return err
	}
	return tx.Commit(c.ctx())
}

// deletePlaylist removes one of the person's playlists.
func (s *Server) deletePlaylist(c *call) error {
	id, err := ownPlaylist(c, "id")
	if err != nil {
		return err
	}
	var owner int64
	err = s.db.QueryRow(c.ctx(), `SELECT user_id FROM playlists WHERE id = $1`, id).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("Playlist")
	}
	if err != nil {
		return err
	}
	if owner != c.user.ID {
		return &Error{CodeNotAuthorized, "Only the owner can delete a playlist"}
	}
	_, err = s.db.Exec(c.ctx(), `DELETE FROM playlists WHERE id = $1 AND user_id = $2`, id, c.user.ID)
	return err
}
