package subsonic

import (
	"context"
	"strings"
)

const (
	maxListSize = 500
	// playWindow limits how much play history "recent" and "frequent" read,
	// so the cost stays small for people with years of history.
	recentWindow   = 5000
	frequentWindow = 20000
)

func (s *Server) registerLists() {
	s.register("getAlbumList", s.getAlbumList(false))
	s.register("getAlbumList2", s.getAlbumList(true))
	s.register("getRandomSongs", s.getRandomSongs)
	s.register("getSongsByGenre", s.getSongsByGenre)
}

// getAlbumList and getAlbumList2 differ only in the shape of the answer
// (folders against tag-based albums).
func (s *Server) getAlbumList(id3 bool) handler {
	return func(c *call) error {
		listType := c.p.str("type")
		if listType == "" {
			return errMissing("type")
		}
		size := clamp(c.p.int("size", 10), 0, maxListSize)
		offset := max(c.p.int("offset", 0), 0)
		var ids []int64
		if folderOK(c) {
			var err error
			ids, err = s.albumIDs(c, listType, size, offset)
			if err != nil {
				return err
			}
		}
		albums, err := s.albumsByIDs(c.ctx(), c.user.ID, ids)
		if err != nil {
			return err
		}
		if id3 {
			c.resp.AlbumList2 = &AlbumList2{Album: albumList(albums)}
		} else {
			c.resp.AlbumList = &AlbumList{Album: albumDirs(albums)}
		}
		return nil
	}
}

// albumIDs returns one page of album ids for a list type. "highest" (best
// rated) lists the albums the person rated, best first; "starred" are the
// starred albums, most recently starred first.
func (s *Server) albumIDs(c *call, listType string, size, offset int) ([]int64, error) {
	ctx := c.ctx()
	uid := c.user.ID
	switch listType {
	case "random":
		return s.ids(ctx, `SELECT id FROM albums ORDER BY random() LIMIT $1`, size)
	case "newest":
		return s.ids(ctx, `SELECT id FROM albums ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`, size, offset)
	case "alphabeticalByName":
		return s.ids(ctx, `SELECT id FROM albums ORDER BY sort_key, id LIMIT $1 OFFSET $2`, size, offset)
	case "alphabeticalByArtist":
		return s.ids(ctx, `
			SELECT al.id FROM albums al JOIN artists ar ON ar.id = al.artist_id
			 ORDER BY ar.sort_key, ar.id, al.sort_key, al.id LIMIT $1 OFFSET $2`, size, offset)
	case "byYear":
		if !c.p.has("fromYear") {
			return nil, errMissing("fromYear")
		}
		if !c.p.has("toYear") {
			return nil, errMissing("toYear")
		}
		from, to := c.p.int("fromYear", 0), c.p.int("toYear", 0)
		order := `year, sort_key, id`
		if from > to { // a descending range lists the newest first
			from, to = to, from
			order = `year DESC, sort_key, id`
		}
		return s.ids(ctx, `SELECT id FROM albums WHERE year BETWEEN $1 AND $2 ORDER BY `+order+` LIMIT $3 OFFSET $4`, from, to, size, offset)
	case "byGenre":
		genre := strings.TrimSpace(c.p.str("genre"))
		if genre == "" {
			return nil, errMissing("genre")
		}
		return s.ids(ctx, `
			SELECT al.id FROM albums al
			 WHERE al.id IN (SELECT album_id FROM tracks WHERE lower(genre) = lower($1)) OR lower(al.genre) = lower($1)
			 ORDER BY al.sort_key, al.id LIMIT $2 OFFSET $3`, genre, size, offset)
	case "recent":
		return s.ids(ctx, `
			SELECT t.album_id
			  FROM (SELECT track_id, started_at FROM plays WHERE user_id = $1 AND track_id IS NOT NULL
			         ORDER BY started_at DESC LIMIT $2) p
			  JOIN tracks t ON t.id = p.track_id
			 GROUP BY t.album_id ORDER BY max(p.started_at) DESC, t.album_id LIMIT $3 OFFSET $4`, uid, recentWindow, size, offset)
	case "highest":
		return s.ids(ctx, `
			SELECT album_id FROM album_ratings WHERE user_id = $1
			 ORDER BY rating DESC, updated_at DESC, album_id DESC LIMIT $2 OFFSET $3`, uid, size, offset)
	case "frequent":
		return s.ids(ctx, `
			SELECT t.album_id
			  FROM (SELECT track_id, started_at FROM plays WHERE user_id = $1 AND track_id IS NOT NULL AND NOT skipped
			         ORDER BY started_at DESC LIMIT $2) p
			  JOIN tracks t ON t.id = p.track_id
			 GROUP BY t.album_id ORDER BY count(*) DESC, max(p.started_at) DESC, t.album_id LIMIT $3 OFFSET $4`, uid, frequentWindow, size, offset)
	case "starred":
		return s.ids(ctx, `
			SELECT album_id FROM album_likes WHERE user_id = $1
			 ORDER BY created_at DESC, album_id DESC LIMIT $2 OFFSET $3`, uid, size, offset)
	}
	return nil, errGeneric("Unknown list type: " + listType)
}

