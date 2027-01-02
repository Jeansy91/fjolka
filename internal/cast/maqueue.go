package cast

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// Keeping Fjolka's queue and the hub's the same: sending it, sending edits,
// and reading back what was changed in the hub.

var errNothingToPlay = errors.New("the hub has none of the songs")

// readQueue reads the hub's whole queue.
func (s *maSession) readQueue(ctx context.Context) ([]HubItem, error) {
	out := []HubItem{}
	for len(out) < HubMaxItems {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := s.hub.Items(ctx, s.id, hubPageSize, len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, page[:min(len(page), hubPageSize, HubMaxItems-len(out))]...)
		if len(page) < hubPageSize {
			break
		}
	}
	return out, nil
}

// matchItems gives the items from `from` on the IDs of the hub entries from
// `at` on, in order. Songs the hub left out get none.
func matchItems(ids []string, items []Item, from int, list []HubItem, at int) {
	for i := from; i < len(items); i++ {
		ids[i] = ""
		for k := at; k < len(list); k++ {
			if list[k].TrackID == items[i].Track.ID {
				ids[i], at = list[k].ID, k+1
				break
			}
		}
	}
}

// remap matches the items with the hub's queue around the current song.
func (s *maSession) remap() {
	ids := slices.Clone(s.ids)
	p := s.hubIndex(ids[s.index])
	if p < 0 {
		matchItems(ids, s.items, 0, s.ma, 0)
	} else {
		matchItems(ids, s.items, s.index+1, s.ma, p+1)
		there := map[string]bool{}
		for _, h := range s.ma {
			there[h.ID] = true
		}
		for i := range s.index {
			if !there[ids[i]] {
				ids[i] = ""
			}
		}
	}
	s.ids = ids
}

func (s *maSession) hubIndex(itemID string) int {
	if itemID == "" {
		return -1
	}
	return slices.IndexFunc(s.ma, func(h HubItem) bool { return h.ID == itemID })
}

// nearest is the first item from index on with an ID, else one before it, or -1.
func nearest(ids []string, index int) int {
	for i := index; i < len(ids); i++ {
		if ids[i] != "" {
			return i
		}
	}
	for i := index - 1; i >= 0; i-- {
		if ids[i] != "" {
			return i
		}
	}
	return -1
}

// reload sends the whole queue and, with play, starts the current song at the
// current position.
func (s *maSession) reload(play bool) {
	s.loading, s.stopped, s.stale, s.dirty, s.seeked = true, true, false, false, false
	s.expect = expectation{volume: s.expect.volume}
	s.jobs = slices.DeleteFunc(s.jobs, func(j maJob) bool { return j.key != "volume" })
	stopTimer(&s.sync)
	stopTimer(&s.linger)
	if !s.loaded {
		s.setStatus(statusConnecting)
	}
	gen := s.gen.Add(1)
	items, index, pos := s.items, s.index, int(s.pos)
	tracks := make([]int64, len(items))
	for i := range items {
		tracks[i] = items[i].Track.ID
	}
	old := func() bool { return s.dead.Load() || s.gen.Load() != gen }
	s.enqueue("load", func(ctx context.Context) func() {
		var list []HubItem
		var ids []string
		var target int
		var err error
		for _, step := range []func() error{
			func() error { return s.hub.Clear(ctx, s.id) },
			func() error {
				// A hub that can't switch these off still plays.
				if err := s.hub.Prepare(ctx, s.id); errors.Is(err, ErrHubUnreachable) {
					return err
				}
				return nil
			},
			func() error { return s.hub.Add(ctx, s.id, tracks, false) },
			func() (err error) { list, err = s.readQueue(ctx); return err },
			func() error {
				ids = make([]string, len(items))
				matchItems(ids, items, 0, list, 0)
				if target = nearest(ids, index); target < 0 {
					return errNothingToPlay
				}
				if !play {
					return nil
				}
				at := pos
				if target != index {
					at = 0
				}
				return s.playIndex(ids[target], at)
			},
		} {
			if old() {
				return func() {}
			}
			if err = step(); err != nil {
				break
			}
		}
		return func() {
			if s.gen.Load() != gen {
				return
			}
			if err != nil {
				s.loadFailed(err)
				return
			}
			s.sent(items, ids, list, play)
		}
	})
}

