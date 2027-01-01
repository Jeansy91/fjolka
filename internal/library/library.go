// Package library answers read queries about artists, albums and tracks.
//
// Lists use keyset (cursor) pagination so that every page costs the same,
// no matter how deep the user scrolls into a large library.
package library

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrBadCursor  = errors.New("invalid cursor")
	ErrBadRequest = errors.New("bad request")
)

const (
	DefaultLimit = 60
	MaxLimit     = 500
)

type Library struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Library { return &Library{pool: pool} }

type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Artist struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount"`
	// CoverAlbumID is an album whose cover can stand in for the artist.
	CoverAlbumID *int64 `json:"coverAlbumId"`
	// CoverRev is that album's cover revision, see Album.CoverRev.
	CoverRev int `json:"coverRev"`
	// MBID is the MusicBrainz artist ID, from the tags or matched online.
	MBID *string `json:"mbid"`
	// HasImage is true when there is a photo of the artist
	// (GET /api/artists/{id}/image); ImageRev changes with the photo and
	// goes into the URL like CoverRev.
	HasImage bool `json:"hasImage"`
	ImageRev int  `json:"imageRev"`
}

// Localized holds a text in the languages Fjolka has biographies in. A
// missing language is null; clients show the other one instead.
type Localized struct {
	DE *string `json:"de"`
	EN *string `json:"en"`
}

type ArtistDetail struct {
	Artist
	// Bio is the Wikipedia summary of the artist; WikipediaURL the articles
	// it comes from (attribution).
	Bio          Localized `json:"bio"`
	WikipediaURL Localized `json:"wikipediaUrl"`
	// NFOBio is a biography from the artist.nfo of the artist folder; it is
	// shown instead of Bio.
	NFOBio *string `json:"nfoBio"`
	// Website is the official website.
	Website *string `json:"website"`
	// ImageSource is "fanart", "wikipedia" or "local" (from the artist folder)
	// and ImageCreditURL the page that credits the photo; both are null without
	// a photo, and the credit also for a local one.
	ImageSource    *string  `json:"imageSource"`
	ImageCreditURL *string  `json:"imageCreditUrl"`
	Albums         []Album  `json:"albums"`
	TrackCount     int      `json:"trackCount"`
	DurationMS     int64    `json:"durationMs"`
	FirstYear      *int     `json:"firstYear"`
	LastYear       *int     `json:"lastYear"`
	Genres         []string `json:"genres"`
	// TopTracks are the signed-in person's most played songs by this
	// artist, or, if they have none yet, everyone's ("everyone" scope).
	TopTracks []Track `json:"topTracks"`
	TopScope  string  `json:"topScope"`
	// AppearsOn lists albums by others (compilations, features) with songs
	// by this artist.
	AppearsOn []Album `json:"appearsOn"`
	// Similar are artists that sound alike, from ListenBrainz, Last.fm and
	// what people here listen to together; see SimilarArtists.
	Similar []SimilarArtist `json:"similar"`
	// FormerNames are names MusicBrainz knows the artist no longer goes by,
	// without the one shown. CurrentName is its name there if the library
	// shows another one (only old albums are there), else null. OtherNames are
	// names in the tags that are shown under this artist and are neither.
	FormerNames []string `json:"formerNames"`
	CurrentName *string  `json:"currentName"`
	OtherNames  []string `json:"otherNames"`
}

type Album struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	Artist     Ref     `json:"artist"`
	Year       *int    `json:"year"`
	Genre      *string `json:"genre"`
	TrackCount int     `json:"trackCount"`
	DurationMS int64   `json:"durationMs"`
	HasCover   bool    `json:"hasCover"`
	// CoverRev changes whenever the cover image changes; it goes into the
	// cover URL so browsers don't show an outdated image.
	CoverRev int `json:"coverRev"`
	// CoverRetouched is true when the cover is a retouched image (logo
	// removed); the original can be restored.
	CoverRetouched bool `json:"coverRetouched"`
	// MBID is the MusicBrainz release ID, ReleaseGroupMBID the release
	// group's; from the tags or matched online.
	MBID             *string `json:"mbid"`
	ReleaseGroupMBID *string `json:"releaseGroupMbid"`
	// Lossless is true when every track is stored lossless.
	Lossless bool `json:"lossless"`
}

