package subsonic

import (
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxQueue bounds a saved play queue.
const maxQueue = 2000

func (s *Server) registerPlayQueue() {
	s.register("savePlayQueue", s.savePlayQueue(false))
	s.register("savePlayQueueByIndex", s.savePlayQueue(true))
	s.register("getPlayQueue", s.getPlayQueue(false))
	s.register("getPlayQueueByIndex", s.getPlayQueue(true))
}

// savePlayQueue stores the queue of the person (one per person, so another
// device can carry on): song ids, the current song and the position in it.
// Without ids the saved queue is removed. The classic call names the current
// song by id, the OpenSubsonic "ByIndex" call by its place in the queue,
// which is unambiguous when a song is queued twice.
func (s *Server) savePlayQueue(byIndex bool) handler {
	return func(c *call) error {
		raw := c.p.all("id")
		if len(raw) > maxQueue {
			return errGeneric("The queue is too long")
		}
		ids := make([]int64, len(raw))
		for i, r := range raw {
			id, ok := parseKind(r, prefixTrack)
			if !ok {
				return errNotFound("Song")
			}
			ids[i] = id
		}
		cur := 0
		if byIndex {
			if c.p.has("currentIndex") {
				cur = c.p.int("currentIndex", -1)
				if cur < 0 || cur >= max(len(ids), 1) {
					return errGeneric("currentIndex is outside the queue")
				}
			}
		} else if r := c.p.str("current"); r != "" {
			id, ok := parseKind(r, prefixTrack)
			if !ok {
				return errNotFound("Song")
			}
			found := false
			for i, v := range ids {
				if v == id {
					cur, found = i, true
					break
				}
			}
			if !found {
				return errGeneric("current is not in the queue")
			}
		}
		if len(ids) == 0 {
			_, err := s.db.Exec(c.ctx(), `DELETE FROM play_queues WHERE user_id = $1`, c.user.ID)
			return err
		}
		position := max(int64(c.p.int("position", 0)), 0)
		_, err := s.db.Exec(c.ctx(), `
			INSERT INTO play_queues (user_id, track_ids, current_index, position_ms, changed_at, changed_by)
			VALUES ($1, $2, $3, $4, now(), $5)
			ON CONFLICT (user_id) DO UPDATE SET track_ids = excluded.track_ids, current_index = excluded.current_index,
			       position_ms = excluded.position_ms, changed_at = excluded.changed_at, changed_by = excluded.changed_by`,
			c.user.ID, ids, cur, position, strings.TrimSpace(c.p.str("c")))
		return err
	}
}

// getPlayQueue returns the saved queue, or nothing if there is none. Songs
// that are gone from the library are left out; the current song moves to the
// next one that is still there.
func (s *Server) getPlayQueue(byIndex bool) handler {
	return func(c *call) error {
		var ids []int64
		var cur int
		var pos int64
		var changed time.Time
		var by string
		err := s.db.QueryRow(c.ctx(), `
			SELECT track_ids, current_index, position_ms, changed_at, changed_by FROM play_queues WHERE user_id = $1`, c.user.ID).
			Scan(&ids, &cur, &pos, &changed, &by)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
		if err != nil {
			return err
		}
		exists := make(map[int64]bool, len(songs))
		for _, r := range songs {
			exists[r.ID] = true
		}
		idx := 0 // the current song's place among the songs that still exist
		for i := 0; i < cur && i < len(ids); i++ {
			if exists[ids[i]] {
				idx++
			}
		}
		if len(songs) > 0 {
			idx = min(idx, len(songs)-1)
		}
		entries := songChildren(songs)
		if byIndex {
			out := &PlayQueueByIndex{Position: pos, Username: c.user.Username, Changed: formatTime(changed), ChangedBy: by, Entry: entries}
			if len(songs) > 0 {
				out.CurrentIndex = &idx
			}
			c.resp.PlayQueueByIndex = out
			return nil
		}
		out := &PlayQueue{Position: pos, Username: c.user.Username, Changed: formatTime(changed), ChangedBy: by, Entry: entries}
		if len(songs) > 0 {
			out.Current = trackID(songs[idx].ID)
		}
		c.resp.PlayQueue = out
		return nil
	}
}
