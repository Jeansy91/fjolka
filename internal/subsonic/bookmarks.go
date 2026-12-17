package subsonic

import "time"

// maxBookmarks bounds getBookmarks.
const maxBookmarks = 1000

func (s *Server) registerBookmarks() {
	s.register("getBookmarks", s.getBookmarks)
	s.register("createBookmark", s.createBookmark)
	s.register("deleteBookmark", s.deleteBookmark)
}

// getBookmarks lists the person's bookmarks, the most recently changed first.
func (s *Server) getBookmarks(c *call) error {
	rows, err := s.db.Query(c.ctx(), `
		SELECT track_id, position_ms, comment, created_at, changed_at FROM bookmarks
		 WHERE user_id = $1 ORDER BY changed_at DESC, track_id DESC LIMIT $2`, c.user.ID, maxBookmarks)
	if err != nil {
		return err
	}
	type bm struct {
		track            int64
		pos              int64
		comment          string
		created, changed time.Time
	}
	var list []bm
	var ids []int64
	for rows.Next() {
		var b bm
		if err := rows.Scan(&b.track, &b.pos, &b.comment, &b.created, &b.changed); err != nil {
			rows.Close()
			return err
		}
		list = append(list, b)
		ids = append(ids, b.track)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	out := &Bookmarks{}
	c.resp.Bookmarks = out
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	byID := make(map[int64]songRow, len(songs))
	for _, r := range songs {
		byID[r.ID] = r
	}
	for _, b := range list {
		if r, ok := byID[b.track]; ok {
			out.Bookmark = append(out.Bookmark, Bookmark{
				Position: b.pos, Username: c.user.Username, Comment: b.comment,
				Created: formatTime(b.created), Changed: formatTime(b.changed), Entry: r.child(),
			})
		}
	}
	return nil
}

// createBookmark saves a position in a song, replacing an earlier bookmark
// of the same song.
func (s *Server) createBookmark(c *call) error {
	id, err := idParam(c, prefixTrack)
	if err != nil {
		return err
	}
	if !c.p.has("position") {
		return errMissing("position")
	}
	pos := max(int64(c.p.int("position", 0)), 0)
	comment := c.p.str("comment")
	if len(comment) > maxPlaylistComment {
		return errGeneric("The comment is too long")
	}
	tag, err := s.db.Exec(c.ctx(), `
		INSERT INTO bookmarks (user_id, track_id, position_ms, comment) SELECT $1, id, $3, $4 FROM tracks WHERE id = $2
		ON CONFLICT (user_id, track_id) DO UPDATE SET position_ms = excluded.position_ms, comment = excluded.comment, changed_at = now()`,
		c.user.ID, id, pos, comment)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound("Song")
	}
	return nil
}

func (s *Server) deleteBookmark(c *call) error {
	id, err := idParam(c, prefixTrack)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(c.ctx(), `DELETE FROM bookmarks WHERE user_id = $1 AND track_id = $2`, c.user.ID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound("Bookmark")
	}
	return nil
}