type AlbumDetail struct {
	Album
	Tracks []Track `json:"tracks"`
	// MoreByArtist are other albums by the same album artist.
	MoreByArtist []Album `json:"moreByArtist"`
}

type Track struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Artist     Ref    `json:"artist"`
	Album      Ref    `json:"album"`
	DiscNo     *int   `json:"discNo"`
	TrackNo    *int   `json:"trackNo"`
	DurationMS int    `json:"durationMs"`
	Format     string `json:"format"`
	Bitrate    *int   `json:"bitrate"`
	HasCover   bool   `json:"hasCover"`
	CoverRev   int    `json:"coverRev"`
	// Liked is true when the current user likes the track.
	Liked bool `json:"liked"`
	// Disliked is true when the current user dislikes the track.
	Disliked bool `json:"disliked"`
	// Lossless is true when the file is stored in a lossless format.
	Lossless bool `json:"lossless"`
	// CreditIDs are the single artists of a joint credit, for keeping them
	// apart; negative ones have no artist page.
	CreditIDs []int64 `json:"creditIds,omitempty"`
}

type Page[T any] struct {
	Items []T `json:"items"`
	// Next is the cursor for the following page; empty on the last page.
	Next string `json:"next,omitempty"`
}

type Stats struct {
	Artists    int   `json:"artists"`
	Albums     int   `json:"albums"`
	Tracks     int   `json:"tracks"`
	DurationMS int64 `json:"durationMs"`
	SizeBytes  int64 `json:"sizeBytes"`
}

type SearchResult struct {
	Artists []Artist `json:"artists"`
	Albums  []Album  `json:"albums"`
	Tracks  []Track  `json:"tracks"`
	// Total is the number of matches of the one kind that was asked for
	// (SearchPage with a kind); 0 and left out otherwise.
	Total int `json:"total,omitempty"`
}

// cursor is the position after the last item of a page.
type cursor struct {
	Key string `json:"k"`
	ID  int64  `json:"i"`
}

func encodeCursor(key string, id int64) string {
	b, _ := json.Marshal(cursor{key, id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (*cursor, error) {
	if s == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadCursor
	}
	var c cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, ErrBadCursor
	}
	return &c, nil
}

func clampLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}

const albumCols = `al.id, al.title, ar.id, ar.name, al.year, al.genre, al.track_count, al.duration_ms, (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL),
	al.mbid::text, al.release_group_mbid::text, al.art_rev, al.art_source IS NOT DISTINCT FROM 'retouch',
	al.lossless`

func scanAlbum(row pgx.Row, a *Album, extra ...any) error {
	return row.Scan(append([]any{&a.ID, &a.Title, &a.Artist.ID, &a.Artist.Name, &a.Year, &a.Genre,
		&a.TrackCount, &a.DurationMS, &a.HasCover, &a.MBID, &a.ReleaseGroupMBID, &a.CoverRev, &a.CoverRetouched, &a.Lossless}, extra...)...)
}

const artistCols = `ar.id, ar.name,
	(SELECT count(*) FROM albums al WHERE al.artist_id = ar.id),
	(SELECT al.id FROM albums al WHERE al.artist_id = ar.id AND (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)
	  ORDER BY al.year DESC NULLS LAST, al.id LIMIT 1),
	ar.mbid::text,
	coalesce((SELECT al.art_rev FROM albums al WHERE al.artist_id = ar.id AND (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)
	  ORDER BY al.year DESC NULLS LAST, al.id LIMIT 1), 0),
	EXISTS (SELECT 1 FROM artist_info i WHERE i.artist_id = ar.id AND i.image_path IS NOT NULL),
	coalesce((SELECT i.image_rev FROM artist_info i WHERE i.artist_id = ar.id AND i.image_path IS NOT NULL), 0)`