func (s *Server) getRandomSongs(c *call) error {
	size := clamp(c.p.int("size", 10), 0, maxListSize)
	out := &Songs{}
	c.resp.RandomSongs = out
	if size == 0 || !folderOK(c) {
		return nil
	}
	genre := strings.TrimSpace(c.p.str("genre"))
	from, to := c.p.int("fromYear", 0), c.p.int("toYear", 0)
	hasYears := c.p.has("fromYear") || c.p.has("toYear")
	var ids []int64
	var err error
	if genre == "" && !hasYears {
		ids, err = s.randomTrackIDs(c.ctx(), size)
	} else {
		if !c.p.has("fromYear") {
			from = 0
		}
		if !c.p.has("toYear") {
			to = 9999
		}
		// A filter narrows the choice to a part of the library, so sorting that
		// part randomly is cheap enough (and keeps the result fair).
		ids, err = s.ids(c.ctx(), `
			SELECT t.id FROM tracks t JOIN albums al ON al.id = t.album_id
			 WHERE ($1 = '' OR lower(t.genre) = lower($1))
			   AND coalesce(t.year, al.year, 0) BETWEEN $2 AND $3
			 ORDER BY random() LIMIT $4`, genre, from, to, size)
	}
	if err != nil {
		return err
	}
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	out.Song = songChildren(songs)
	return nil
}

// randomTrackIDs picks random songs from the whole library without sorting
// it: it draws random numbers between the smallest and largest song id and
// keeps those that exist. Gaps (removed songs) are made up for by drawing
// more numbers; a library that is mostly gaps falls back to a full sort.
func (s *Server) randomTrackIDs(ctx context.Context, size int) ([]int64, error) {
	var lo, hi, total int64
	if err := s.db.QueryRow(ctx, `SELECT coalesce(min(id), 0), coalesce(max(id), 0), count(*) FROM tracks`).Scan(&lo, &hi, &total); err != nil {
		return nil, err
	}
	if total == 0 {
		return nil, nil
	}
	want := int(min(int64(size), total))
	if total <= int64(want)*2 || hi-lo+1 > total*8 {
		return s.ids(ctx, `SELECT id FROM tracks ORDER BY random() LIMIT $1`, want)
	}
	// Draw more numbers than needed: duplicates and gaps are dropped. The
	// survivors are shuffled before cutting, or the plan's order would decide.
	draws := want*2 + 8
	for range 3 {
		ids, err := s.ids(ctx, `
			SELECT t.id FROM (SELECT DISTINCT $1::bigint + floor(random() * $2::bigint)::bigint AS id
			                    FROM generate_series(1, $3::int)) d
			  JOIN tracks t ON t.id = d.id ORDER BY random() LIMIT $4`, lo, hi-lo+1, draws, want)
		if err != nil {
			return nil, err
		}
		if len(ids) >= want {
			return ids, nil
		}
		draws *= 3
	}
	return s.ids(ctx, `SELECT id FROM tracks ORDER BY random() LIMIT $1`, want)
}

func (s *Server) getSongsByGenre(c *call) error {
	genre := strings.TrimSpace(c.p.str("genre"))
	if genre == "" {
		return errMissing("genre")
	}
	count := clamp(c.p.int("count", 10), 0, maxListSize)
	offset := max(c.p.int("offset", 0), 0)
	out := &Songs{}
	c.resp.SongsByGenre = out
	if !folderOK(c) {
		return nil
	}
	ids, err := s.ids(c.ctx(), `
		SELECT t.id FROM tracks t WHERE lower(t.genre) = lower($1)
		 ORDER BY t.album_id, t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.id LIMIT $2 OFFSET $3`, genre, count, offset)
	if err != nil {
		return err
	}
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	out.Song = songChildren(songs)
	return nil
}
