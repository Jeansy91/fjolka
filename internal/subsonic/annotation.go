package subsonic

import (
	"context"
	"net/url"
	"slices"

	"github.com/jeansy91/fjolka/internal/library"
)

// Limits of the starred lists. getStarred has no paging, and apps read it to
// sync all favourites, so the caps are generous but finite.
const (
	starredSongs   = 5000
	starredAlbums  = 2000
	starredArtists = 2000
	// maxRequestIDs caps the ids one request may carry (star, scrobble ...).
	maxRequestIDs = 1000
)

func (s *Server) registerAnnotation() {
	s.register("star", s.star(true))
	s.register("unstar", s.star(false))
	s.register("getStarred", s.getStarred(false))
	s.register("getStarred2", s.getStarred(true))
	s.register("setRating", s.setRating)
}

// all returns every value of a repeated parameter (id=1&id=2).
func (p params) all(name string) []string { return url.Values(p)[name] }

// entities are song, album and artist ids, sorted out by their prefix.
type entities struct {
	tracks, albums, artists []int64
}

func (e entities) empty() bool { return len(e.tracks)+len(e.albums)+len(e.artists) == 0 }

func uniq(ids []int64) []int64 {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// parseEntities sorts the ids of the given parameters by kind. Every
// parameter takes songs, albums and artists, because apps differ in which
// one they put an album id in (the folder-style apps send albums as id).
func parseEntities(c *call, names ...string) (entities, error) {
	var e entities
	n := 0
	for _, name := range names {
		for _, raw := range c.p.all(name) {
			if n++; n > maxRequestIDs {
				return e, errGeneric("Too many ids")
			}
			prefix, id, ok := parseID(raw)
			if !ok {
				return e, errNotFound("Entry")
			}
			switch prefix {
			case prefixTrack:
				e.tracks = append(e.tracks, id)
			case prefixAlbum:
				e.albums = append(e.albums, id)
			case prefixArtist:
				e.artists = append(e.artists, id)
			default:
				return e, errNotFound("Entry")
			}
		}
	}
	e.tracks, e.albums, e.artists = uniq(e.tracks), uniq(e.albums), uniq(e.artists)
	return e, nil
}

// kinds describe the tables behind the three kinds of entities.
var kinds = []struct {
	subject, likes, ratings, col string
	ids                          func(entities) []int64
}{
	{"tracks", "likes", "track_ratings", "track_id", func(e entities) []int64 { return e.tracks }},
	{"albums", "album_likes", "album_ratings", "album_id", func(e entities) []int64 { return e.albums }},
	{"artists", "artist_likes", "artist_ratings", "artist_id", func(e entities) []int64 { return e.artists }},
}

// star stars or unstars songs, albums and artists (id, albumId, artistId,
// each possibly several times). Songs are the likes of the web app. The
// request is all or nothing: an unknown id fails it with error 70.
func (s *Server) star(on bool) handler {
	return func(c *call) error {
		e, err := parseEntities(c, "id", "albumId", "artistId")
		if err != nil {
			return err
		}
		if e.empty() {
			return errMissing("id")
		}
		// Ids of merged artist rows stand for their artist.
		if len(e.artists) > 0 {
			if e.artists, err = s.lib.MainArtists(c.ctx(), e.artists); err != nil {
				return err
			}
		}
		tx, err := s.db.Begin(c.ctx())
		if err != nil {
			return err
		}
		defer tx.Rollback(c.ctx()) //nolint:errcheck // no-op after commit
		for _, k := range kinds {
			ids := k.ids(e)
			if len(ids) == 0 {
				continue
			}
			if !on {
				if _, err := tx.Exec(c.ctx(), `DELETE FROM `+k.likes+` WHERE user_id = $1 AND `+k.col+` = ANY($2::bigint[])`, c.user.ID, ids); err != nil {
					return err
				}
				continue
			}
			// A song is liked or disliked, never both.
			if k.likes == "likes" {
				if _, err := library.LockRatedTracks(c.ctx(), tx, ids); err != nil {
					return err
				}
				if _, err := tx.Exec(c.ctx(), `DELETE FROM dislikes WHERE user_id = $1 AND track_id = ANY($2::bigint[])`, c.user.ID, ids); err != nil {
					return err
				}
			}
			// The CTE finds the ids that exist; the insert runs even though
			// only the count is read. Already starred items keep their date.
			var found int
			err := tx.QueryRow(c.ctx(), `
				WITH ex AS (SELECT id FROM `+k.subject+` WHERE id = ANY($2::bigint[])),
				     ins AS (INSERT INTO `+k.likes+` (user_id, `+k.col+`) SELECT $1, id FROM ex ON CONFLICT DO NOTHING)
				SELECT count(*) FROM ex`, c.user.ID, ids).Scan(&found)
			if err != nil {
				return err
			}
			if found != len(ids) {
				return errNotFound("Entry")
			}
		}
		return tx.Commit(c.ctx())
	}
}

// setRating stores a rating of 1 to 5 for a song, album or artist; 0 removes it.
func (s *Server) setRating(c *call) error {
	raw := c.p.str("id")
	if raw == "" {
		return errMissing("id")
	}
	if !c.p.has("rating") {
		return errMissing("rating")
	}
	rating := c.p.int("rating", -1)
	if rating < 0 || rating > 5 {
		return errGeneric("The rating must be between 0 and 5")
	}
	prefix, id, ok := parseID(raw)
	if !ok {
		return errNotFound("Entry")
	}
	var k int
	switch prefix {
	case prefixTrack:
		k = 0
	case prefixAlbum:
		k = 1
	case prefixArtist:
		k = 2
		main, err := s.lib.MainArtist(c.ctx(), id)
		if err != nil {
			return err
		}
		id = main
	default:
		return errNotFound("Entry")
	}
	t := kinds[k]
	if rating == 0 {
		var exists bool
		if err := s.db.QueryRow(c.ctx(), `SELECT EXISTS (SELECT 1 FROM `+t.subject+` WHERE id = $1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errNotFound("Entry")
		}
		_, err := s.db.Exec(c.ctx(), `DELETE FROM `+t.ratings+` WHERE user_id = $1 AND `+t.col+` = $2`, c.user.ID, id)
		return err
	}
	tag, err := s.db.Exec(c.ctx(), `
		INSERT INTO `+t.ratings+` (user_id, `+t.col+`, rating) SELECT $1, id, $3 FROM `+t.subject+` WHERE id = $2
		ON CONFLICT (user_id, `+t.col+`) DO UPDATE SET rating = excluded.rating, updated_at = now()`, c.user.ID, id, rating)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound("Entry")
	}
	return nil
}

// starredIDs returns the ids a person starred, newest first.
func (s *Server) starredIDs(ctx context.Context, table, col string, userID int64, limit int) ([]int64, error) {
	return s.ids(ctx, `SELECT `+col+` FROM `+table+` WHERE user_id = $1 ORDER BY created_at DESC, `+col+` DESC LIMIT $2`, userID, limit)
}

// getStarred and getStarred2 list the starred artists, albums and songs,
// newest first (up to the caps above).
func (s *Server) getStarred(id3 bool) handler {
	return func(c *call) error {
		var h searchHits
		if folderOK(c) {
			ctx, uid := c.ctx(), c.user.ID
			var err error
			var ids []int64
			if ids, err = s.starredIDs(ctx, "artist_likes", "artist_id", uid, starredArtists); err != nil {
				return err
			}
			if h.artists, err = s.artistsByIDs(ctx, uid, ids); err != nil {
				return err
			}
			if ids, err = s.starredIDs(ctx, "album_likes", "album_id", uid, starredAlbums); err != nil {
				return err
			}
			if h.albums, err = s.albumsByIDs(ctx, uid, ids); err != nil {
				return err
			}
			if ids, err = s.starredIDs(ctx, "likes", "track_id", uid, starredSongs); err != nil {
				return err
			}
			if h.songs, err = s.songsByIDs(ctx, uid, ids); err != nil {
				return err
			}
		}
		if id3 {
			out := &Starred2{Album: albumList(h.albums), Song: songChildren(h.songs)}
			for _, a := range h.artists {
				out.Artist = append(out.Artist, a.id3())
			}
			c.resp.Starred2 = out
			return nil
		}
		out := &Starred{Album: albumDirs(h.albums), Song: songChildren(h.songs)}
		for _, a := range h.artists {
			out.Artist = append(out.Artist, a.folder())
		}
		c.resp.Starred = out
		return nil
	}
}