func scanArtist(row pgx.Row, a *Artist, extra ...any) error {
	return row.Scan(append([]any{&a.ID, &a.Name, &a.AlbumCount, &a.CoverAlbumID, &a.MBID, &a.CoverRev, &a.HasImage, &a.ImageRev}, extra...)...)
}

// trackCols selects a Track; userParam is the query placeholder holding the
// current user's id, used for the "liked" and "disliked" flags.
func trackCols(userParam string) string {
	return `t.id, t.title, ar.id, ar.name, al.id, al.title, t.disc_no, t.track_no,
	t.duration_ms, t.format, t.bitrate, (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL),
	EXISTS (SELECT 1 FROM likes lk WHERE lk.user_id = ` + userParam + ` AND lk.track_id = t.id),
	EXISTS (SELECT 1 FROM dislikes dl WHERE dl.user_id = ` + userParam + ` AND dl.track_id = t.id), al.art_rev,
	t.lossless, ar.credit_ids`
}

// trackJoins joins the artist and album of t.
const trackJoins = `
	  JOIN artists ar ON ar.id = t.artist_id
	  JOIN albums al ON al.id = t.album_id`

func scanTrack(row pgx.Row, t *Track, extra ...any) error {
	return row.Scan(append([]any{&t.ID, &t.Title, &t.Artist.ID, &t.Artist.Name, &t.Album.ID, &t.Album.Name,
		&t.DiscNo, &t.TrackNo, &t.DurationMS, &t.Format, &t.Bitrate, &t.HasCover, &t.Liked, &t.Disliked, &t.CoverRev, &t.Lossless, &t.CreditIDs}, extra...)...)
}

// Artists lists album artists alphabetically.
func (l *Library) Artists(ctx context.Context, after string, limit int) (Page[Artist], error) {
	c, err := decodeCursor(after)
	if err != nil {
		return Page[Artist]{}, err
	}
	limit = clampLimit(limit)
	key, id := "", int64(0)
	if c != nil {
		key, id = c.Key, c.ID
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+artistCols+`, ar.sort_key
		  FROM artists ar
		 WHERE (ar.sort_key, ar.id) > ($1, $2)
		   AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		 ORDER BY ar.sort_key, ar.id
		 LIMIT $3`, key, id, limit+1)
	if err != nil {
		return Page[Artist]{}, err
	}
	defer rows.Close()
	page := Page[Artist]{Items: []Artist{}}
	var lastKey string
	for rows.Next() {
		var a Artist
		var sortKey string
		if err := scanArtist(rows, &a, &sortKey); err != nil {
			return page, err
		}
		if len(page.Items) == limit {
			page.Next = encodeCursor(lastKey, page.Items[limit-1].ID)
			break
		}
		page.Items = append(page.Items, a)
		lastKey = sortKey
	}
	return page, rows.Err()
}

