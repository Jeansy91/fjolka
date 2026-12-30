package subsonic

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The queries return only what the Subsonic responses show. Lists are first
// reduced to a page of ids (cheap, index-driven) and the details of that page
// are loaded in one query, so the cost per request does not grow with the
// size of the library.

const hasCover = `(al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)`

type songRow struct {
	ID            int64
	Title         string
	AlbumID       int64
	Album         string
	ArtistID      int64
	Artist        string
	AlbumArtistID int64
	AlbumArtist   string
	TrackNo       *int
	DiscNo        *int
	Year          *int
	Genre         *string
	DurationMS    int
	Format        string
	Bitrate       *int
	SampleRate    *int
	BitDepth      *int
	Channels      *int
	Size          int64
	Path          string
	Created       time.Time
	MBID          *string
	HasCover      bool
	CoverRev      int
	Starred       *time.Time
	Rating        int
	Played        *time.Time
	PlayCount     int64
}

// songCols and songFrom select songs with the signed-in person's likes and
// plays; $1 is always the user id.
const songCols = `t.id, t.title, al.id, al.title, ar.id, ar.name, aa.id, aa.name, t.track_no, t.disc_no,
	coalesce(t.year, al.year), coalesce(nullif(t.genre, ''), nullif(al.genre, '')),
	t.duration_ms, t.format, t.bitrate, t.sample_rate, t.bit_depth, t.channels, t.size, t.path, t.created_at, t.mbid::text,
	` + hasCover + `, al.art_rev, lk.created_at, coalesce(rt.rating, 0), pl.last, coalesce(pl.n, 0)`

const songJoins = `
	  JOIN albums al ON al.id = t.album_id
	  JOIN artists ar ON ar.id = t.artist_id
	  JOIN artists aa ON aa.id = al.artist_id
	  LEFT JOIN likes lk ON lk.user_id = $1 AND lk.track_id = t.id
	  LEFT JOIN track_ratings rt ON rt.user_id = $1 AND rt.track_id = t.id
	  LEFT JOIN LATERAL (SELECT max(p.started_at) AS last, count(*) AS n FROM plays p
	                      WHERE p.user_id = $1 AND p.track_id = t.id AND NOT p.skipped) pl ON true`

const songFrom = `
	  FROM tracks t` + songJoins

func scanSong(row pgx.Row) (songRow, error) {
	var s songRow
	err := row.Scan(&s.ID, &s.Title, &s.AlbumID, &s.Album, &s.ArtistID, &s.Artist, &s.AlbumArtistID, &s.AlbumArtist,
		&s.TrackNo, &s.DiscNo, &s.Year, &s.Genre, &s.DurationMS, &s.Format, &s.Bitrate, &s.SampleRate, &s.BitDepth, &s.Channels,
		&s.Size, &s.Path, &s.Created, &s.MBID, &s.HasCover, &s.CoverRev, &s.Starred, &s.Rating, &s.Played, &s.PlayCount)
	return s, err
}

