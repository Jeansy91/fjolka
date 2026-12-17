package subsonic

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

func (s *Server) registerScrobble() {
	s.register("scrobble", s.scrobble)
	s.register("getNowPlaying", s.getNowPlaying)
}

const (
	// duplicateWindow is how close two scrobbles of the same song by the same
	// person have to be to count as one (apps resend after a bad connection).
	duplicateWindow = 5 * time.Second
	// nowPlayingSlack is added to the song's length before a "now playing"
	// entry expires, for pauses and a late next song.
	nowPlayingSlack = 2 * time.Minute
	minNowPlaying   = time.Minute
)

// nowEntry is what one person is listening to right now.
type nowEntry struct {
	trackID  int64
	username string
	started  time.Time
	expires  time.Time
	client   string
}

// nowPlaying keeps the "now playing" entries in memory: they are only
// interesting for a few minutes and would only wear out the database.
type nowPlaying struct {
	mu sync.Mutex
	by map[int64]nowEntry // by user id
}

func (n *nowPlaying) set(userID int64, e nowEntry, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.by == nil {
		n.by = map[int64]nowEntry{}
	}
	n.dropExpired(now)
	n.by[userID] = e
}

// clear removes the entry of a person if it is for that song (the play was
// reported, so it is not "now" any more).
func (n *nowPlaying) clear(userID, trackID int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if e, ok := n.by[userID]; ok && e.trackID == trackID {
		delete(n.by, userID)
	}
}

// list returns the entries that haven't expired, newest first.
func (n *nowPlaying) list(now time.Time) []nowEntry {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.dropExpired(now)
	out := make([]nowEntry, 0, len(n.by))
	for _, e := range n.by {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].started.Equal(out[j].started) {
			return out[i].started.After(out[j].started)
		}
		return out[i].username < out[j].username
	})
	return out
}

func (n *nowPlaying) dropExpired(now time.Time) {
	for id, e := range n.by {
		if !e.expires.After(now) {
			delete(n.by, id)
		}
	}
}

// scrobble reports plays. submission=true (the default) records a play in
// the history, like the web app does, with the start time the app gives
// (milliseconds; "time" can repeat, one per id). submission=false only says
// "this is playing now" (getNowPlaying).
func (s *Server) scrobble(c *call) error {
	raw := c.p.all("id")
	if len(raw) == 0 {
		return errMissing("id")
	}
	if len(raw) > maxRequestIDs {
		return errGeneric("Too many ids")
	}
	trackIDs := make([]int64, len(raw))
	for i, r := range raw {
		id, ok := parseKind(r, prefixTrack)
		if !ok {
			return errNotFound("Song")
		}
		trackIDs[i] = id
	}
	durations, err := s.durations(c, trackIDs)
	if err != nil {
		return err
	}
	now := s.now()
	submission := !strings.EqualFold(strings.TrimSpace(c.p.str("submission")), "false")
	client := c.p.str("c")

	if !submission {
		id := trackIDs[len(trackIDs)-1]
		dur := time.Duration(durations[id]) * time.Millisecond
		s.playing.set(c.user.ID, nowEntry{
			trackID: id, username: c.user.Username, started: now, client: client,
			expires: now.Add(max(dur, minNowPlaying) + nowPlayingSlack),
		}, now)
		return nil
	}

	times := c.p.all("time")
	// One at a time: the check for a duplicate and the insert must not interleave
	// with a resend of the same scrobble.
	s.scrobbleMu.Lock()
	defer s.scrobbleMu.Unlock()
	for i, id := range trackIDs {
		dur := durations[id]
		started := now
		if i < len(times) {
			if ms, err := strconv.ParseInt(strings.TrimSpace(times[i]), 10, 64); err == nil && ms > 0 {
				// The same limits as RecordPlay: no future, nothing older than a year.
				if t := time.UnixMilli(ms); !t.After(now.Add(time.Minute)) && !t.Before(now.AddDate(-1, 0, 0)) {
					started = t
				}
			}
		}
		var dup bool
		err := s.db.QueryRow(c.ctx(), `
			SELECT EXISTS (SELECT 1 FROM plays WHERE user_id = $1 AND track_id = $2
			                  AND started_at BETWEEN $3::timestamptz - $4::interval AND $3::timestamptz + $4::interval)`,
			c.user.ID, id, started, duplicateWindow.String()).Scan(&dup)
		if err != nil {
			return err
		}
		if !dup {
			err = s.lib.RecordPlay(c.ctx(), c.user.ID, library.Play{
				TrackID: id, StartedAt: started, PlayedMS: dur, DurationMS: dur, Context: "subsonic",
			})
			if err != nil {
				return err
			}
		}
		s.playing.clear(c.user.ID, id)
	}
	return nil
}

// durations returns the length of the songs in milliseconds; an unknown song
// is error 70.
func (s *Server) durations(c *call, ids []int64) (map[int64]int, error) {
	rows, err := s.db.Query(c.ctx(), `SELECT id, duration_ms FROM tracks WHERE id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]int, len(ids))
	for rows.Next() {
		var id int64
		var d int
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		out[id] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, errNotFound("Song")
		}
	}
	return out, nil
}

// getNowPlaying lists what everybody on the server is listening to.
func (s *Server) getNowPlaying(c *call) error {
	now := s.now()
	entries := s.playing.list(now)
	out := &NowPlaying{}
	c.resp.NowPlaying = out
	if len(entries) == 0 {
		return nil
	}
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.trackID
	}
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	byID := make(map[int64]songRow, len(songs))
	for _, r := range songs {
		byID[r.ID] = r
	}
	for _, e := range entries {
		r, ok := byID[e.trackID]
		if !ok {
			continue // the song is gone
		}
		out.Entry = append(out.Entry, NowPlayingEntry{
			Child: r.child(), Username: e.username, MinutesAgo: int(now.Sub(e.started) / time.Minute), PlayerName: e.client,
		})
	}
	return nil
}