func (l *Library) Artist(ctx context.Context, id, userID int64) (ArtistDetail, error) {
	var d ArtistDetail
	id, err := l.MainArtist(ctx, id)
	if err != nil {
		return d, err
	}
	err = scanArtist(l.pool.QueryRow(ctx, `SELECT `+artistCols+` FROM artists ar WHERE ar.id = $1`, id), &d.Artist)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	err = l.pool.QueryRow(ctx, `
		SELECT bio_de, bio_en, wikipedia_de_url, wikipedia_en_url, website,
		       CASE WHEN image_path IS NOT NULL THEN image_source END,
		       CASE WHEN image_path IS NOT NULL THEN image_credit_url END, nfo_bio
		  FROM artist_info WHERE artist_id = $1`, id).Scan(&d.Bio.DE, &d.Bio.EN, &d.WikipediaURL.DE, &d.WikipediaURL.EN,
		&d.Website, &d.ImageSource, &d.ImageCreditURL, &d.NFOBio)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE al.artist_id = $1
		 ORDER BY al.year DESC NULLS LAST, al.sort_key, al.id`, id)
	if err != nil {
		return d, err
	}
	if d.Albums, err = collectAlbums(rows); err != nil {
		return d, err
	}

	// Songs by the artist, on their own albums or elsewhere.
	err = l.pool.QueryRow(ctx, `
		SELECT count(*), coalesce(sum(t.duration_ms), 0), min(coalesce(t.year, al.year)), max(coalesce(t.year, al.year)),
		       coalesce((SELECT array_agg(g ORDER BY n DESC, g) FROM (
		           SELECT coalesce(t2.genre, al2.genre) AS g, count(*) AS n
		             FROM tracks t2 JOIN albums al2 ON al2.id = t2.album_id
		            WHERE (t2.artist_id = $1 OR al2.artist_id = $1) AND coalesce(t2.genre, al2.genre) <> ''
		            GROUP BY 1 ORDER BY 2 DESC LIMIT 4) x), '{}')
		  FROM tracks t JOIN albums al ON al.id = t.album_id
		 WHERE t.artist_id = $1 OR al.artist_id = $1`, id).
		Scan(&d.TrackCount, &d.DurationMS, &d.FirstYear, &d.LastYear, &d.Genres)
	if err != nil {
		return d, err
	}

	d.TopScope = "you"
	if d.TopTracks, err = l.topTracks(ctx, id, userID, true); err != nil {
		return d, err
	}
	if len(d.TopTracks) == 0 {
		d.TopScope = "everyone"
		if d.TopTracks, err = l.topTracks(ctx, id, userID, false); err != nil {
			return d, err
		}
	}

	rows, err = l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE al.artist_id <> $1 AND EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = al.id AND t.artist_id = $1)
		 ORDER BY al.year DESC NULLS LAST, al.sort_key, al.id
		 LIMIT 60`, id)
	if err != nil {
		return d, err
	}
	if d.AppearsOn, err = collectAlbums(rows); err != nil {
		return d, err
	}
	if d.Similar, err = l.SimilarArtists(ctx, id, MaxSimilar); err != nil {
		return d, err
	}
	return d, l.artistNames(ctx, &d)
}

// MainArtist returns the artist that stands for an id: links to a row that was
// merged into another open that one. Unknown ids are returned as they are.
func (l *Library) MainArtist(ctx context.Context, id int64) (int64, error) {
	err := l.pool.QueryRow(ctx, `SELECT main_artist($1)`, id).Scan(&id)
	return id, err
}