func (s *maSession) loadFailed(err error) {
	s.m.o.Log.Debug("music assistant queue", "player", s.id, "err", err)
	switch {
	case errors.Is(err, ErrHubUnreachable) && s.loaded:
		if !s.lost {
			s.lose()
		} else {
			s.wait()
		}
	case !s.loaded && (errors.Is(err, ErrHubUnreachable) || errors.Is(err, ErrHubToken)):
		s.abort(errConnect)
	case errors.Is(err, ErrHubToken):
		s.abort(errLost)
	default:
		s.m.o.Log.Warn("music assistant cannot play the queue", "player", s.id, "err", err)
		s.abort(errPlayback)
	}
}

// sent takes over a queue that reload sent. The person may have gone on since.
func (s *maSession) sent(items []Item, ids []string, list []HubItem, played bool) {
	s.loading, s.loaded = false, true
	s.found()
	s.ma, s.sawActive = list, false
	s.missing = map[int64]bool{}
	for i := range items {
		if ids[i] == "" {
			s.missing[items[i].Track.ID] = true
		}
	}
	// Edits made meanwhile keep the current song; match them again.
	edited := !slices.EqualFunc(s.items, items, Item.same)
	if edited {
		s.ids = make([]string, len(s.items))
		matchItems(s.ids, s.items, 0, list, 0)
	} else {
		s.ids = ids
	}
	if s.ids[s.index] == "" {
		if i := nearest(s.ids, s.index); i >= 0 { // the hub left the song out
			s.report(true)
			s.changeSong(i)
		}
	}
	s.lastCheck, s.lastCurrent = time.Now(), s.ids[s.index]
	if played {
		s.stopped = false
		s.expect = expectation{active: true, until: time.Now().Add(s.m.o.Timing.HubSettle), itemID: s.ids[s.index], state: statusPlaying, seek: float64(int(s.pos)), volume: s.expect.volume}
		if s.seeked {
			s.seek(s.pos)
		}
		if !s.wantPlay {
			s.pause()
		}
	} else {
		s.setStatus(statusPaused)
		if s.wantPlay {
			s.play()
		}
	}
	if edited && !s.loading {
		if s.stopped {
			s.stale = true
		} else {
			s.dirty = true
			s.scheduleEdits()
		}
	}
	s.epoch++
	s.pollSoon()
}

func (s *maSession) scheduleEdits() { setTimer(&s.sync, s.m.o.Timing.HubSync) }

// sendEdits makes what follows the current song in the hub match ours. What
// comes before it needs no sending.
func (s *maSession) sendEdits() {
	if !s.dirty || s.over || s.status == statusError {
		return
	}
	if s.loading || s.lost || s.running || len(s.jobs) > 0 {
		s.scheduleEdits()
		return
	}
	s.dirty = false
	p := s.hubIndex(s.ids[s.index])
	if s.stopped || p < 0 {
		s.stale = true
		return
	}
	var want []int64
	for _, it := range s.items[s.index+1:] {
		if !s.missing[it.Track.ID] {
			want = append(want, it.Track.ID)
		}
	}
	after := s.ma[p+1:]
	if slices.EqualFunc(after, want, func(h HubItem, id int64) bool { return h.TrackID == id }) {
		s.remap()
		return
	}
	s.enqueue("sync", func(ctx context.Context) func() {
		var err error
		if len(want) > 0 {
			err = s.hub.Add(ctx, s.id, want, true)
		} else {
			for i := len(after) - 1; i >= 0 && !s.dead.Load(); i-- {
				// The song the player holds already can't be removed; it plays.
				if derr := s.hub.Delete(ctx, s.id, after[i].ID); errors.Is(derr, ErrHubUnreachable) {
					err = derr
					break
				}
			}
		}
		var list []HubItem
		if err == nil {
			list, err = s.readQueue(ctx)
		}
		return func() {
			switch {
			case errors.Is(err, ErrHubUnreachable):
				s.dirty = true
				s.lose()
			case errors.Is(err, ErrHubToken):
				s.abort(errLost)
			case err != nil:
				s.m.o.Log.Warn("music assistant queue edit", "player", s.id, "err", err)
				s.stale = true
			default:
				s.ma = list
				// A song added now that the hub doesn't take is missing too.
				has := map[int64]bool{}
				for _, h := range list {
					has[h.TrackID] = true
				}
				for _, id := range want {
					if !has[id] {
						s.missing[id] = true
					}
				}
				s.remap()
			}
			s.pollSoon()
		}
	})
}