func collectSongs(rows pgx.Rows) ([]songRow, error) {
	defer rows.Close()
	var out []songRow
	for rows.Next() {
		s, err := scanSong(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (s *Server) song(ctx context.Context, userID, id int64) (songRow, error) {
	row, err := scanSong(s.db.QueryRow(ctx, `SELECT `+songCols+songFrom+` WHERE t.id = $2`, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound("Song")
	}
	return row, err
}

// songsByIDs returns the songs in the order of ids; unknown ids are left out.
func (s *Server) songsByIDs(ctx context.Context, userID int64, ids []int64) ([]songRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+songCols+`
		  FROM unnest($2::bigint[]) WITH ORDINALITY AS want(id, pos)
		  JOIN tracks t ON t.id = want.id`+songJoins+`
		 ORDER BY want.pos`, userID, ids)
	if err != nil {
		return nil, err
	}
	return collectSongs(rows)
}

// albumSongs returns the songs of an album in play order.
func (s *Server) albumSongs(ctx context.Context, userID, albumID int64) ([]songRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+songCols+songFrom+`
		 WHERE t.album_id = $2
		 ORDER BY t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.path`, userID, albumID)
	if err != nil {
		return nil, err
	}
	return collectSongs(rows)
}

type albumRow struct {
	ID          int64
	Title       string
	ArtistID    int64
	Artist      string
	SortKey     string
	Year        *int
	Genre       *string
	TrackCount  int
	DurationMS  int64
	Created     time.Time
	MBID        *string
	Compilation bool
	HasCover    bool
	CoverRev    int
	Starred     *time.Time
	Rating      int
	Played      *time.Time
	PlayCount   int64
}

// Albums are starred and rated through their own tables (album_likes,
// album_ratings); $1 is the user id.
const albumCols = `al.id, al.title, ar.id, ar.name, al.sort_key, al.year, al.genre, al.track_count, al.duration_ms, al.created_at,
	al.mbid::text, al.compilation, ` + hasCover + `, al.art_rev, lk.created_at, coalesce(rt.rating, 0), pl.last, coalesce(pl.n, 0)`

const albumJoins = `
	  JOIN artists ar ON ar.id = al.artist_id
	  LEFT JOIN album_likes lk ON lk.user_id = $1 AND lk.album_id = al.id
	  LEFT JOIN album_ratings rt ON rt.user_id = $1 AND rt.album_id = al.id
	  LEFT JOIN LATERAL (SELECT max(p.started_at) AS last, count(*) AS n FROM tracks t JOIN plays p ON p.track_id = t.id
	                      WHERE t.album_id = al.id AND p.user_id = $1 AND NOT p.skipped) pl ON true`

func scanAlbum(row pgx.Row) (albumRow, error) {
	var a albumRow
	err := row.Scan(&a.ID, &a.Title, &a.ArtistID, &a.Artist, &a.SortKey, &a.Year, &a.Genre, &a.TrackCount, &a.DurationMS, &a.Created,
		&a.MBID, &a.Compilation, &a.HasCover, &a.CoverRev, &a.Starred, &a.Rating, &a.Played, &a.PlayCount)
	return a, err
}

func (s *Server) album(ctx context.Context, userID, id int64) (albumRow, error) {
	a, err := scanAlbum(s.db.QueryRow(ctx, `SELECT `+albumCols+` FROM albums al`+albumJoins+` WHERE al.id = $2`, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errNotFound("Album")
	}
	return a, err
}

// albumsByIDs returns the albums in the order of ids; unknown ids are left out.
func (s *Server) albumsByIDs(ctx context.Context, userID int64, ids []int64) ([]albumRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+albumCols+`
		  FROM unnest($2::bigint[]) WITH ORDINALITY AS want(id, pos)
		  JOIN albums al ON al.id = want.id`+albumJoins+`
		 ORDER BY want.pos`, userID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []albumRow
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// artistAlbumIDs lists the albums of an album artist, oldest first.
func (s *Server) artistAlbumIDs(ctx context.Context, artistID int64) ([]int64, error) {
	return s.ids(ctx, `SELECT id FROM albums WHERE artist_id = $1 ORDER BY year NULLS LAST, sort_key, id`, artistID)
}

func (s *Server) ids(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

type artistRow struct {
	ID         int64
	Name       string
	SortKey    string
	MBID       *string
	AlbumCount int
	HasPhoto   bool
	PhotoRev   int
	HasCover   bool
	Starred    *time.Time
	Rating     int
}

// artistsSelect lists album artists with their album count, whether an
// image exists (a photo, else the cover of one of their albums) and the
// person's star and rating; $1 is the user id.
const artistsSelect = `
	SELECT ar.id, ar.name, ar.sort_key, ar.mbid::text, count(al.id), i.artist_id IS NOT NULL, coalesce(i.image_rev, 0),
	       bool_or(` + hasCover + `), lk.created_at, coalesce(rt.rating, 0)
	  FROM artists ar
	  JOIN albums al ON al.artist_id = ar.id
	  LEFT JOIN artist_info i ON i.artist_id = ar.id AND i.image_path IS NOT NULL
	  LEFT JOIN artist_likes lk ON lk.user_id = $1 AND lk.artist_id = ar.id
	  LEFT JOIN artist_ratings rt ON rt.user_id = $1 AND rt.artist_id = ar.id`

const artistsGroup = ` GROUP BY ar.id, i.artist_id, i.image_rev, lk.created_at, rt.rating`

func collectArtists(rows pgx.Rows) ([]artistRow, error) {
	defer rows.Close()
	var out []artistRow
	for rows.Next() {
		var a artistRow
		if err := rows.Scan(&a.ID, &a.Name, &a.SortKey, &a.MBID, &a.AlbumCount, &a.HasPhoto, &a.PhotoRev, &a.HasCover, &a.Starred, &a.Rating); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// allArtists returns every album artist in sort order.
func (s *Server) allArtists(ctx context.Context, userID int64) ([]artistRow, error) {
	rows, err := s.db.Query(ctx, artistsSelect+artistsGroup+` ORDER BY ar.sort_key, ar.id`, userID)
	if err != nil {
		return nil, err
	}
	return collectArtists(rows)
}

func (s *Server) artist(ctx context.Context, userID, id int64) (artistRow, error) {
	rows, err := s.db.Query(ctx, artistsSelect+` WHERE ar.id = main_artist($2)`+artistsGroup, userID, id)
	if err != nil {
		return artistRow{}, err
	}
	list, err := collectArtists(rows)
	if err != nil {
		return artistRow{}, err
	}
	if len(list) == 0 {
		return artistRow{}, errNotFound("Artist")
	}
	return list[0], nil
}

// artistsByIDs returns album artists in the order of ids. Artists without
// albums (only appearing on others' albums) are left out.
func (s *Server) artistsByIDs(ctx context.Context, userID int64, ids []int64) ([]artistRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ids, err := s.lib.MainArtists(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, artistsSelect+` WHERE ar.id = ANY($2::bigint[])`+artistsGroup+`
		ORDER BY array_position($2::bigint[], ar.id)`, userID, ids)
	if err != nil {
		return nil, err
	}
	return collectArtists(rows)
}

// libraryChanged returns when artists or albums last changed, in milliseconds
// since the epoch, for getIndexes' ifModifiedSince.
func (s *Server) libraryChanged(ctx context.Context) (int64, error) {
	var ms int64
	err := s.db.QueryRow(ctx, `
		SELECT coalesce((extract(epoch FROM greatest((SELECT max(updated_at) FROM albums), (SELECT max(created_at) FROM artists))) * 1000)::bigint, 0)`).Scan(&ms)
	return ms, err
}