// MainArtists is MainArtist for a list, which keeps its order; an artist named
// several times stays at its first place.
func (l *Library) MainArtists(ctx context.Context, ids []int64) ([]int64, error) {
	rows, err := l.pool.Query(ctx, `
		SELECT main_artist(x.id) FROM unnest($1::bigint[]) WITH ORDINALITY AS x(id, pos)
		 GROUP BY 1 ORDER BY min(x.pos)`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// artistNames fills in the other names of an artist.
func (l *Library) artistNames(ctx context.Context, d *ArtistDetail) error {
	d.FormerNames, d.OtherNames = []string{}, []string{}
	// Only for a row that carries one of the names: "X feat. Y" may have the
	// ID of X without being X.
	rows, err := l.pool.Query(ctx, `
		SELECT n.name, n.kind FROM artists a
		  JOIN artist_names own ON own.mbid = a.mbid AND own.name_key = a.name_key
		  JOIN artist_names n ON n.mbid = a.mbid AND n.name_key <> a.name_key AND n.kind IN ('current', 'former')
		 WHERE a.id = $1
		 ORDER BY n.name`, d.ID)
	if err != nil {
		return err
	}
	var name, kind string
	if _, err := pgx.ForEachRow(rows, []any{&name, &kind}, func() error {
		if kind == artistnames.KindFormer {
			d.FormerNames = append(d.FormerNames, name)
		} else {
			current := name
			d.CurrentName = &current
		}
		return nil
	}); err != nil {
		return err
	}
	rows, err = l.pool.Query(ctx, `
		SELECT m.name FROM artists m
		 WHERE m.merged_into = $1
		   AND NOT EXISTS (SELECT 1 FROM artist_names n WHERE n.mbid = m.mbid AND n.name_key = m.name_key AND n.kind IN ('current', 'former'))
		 ORDER BY m.name`, d.ID)
	if err != nil {
		return err
	}
	others, err := pgx.CollectRows(rows, pgx.RowTo[string])
	d.OtherNames = append(d.OtherNames, others...)
	return err
}

// topTracks returns up to five most played songs by an artist, counting
// only the given user's plays or everyone's. Skips don't count.
func (l *Library) topTracks(ctx context.Context, artistID, userID int64, own bool) ([]Track, error) {
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$2")+`
		  FROM (SELECT p.track_id, count(*) AS n FROM plays p
		          JOIN tracks t ON t.id = p.track_id
		         WHERE t.artist_id = $1 AND NOT p.skipped AND (NOT $3 OR p.user_id = $2)
		         GROUP BY p.track_id) top
		  JOIN tracks t ON t.id = top.track_id`+trackJoins+`
		 ORDER BY top.n DESC, t.title
		 LIMIT 5`, artistID, userID, own)
	if err != nil {
		return nil, err
	}
	return collectTracks(rows)
}

// AllArtistTracks returns every song by an artist in album order, for
// "play all" and shuffle. Capped at 1,000.
func (l *Library) AllArtistTracks(ctx context.Context, artistID, userID int64) ([]Track, error) {
	artistID, err := l.MainArtist(ctx, artistID)
	if err != nil {
		return nil, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$2")+`
		  FROM tracks t`+trackJoins+`
		 WHERE t.artist_id = $1 OR al.artist_id = $1
		 ORDER BY al.year NULLS LAST, al.sort_key, al.id, t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.path
		 LIMIT 1000`, artistID, userID)
	if err != nil {
		return nil, err
	}
	return collectTracks(rows)
}

func collectAlbums(rows pgx.Rows) ([]Album, error) {
	defer rows.Close()
	out := []Album{}
	for rows.Next() {
		var a Album
		if err := scanAlbum(rows, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func collectTracks(rows pgx.Rows) ([]Track, error) {
	defer rows.Close()
	out := []Track{}
	for rows.Next() {
		var t Track
		if err := scanTrack(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AlbumSort selects the order of the album list.
type AlbumSort string

const (
	SortTitle  AlbumSort = "title"
	SortRecent AlbumSort = "recent"
)

// Albums lists albums by title or by date added (newest first).
func (l *Library) Albums(ctx context.Context, sort AlbumSort, after string, limit int) (Page[Album], error) {
	c, err := decodeCursor(after)
	if err != nil {
		return Page[Album]{}, err
	}
	limit = clampLimit(limit)
	var rows pgx.Rows
	switch sort {
	case SortTitle, "":
		key, id := "", int64(0)
		if c != nil {
			key, id = c.Key, c.ID
		}
		rows, err = l.pool.Query(ctx, `
			SELECT `+albumCols+`, al.sort_key
			  FROM albums al JOIN artists ar ON ar.id = al.artist_id
			 WHERE (al.sort_key, al.id) > ($1, $2)
			 ORDER BY al.sort_key, al.id
			 LIMIT $3`, key, id, limit+1)
	case SortRecent:
		var key any // nil means "from the start"
		id := int64(0)
		if c != nil {
			key, id = c.Key, c.ID
		}
		rows, err = l.pool.Query(ctx, `
			SELECT `+albumCols+`, al.created_at::text
			  FROM albums al JOIN artists ar ON ar.id = al.artist_id
			 WHERE $1::timestamptz IS NULL OR (al.created_at, al.id) < ($1::timestamptz, $2)
			 ORDER BY al.created_at DESC, al.id DESC
			 LIMIT $3`, key, id, limit+1)
	default:
		return Page[Album]{}, ErrBadRequest
	}
	if err != nil {
		return Page[Album]{}, err
	}
	defer rows.Close()
	page := Page[Album]{Items: []Album{}}
	var lastKey string
	for rows.Next() {
		var a Album
		var key string
		if err := scanAlbum(rows, &a, &key); err != nil {
			return page, err
		}
		if len(page.Items) == limit {
			page.Next = encodeCursor(lastKey, page.Items[limit-1].ID)
			break
		}
		page.Items = append(page.Items, a)
		lastKey = key
	}
	return page, rows.Err()
}

// RandomAlbums returns n random albums, e.g. for the Discover page.
func (l *Library) RandomAlbums(ctx context.Context, n int) ([]Album, error) {
	if n <= 0 {
		n = 12
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 ORDER BY random() LIMIT $1`, min(max(n, 1), 50))
	if err != nil {
		return nil, err
	}
	return collectAlbums(rows)
}

func (l *Library) Album(ctx context.Context, id, userID int64) (AlbumDetail, error) {
	var d AlbumDetail
	err := scanAlbum(l.pool.QueryRow(ctx, `
		SELECT `+albumCols+` FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE al.id = $1`, id), &d.Album)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$2")+`
		  FROM tracks t`+trackJoins+`
		 WHERE t.album_id = $1
		 ORDER BY t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.path`, id, userID)
	if err != nil {
		return d, err
	}
	if d.Tracks, err = collectTracks(rows); err != nil {
		return d, err
	}
	rows, err = l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE al.artist_id = $1 AND al.id <> $2
		 ORDER BY al.year DESC NULLS LAST, al.sort_key, al.id
		 LIMIT 12`, d.Artist.ID, id)
	if err != nil {
		return d, err
	}
	d.MoreByArtist, err = collectAlbums(rows)
	return d, err
}