// answer is what one poll brought back.
type answer struct {
	queue  *HubQueue
	player *HubPlayer
	list   []HubItem // the whole queue, if it was read
	tracks []library.Track
	err    error
}

// follow asks the hub for the state of the queue.
func (s *maSession) follow() {
	now := time.Now()
	checkDue := now.Sub(s.lastCheck) >= s.m.o.Timing.HubCheck
	playerDue := now.Sub(s.lastPlayer) >= s.m.o.Timing.HubPlayer
	epoch, userID := s.epoch, s.userID
	// The slices are replaced, never changed, so the job may read them.
	ids, ma, current := s.ids, s.ma, s.lastCurrent
	known := map[int64]bool{}
	for _, it := range s.items {
		known[it.Track.ID] = true
	}
	s.start(func(ctx context.Context) func() {
		a := s.ask(ctx, playerDue, checkDue, current, ids, ma)
		var fresh []int64
		for _, h := range a.list {
			if h.TrackID > 0 && !known[h.TrackID] {
				fresh = append(fresh, h.TrackID)
			}
		}
		if len(fresh) > 0 && s.m.o.Tracks != nil {
			var err error
			if a.tracks, err = s.m.o.Tracks(ctx, userID, fresh); err != nil {
				s.m.o.Log.Warn("look up songs of the hub's queue", "err", err)
				a.list = nil // try again
			}
		}
		return func() {
			if s.epoch != epoch || s.status == statusError { // out of date
				if s.lost && s.status != statusError {
					setTimer(&s.retry, s.m.o.Timing.HubPoll)
				}
				return
			}
			if checkDue {
				s.lastCheck = now
			}
			if playerDue {
				s.lastPlayer = now
			}
			s.answered(a)
		}
	})
}

func (s *maSession) ask(ctx context.Context, playerDue, checkDue bool, current string, ids []string, ma []HubItem) (a answer) {
	if a.queue, a.err = s.hub.Queue(ctx, s.id); a.err != nil || a.queue == nil {
		return a
	}
	if playerDue {
		if a.player, a.err = s.hub.Player(ctx, s.id); a.err != nil {
			return a
		}
	}
	q := a.queue
	if q.Items == 0 {
		return a
	}
	full := min(q.Items, HubMaxItems) != len(ma) || (q.CurrentID != "" && !slices.Contains(ids, q.CurrentID))
	if !full && q.Index >= 0 && q.Index < len(ma) && (checkDue || q.CurrentID != current) {
		page, err := s.hub.Items(ctx, s.id, hubWindow, q.Index)
		if err != nil {
			a.err = err
			return a
		}
		full = !slices.Equal(page, ma[q.Index:q.Index+min(hubWindow, len(ma)-q.Index)])
	}
	if full {
		a.list, a.err = s.readQueue(ctx)
	}
	return a
}