// Search matches every word of q against artists, albums and tracks,
// ignoring case and accents. Albums also match by their artist and tracks by
// their artist and album; hits whose title has all words come first.
func (l *Library) Search(ctx context.Context, q string, limit int, userID int64) (SearchResult, error) {
	return l.SearchPage(ctx, q, "", limit, 0, userID)
}

// Search kinds for SearchPage.
const (
	SearchArtists = "artists"
	SearchAlbums  = "albums"
	SearchTracks  = "tracks"
)

// SearchPage is Search for one kind ("artists", "albums" or "tracks"; empty
// means all three) with an offset, to page through the matches. With a kind,
// only the field itself counts: the artist name, the album title or the song
// title, and the result's Total is the number of matches. Without a kind it
// searches as broadly as Search.
func (l *Library) SearchPage(ctx context.Context, q, kind string, limit, offset int, userID int64) (SearchResult, error) {
	res := SearchResult{Artists: []Artist{}, Albums: []Album{}, Tracks: []Track{}}
	tokens := textnorm.Tokens(q)
	if len(tokens) == 0 {
		return res, nil
	}
	if len(tokens) > 8 {
		tokens = tokens[:8]
	}
	limit = min(max(limit, 1), 50)
	offset = max(offset, 0)
	folded := strings.Join(tokens, " ")
	patterns := make([]string, len(tokens))
	for i, t := range tokens {
		patterns[i] = "%" + escapeLike(t) + "%"
	}

	// Exact and prefix matches first, then shorter (closer) matches.
	order := func(col string) string {
		return `(` + col + ` = $2) DESC, (` + col + ` LIKE $3) DESC, length(` + col + `)`
	}
	prefix := escapeLike(folded) + "%"

	// Albums and tracks: with a kind the title alone has to match (search_key
	// contains the title and stays the indexed condition). Without one, the
	// broad matches are kept and those by title are ranked first.
	titled := func(alias string) (where, orderBy string) {
		where = alias + ".search_key LIKE ALL ($1)"
		if kind != "" {
			return where + " AND " + alias + ".title_key LIKE ALL ($1)", order(alias + ".title_key")
		}
		title := alias + ".title_key"
		return where, `(` + title + ` LIKE ALL ($1)) DESC, (` + title + ` = $2) DESC, (` +
			title + ` LIKE $3) DESC, length(` + alias + `.search_key)`
	}

	if kind == "" || kind == SearchArtists {
		where, orderBy := ArtistSearch("ar", "$1", "$2", "$3")
		rows, err := l.pool.Query(ctx, `
		SELECT `+artistCols+`
		  FROM artists ar
		 WHERE `+where+`
		 ORDER BY `+orderBy+`, ar.sort_key
		 LIMIT $4 OFFSET $5`, patterns, folded, prefix, limit, offset)
		if err != nil {
			return res, err
		}
		for rows.Next() {
			var a Artist
			if err := scanArtist(rows, &a); err != nil {
				rows.Close()
				return res, err
			}
			res.Artists = append(res.Artists, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
		if kind != "" {
			err = l.pool.QueryRow(ctx, `SELECT count(*) FROM artists ar WHERE `+where, patterns).Scan(&res.Total)
			return res, err
		}
	}

	if kind == "" || kind == SearchAlbums {
		where, orderBy := titled("al")
		rows, err := l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE `+where+`
		 ORDER BY `+orderBy+`, al.sort_key
		 LIMIT $4 OFFSET $5`, patterns, folded, prefix, limit, offset)
		if err != nil {
			return res, err
		}
		if res.Albums, err = collectAlbums(rows); err != nil {
			return res, err
		}
		if kind != "" {
			err = l.pool.QueryRow(ctx, `SELECT count(*) FROM albums al WHERE `+where, patterns).Scan(&res.Total)
			return res, err
		}
	}

	where, orderBy := titled("t")
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$5")+`
		  FROM tracks t`+trackJoins+`
		 WHERE `+where+`
		 ORDER BY `+orderBy+`, t.id
		 LIMIT $4 OFFSET $6`, patterns, folded, prefix, limit, userID, offset)
	if err != nil {
		return res, err
	}
	if res.Tracks, err = collectTracks(rows); err != nil {
		return res, err
	}
	if kind != "" {
		err = l.pool.QueryRow(ctx, `SELECT count(*) FROM tracks t WHERE `+where, patterns).Scan(&res.Total)
	}
	return res, err
}

// ArtistSearch returns the condition and the order of an artist search by any
// of an artist's names. patterns, exact and prefix are the placeholders of the
// LIKE patterns, the folded query and its prefix pattern. Exact matches of a
// name come first, then prefix matches, then shorter names.
func ArtistSearch(alias, patterns, exact, prefix string) (where, orderBy string) {
	key, alt := alias+".search_key", alias+".alt_keys"
	where = alias + ".merged_into IS NULL AND (" + key + " LIKE ALL (" + patterns + ") OR " + alt + " LIKE ALL (" + patterns + "))"
	orderBy = `(` + key + ` = ` + exact + ` OR ` + exact + ` = ANY(string_to_array(` + alt + `, E'\n'))) IS TRUE DESC,
		(` + key + ` LIKE ` + prefix + ` OR ` + alt + ` LIKE ` + prefix + ` OR ` + alt + ` LIKE '%' || E'\n' || ` + prefix + `) IS TRUE DESC,
		length(` + key + `)`
	return where, orderBy
}

// titleKeyBatch is the number of rows FillTitleKeys updates at once.
const titleKeyBatch = 5000

// FillTitleKeys sets title_key of albums and tracks that don't have one yet,
// such as rows from before the column existed: unchanged files are not read
// again by the scanner. It runs at startup.
func (l *Library) FillTitleKeys(ctx context.Context) error {
	for _, table := range []string{"albums", "tracks"} {
		if err := l.fillTitleKeys(ctx, table); err != nil {
			return fmt.Errorf("fill %s.title_key: %w", table, err)
		}
	}
	return nil
}

func (l *Library) fillTitleKeys(ctx context.Context, table string) error {
	// Paging by id: a title that folds to "" stays empty and must not come back.
	var last int64
	for {
		rows, err := l.pool.Query(ctx,
			`SELECT id, title FROM `+table+` WHERE title_key = '' AND id > $1 ORDER BY id LIMIT $2`, last, titleKeyBatch)
		if err != nil {
			return err
		}
		var ids []int64
		var keys []string
		var id int64
		var title string
		if _, err := pgx.ForEachRow(rows, []any{&id, &title}, func() error {
			ids = append(ids, id)
			keys = append(keys, textnorm.Fold(title))
			return nil
		}); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		last = ids[len(ids)-1]
		if _, err := l.pool.Exec(ctx, `
			UPDATE `+table+` x SET title_key = k.key
			  FROM unnest($1::bigint[], $2::text[]) AS k(id, key)
			 WHERE x.id = k.id`, ids, keys); err != nil {
			return err
		}
	}
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (l *Library) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	err := l.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM artists ar WHERE EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)),
		       (SELECT count(*) FROM albums),
		       count(*), coalesce(sum(duration_ms), 0), coalesce(sum(size), 0)
		  FROM tracks`).Scan(&s.Artists, &s.Albums, &s.Tracks, &s.DurationMS, &s.SizeBytes)
	return s, err
}

// TrackFile returns the path of a track's audio file.
func (l *Library) TrackFile(ctx context.Context, id int64) (string, error) {
	var path string
	err := l.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, id).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return path, err
}

// TrackSummary is what lookups for a song need: file, names, length.
type TrackSummary struct {
	Path       string
	Title      string
	Artist     string
	Album      string
	DurationMS int
}

// TrackSummary returns a track's file and names; the artist is the one the file
// names, which lookups by name know the song as.
func (l *Library) TrackSummary(ctx context.Context, id int64) (TrackSummary, error) {
	var t TrackSummary
	err := l.pool.QueryRow(ctx, `
		SELECT t.path, t.title, ar.name, al.title, t.duration_ms
		  FROM tracks t JOIN artists ar ON ar.id = coalesce(t.credited_artist_id, t.artist_id) JOIN albums al ON al.id = t.album_id
		 WHERE t.id = $1`, id).Scan(&t.Path, &t.Title, &t.Artist, &t.Album, &t.DurationMS)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// Cover says where an album's cover image is.
type Cover struct {
	// Local is the image file, or the audio file with embedded art, in the
	// music folder; empty if there is none.
	Local string
	// Art is the file name of a downloaded cover in the artwork cache; when
	// set it takes precedence over Local.
	Art string
}

// AlbumCover returns where to find the cover of an album.
func (l *Library) AlbumCover(ctx context.Context, id int64) (Cover, error) {
	var local, art *string
	err := l.pool.QueryRow(ctx, `SELECT cover_path, art_path FROM albums WHERE id = $1`, id).Scan(&local, &art)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && local == nil && art == nil) {
		return Cover{}, ErrNotFound
	}
	if err != nil {
		return Cover{}, err
	}
	var c Cover
	if local != nil {
		c.Local = *local
	}
	if art != nil {
		c.Art = *art
	}
	return c, nil
}

// ArtistImage returns the file name of the artist's photo in the artist
// picture cache, or ErrNotFound.
func (l *Library) ArtistImage(ctx context.Context, id int64) (string, error) {
	var name string
	err := l.pool.QueryRow(ctx, `SELECT image_path FROM artist_info WHERE artist_id = main_artist($1) AND image_path IS NOT NULL`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}