func (s *maSession) answered(a answer) {
	q := a.queue
	switch {
	case errors.Is(a.err, ErrHubToken):
		s.abort(errLost)
		return
	case a.err != nil || q == nil || !q.Available || (a.player != nil && !a.player.Available):
		if a.err != nil {
			s.m.o.Log.Debug("music assistant poll", "player", s.id, "err", a.err)
		}
		if s.lost {
			s.wait()
		} else {
			s.lose()
		}
		return
	}
	s.found()
	if a.player != nil {
		s.applyPlayer(*a.player)
	}
	if s.expect.active {
		if !s.matches(q) && (s.expect.until.IsZero() || time.Now().Before(s.expect.until)) {
			if s.status == statusConnecting {
				s.setStatus(statusBuffering)
			}
			return
		}
		s.expect.active = false
	}
	s.lastCurrent = q.CurrentID
	if q.Active {
		s.sawActive = true
	}
	foreign := a.player != nil && a.player.ActiveSource != "" && a.player.ActiveSource != s.id
	if q.Items == 0 || (s.sawActive && (!q.Active || foreign)) {
		s.takenOver()
		return
	}
	if a.list != nil && !s.adopt(q, a.list, a.tracks) {
		return
	}
	s.apply(q)
}

// adopt takes over a queue that was changed in the hub. It returns false when
// that ended the session.
func (s *maSession) adopt(q *HubQueue, list []HubItem, tracks []library.Track) bool {
	old := map[string]int{}
	for i, id := range s.ids {
		if id != "" {
			old[id] = i
		}
	}
	if !slices.ContainsFunc(list, func(h HubItem) bool { _, ok := old[h.ID]; return ok }) {
		s.takenOver()
		return false
	}
	if i := slices.IndexFunc(list, func(h HubItem) bool { return h.ID == q.CurrentID }); i >= 0 && list[i].TrackID == 0 {
		s.m.o.Log.Info("music assistant plays something else", "player", s.id)
		s.finish(false)
		return false
	}

	byTrack := map[int64]library.Track{}
	nextKey := 1.0
	for _, it := range s.items {
		byTrack[it.Track.ID] = it.Track
		if v, err := strconv.ParseFloat(string(it.Key), 64); err == nil && v >= nextKey && v < 1<<52 {
			nextKey = math.Floor(v) + 1
		}
	}
	for _, t := range tracks {
		byTrack[t.ID] = t
	}
	build := func(items []Item, ids []string, rest []HubItem) ([]Item, []string) {
		for _, h := range rest {
			if i, ok := old[h.ID]; ok {
				items, ids = append(items, s.items[i]), append(ids, h.ID)
			} else if t, ok := byTrack[h.TrackID]; ok {
				key := json.RawMessage(strconv.FormatInt(int64(nextKey), 10))
				nextKey++
				items, ids = append(items, Item{Track: t, Key: key}), append(ids, h.ID)
			}
		}
		return items, ids
	}
	var items []Item
	var ids []string
	// Where the hub's queue is as before up to the current song, ours stays:
	// it may differ there after edits that were never sent.
	p := s.hubIndex(s.ids[s.index])
	if p >= 0 && p < len(list) && slices.Equal(list[:p+1], s.ma[:p+1]) {
		items, ids = build(slices.Clone(s.items[:s.index+1]), slices.Clone(s.ids[:s.index+1]), list[p+1:])
	}
	if items == nil || (q.CurrentID != "" && !slices.Contains(ids, q.CurrentID)) {
		items, ids = build(nil, nil, list)
	}
	index := slices.Index(ids, q.CurrentID)
	if q.CurrentID == "" || index < 0 {
		if q.CurrentID != "" || len(items) == 0 { // a song that is gone from the library
			s.finish(false)
			return false
		}
		if index = slices.IndexFunc(items, s.items[s.index].same); index < 0 {
			index = min(s.index, len(items)-1)
		}
	}
	if !slices.EqualFunc(s.items, items, Item.same) {
		s.version = s.m.nextVersion()
	}
	s.ma, s.stale, s.dirty = list, false, false
	stopTimer(&s.sync)
	if items[index].same(s.items[s.index]) {
		s.items, s.ids, s.index = items, ids, index
	} else {
		s.songChanged(items, ids, index, q)
	}
	return true
}
