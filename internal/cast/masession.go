package cast

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync/atomic"
	"time"
)

// An maSession plays one person's queue on a hub player: the whole queue is
// put into the hub's, which plays it on its own and is then followed. run owns
// everything; calls to the hub are jobs that run one after the other beside
// it, and hand back what is to be done with their answer.

const (
	hubPageSize     = 500
	hubWindow       = 10
	hubStopTimeout  = 5 * time.Second
	maxShiftedStart = 10.0 // seconds of a new song that are taken from the old one
)

type maJob struct {
	key string // a newer job of the same key replaces a waiting one
	run func(ctx context.Context) func()
}

// expectation is what the last command should lead to. Until then the hub may
// still report what was before.
type expectation struct {
	active bool
	until  time.Time // zero while the command is on its way
	itemID string    // "" any
	state  string    // "" any
	seek   float64   // negative any
	volume time.Time // the hub's volume is ignored until then
}

type maSession struct {
	core
	// ctx is for the jobs; it is cancelled when the session ends.
	ctx    context.Context
	cancel context.CancelFunc
	hub    Hub
	id     string // of the player and its queue
	group  bool

	ids []string  // the hub's ID of each item, "" if it has none
	ma  []HubItem // the hub's queue as last read
	// missing are the songs the hub could not take.
	missing map[int64]bool

	loading bool // the queue is being sent
	loaded  bool // it was sent once
	// stopped: the hub doesn't play or hold the current song; "play" has to start it.
	stopped bool
	stale   bool // the hub's queue is outdated and is sent again before playing
	dirty   bool // edits still have to be sent
	seeked  bool // while loading
	gen     atomic.Int64
	dead    atomic.Bool

	sawActive bool
	lost      bool
	attempts  int
	epoch     int // counts commands; older answers are out of date
	expect    expectation

	jobs    []maJob
	running bool
	results chan func()
	// prev is closed when the session that used the player before is done
	// talking to it, netDone when this one is.
	prev    <-chan struct{}
	netDone chan struct{}

	lastCheck, lastPlayer time.Time
	lastCurrent           string

	poll, retry, sync, linger *time.Timer
}

func (m *Manager) newMASession(userID int64, dev entry, d *hubDevice, req PlayRequest, c *listen) *maSession {
	s := &maSession{hub: d.hub, id: d.player.ID, group: d.player.Group, missing: map[int64]bool{}, stopped: true,
		results: make(chan func(), 1), netDone: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancel(m.ctx)
	s.init(m, userID, dev, req, c)
	s.ids = make([]string, len(s.items))
	s.applyPlayer(d.player)
	m.mu.Lock()
	s.prev = m.hubTail[dev.ID]
	m.mu.Unlock()
	return s
}

func (s *maSession) state(withQueue bool) *State {
	st := s.core.state(withQueue)
	st.Via = viaHub
	return st
}

func (s *maSession) run() {
	defer close(s.done)
	s.reload(s.wantPlay)
	setTimer(&s.poll, s.m.o.Timing.HubPoll)
	for !s.over {
		select {
		case <-s.m.ctx.Done():
			s.finish(false)
		case f := <-s.cmds:
			f()
		case apply := <-s.results:
			s.running = false
			apply()
			s.pump()
		case <-timerC(s.poll):
			s.poll = nil
			s.tick()
		case <-timerC(s.retry):
			s.retry = nil
			s.again()
		case <-timerC(s.sync):
			s.sync = nil
			s.sendEdits()
		case <-timerC(s.linger):
			s.linger = nil
			s.finish(false)
		}
	}
}

// Jobs.

// enqueue adds a command for the hub.
func (s *maSession) enqueue(key string, run func(ctx context.Context) func()) {
	s.epoch++
	s.jobs = slices.DeleteFunc(s.jobs, func(j maJob) bool { return j.key == key })
	s.jobs = append(s.jobs, maJob{key, run})
	s.pump()
}

func (s *maSession) pump() {
	if s.over || s.running || len(s.jobs) == 0 {
		return
	}
	j := s.jobs[0]
	s.jobs = s.jobs[1:]
	s.start(j.run)
}

func (s *maSession) start(run func(ctx context.Context) func()) {
	s.running = true
	s.m.wg.Add(1)
	go func() {
		defer s.m.wg.Done()
		s.waitPrev(s.ctx)
		s.results <- run(s.ctx)
	}()
}

func (s *maSession) waitPrev(ctx context.Context) {
	if s.prev != nil {
		select {
		case <-s.prev:
		case <-ctx.Done():
		}
	}
}

// send queues a single command; want is what it should lead to.
func (s *maSession) send(key string, want expectation, call func(ctx context.Context) error) {
	if key != "volume" {
		want.active, want.volume = true, s.expect.volume
		s.expect = want
	}
	s.enqueue(key, func(ctx context.Context) func() {
		err := call(ctx)
		return func() {
			queue := key != "volume" // only those expect something of the queue
			if queue && s.expect.active && s.expect.until.IsZero() {
				s.expect.until = time.Now().Add(s.m.o.Timing.HubSettle)
			}
			switch {
			case err == nil:
			case errors.Is(err, ErrHubToken):
				s.abort(errLost)
			case errors.Is(err, ErrHubUnreachable):
				s.expect.active = s.expect.active && !queue
				s.lose()
			case key == "song":
				s.m.o.Log.Warn("music assistant cannot play", "player", s.id, "err", err)
				s.abort(errPlayback)
			default:
				s.m.o.Log.Debug("music assistant command", "player", s.id, "command", key, "err", err)
				s.expect.active = s.expect.active && !queue
			}
			s.pollSoon()
		}
	})
}

// Timers.

func (s *maSession) interval() time.Duration {
	if s.status == statusPaused || s.status == statusEnded {
		return s.m.o.Timing.HubSlow
	}
	return s.m.o.Timing.HubPoll
}

// pollSoon brings the next poll forward, after a command.
func (s *maSession) pollSoon() {
	if !s.over && s.status != statusError {
		setTimer(&s.poll, min(s.m.o.Timing.HubPoll, 500*time.Millisecond))
	}
}

func (s *maSession) tick() {
	if s.status == statusError {
		return
	}
	setTimer(&s.poll, s.interval())
	if !s.running && len(s.jobs) == 0 && !s.loading && !s.lost {
		s.follow()
	}
}

// lose notes that the hub doesn't answer; it is asked again after a pause.
func (s *maSession) lose() {
	if s.lost || s.status == statusError {
		return
	}
	s.lost = true
	if s.status != statusEnded {
		s.setStatus(statusConnecting)
	}
	s.wait()
}

func (s *maSession) wait() {
	pauses := s.m.o.Timing.HubReconnect
	if s.attempts >= len(pauses) {
		s.abort(errLost)
		return
	}
	setTimer(&s.retry, pauses[s.attempts])
	s.attempts++
}

func (s *maSession) again() {
	switch {
	case s.running || len(s.jobs) > 0:
		setTimer(&s.retry, s.m.o.Timing.HubPoll)
	case s.loading:
		s.reload(s.wantPlay)
	default:
		s.follow()
	}
}

func (s *maSession) found() {
	if !s.lost {
		return
	}
	s.lost, s.attempts = false, 0
	s.lastCheck, s.lastPlayer = time.Time{}, time.Time{}
	stopTimer(&s.retry)
	if s.dirty {
		s.scheduleEdits()
	}
}

// abort ends playback with an error that stays visible for a while.
func (s *maSession) abort(code string) {
	if s.status == statusError {
		return
	}
	s.report(true)
	s.errCode = code
	s.setStatus(statusError)
	s.jobs, s.loading = nil, false
	s.gen.Add(1)
	stopTimer(&s.poll)
	stopTimer(&s.retry)
	stopTimer(&s.sync)
	setTimer(&s.linger, s.m.o.Timing.Linger)
}

// finish records the play and, with stopPlayer, stops the player. The hub is
// told beside the session; netDone is closed once that is done.
func (s *maSession) finish(stopPlayer bool) {
	if s.over {
		return
	}
	s.report(true)
	stop := stopPlayer && s.status != statusError
	s.over = true
	s.dead.Store(true)
	s.cancel()
	s.busy.Store(false)
	s.jobs = nil
	stopTimer(&s.poll)
	stopTimer(&s.retry)
	stopTimer(&s.sync)
	stopTimer(&s.linger)
	running := s.running
	s.m.mu.Lock()
	s.m.hubTail[s.dev.ID] = s.netDone
	s.m.mu.Unlock()
	s.m.wg.Add(1)
	go func() {
		defer s.m.wg.Done()
		defer close(s.netDone)
		if running {
			<-s.results
		}
		s.waitPrev(s.m.ctx)
		if stop {
			ctx, cancel := context.WithTimeout(context.Background(), hubStopTimeout)
			defer cancel()
			if err := s.hub.Stop(ctx, s.id); err != nil {
				s.m.o.Log.Debug("music assistant stop", "player", s.id, "err", err)
			}
		}
	}()
	s.m.remove(s.userID, s.dev.ID, s)
}

func (s *maSession) end(stopPlayer bool, next PlayRequest) *listen {
	var c *listen
	s.do(func() {
		c = s.carry(next)
		s.finish(stopPlayer)
	})
	<-s.done
	return c
}

func (s *maSession) stop(keep bool) *Last {
	l := s.last(keep)
	s.finish(true)
	return l
}

// takenOver: somebody else uses the player now; leave it.
func (s *maSession) takenOver() {
	s.m.o.Log.Info("music assistant player taken over", "player", s.id)
	s.finish(false)
}

func (s *maSession) ended() {
	s.setStatus(statusEnded)
	s.wantPlay, s.stopped = false, true
	setTimer(&s.linger, s.m.o.Timing.Linger)
}

// Changes by the person.

func (s *maSession) replace(req PlayRequest) {
	if !s.continues(req) {
		s.report(true)
		s.items = req.Items
		s.changeSong(req.Index)
	} else {
		s.account()
		s.items, s.index = req.Items, req.Index
		if s.status == statusEnded { // that play is recorded already
			s.listen = s.newListen()
		}
	}
	s.ids = make([]string, len(s.items))
	s.handOver(req)
	s.context = req.Context
	s.version = s.m.nextVersion()
	s.wantPlay = req.Play
	s.setStatus(statusBuffering)
	s.seekTo(req.Position)
	s.reload(s.wantPlay)
}

func (s *maSession) replaceQueue(items []Item, index int) {
	cur := s.items[s.index]
	s.version = s.m.nextVersion()
	ids := make([]string, len(items))
	at := -1
	used := make([]bool, len(s.items))
	for i := range items {
		for j := range s.items {
			if !used[j] && items[i].same(s.items[j]) {
				used[j], ids[i] = true, s.ids[j]
				break
			}
		}
		if at < 0 && items[i].same(cur) {
			at, ids[i] = i, s.ids[s.index]
		}
	}
	if at >= 0 {
		s.items, s.ids, s.index = items, ids, at
		switch {
		case s.status == statusError:
		case s.status == statusEnded:
			s.stale = true
			setTimer(&s.linger, s.m.o.Timing.Linger)
		case s.loading:
			s.dirty = true
		case s.stopped:
			s.stale = true
		default:
			s.dirty = true
			s.scheduleEdits()
		}
		return
	}
	s.report(true)
	s.items, s.ids = items, make([]string, len(items))
	s.changeSong(index)
	if s.status == statusError {
		return
	}
	s.setStatus(statusBuffering)
	s.reload(s.wantPlay)
}

func (s *maSession) command(action string, value float64) error {
	if err := s.checkCommand(action, value); err != nil {
		return err
	}
	if s.status == statusError {
		return nil
	}
	switch action {
	case "volume":
		s.setVolume(value)
	case "play":
		s.play()
	case "pause":
		s.pause()
	case "next":
		s.report(true)
		if i := s.skipMissing(s.index+1, 1); i >= 0 {
			s.goTo(i)
		} else {
			s.rewind()
		}
	case "previous":
		if i := s.skipMissing(s.index-1, -1); s.position() > restartGap || i < 0 {
			s.seek(0)
		} else {
			s.report(true)
			s.goTo(i)
		}
	case "jump":
		s.report(true)
		s.goTo(int(value))
	case "seek":
		s.seek(value)
	}
	return nil
}

// skipMissing returns the first song from i on that the hub has, or -1.
func (s *maSession) skipMissing(i, step int) int {
	for ; i >= 0 && i < len(s.items); i += step {
		if !s.missing[s.items[i].Track.ID] {
			return i
		}
	}
	return -1
}

func (s *maSession) setVolume(v float64) {
	if s.volumeFixed {
		return
	}
	unmute := s.muted && v > 0
	s.volume = v
	if unmute {
		s.muted = false
	}
	s.expect.volume = time.Now().Add(s.m.o.Timing.HubSettle)
	level, group := int(math.Round(v*100)), s.group
	s.send("volume", expectation{}, func(ctx context.Context) error {
		return s.hub.SetVolume(ctx, s.id, level, group, unmute)
	})
}

func (s *maSession) play() {
	s.wantPlay = true
	switch {
	case s.loading: // applied when the queue is there
	case s.status == statusEnded:
		s.playItem(s.index, 0)
	case s.stopped || s.stale:
		s.playItem(s.index, s.position())
	default:
		s.setStatus(statusPlaying)
		s.send("state", expectation{itemID: s.ids[s.index], state: statusPlaying, seek: -1}, func(ctx context.Context) error { return s.hub.Play(ctx, s.id) })
	}
}

func (s *maSession) pause() {
	s.wantPlay = false
	if s.loading || s.stopped || s.status == statusEnded {
		return
	}
	s.setStatus(statusPaused)
	s.send("state", expectation{itemID: s.ids[s.index], state: statusPaused, seek: -1}, func(ctx context.Context) error { return s.hub.Pause(ctx, s.id) })
}

// rewind shows the current song from its start, paused ("next" on the last one).
func (s *maSession) rewind() {
	s.changeSong(s.index)
	s.wantPlay = false
	if s.loading {
		s.reload(false)
		return
	}
	stopTimer(&s.linger)
	s.stopped = true
	s.setStatus(statusPaused)
	s.send("state", expectation{seek: -1}, func(ctx context.Context) error { return s.hub.Stop(ctx, s.id) })
}

func (s *maSession) goTo(index int) {
	s.changeSong(index)
	s.wantPlay = true
	s.playItem(index, 0)
}

// playItem starts the current song at a position.
func (s *maSession) playItem(index int, at float64) {
	stopTimer(&s.linger)
	s.setStatus(statusBuffering)
	s.seekTo(at)
	itemID := s.ids[index]
	if s.loading || s.stale || itemID == "" {
		s.reload(true)
		return
	}
	s.stopped = false
	seek := int(s.pos)
	s.send("song", expectation{itemID: itemID, state: statusPlaying, seek: float64(seek)}, func(context.Context) error {
		return s.playIndex(itemID, seek)
	})
}

// playIndex is not cancelled when the session ends: the hub may start anyway,
// so the stop has to come after its answer.
func (s *maSession) playIndex(itemID string, seek int) error {
	if s.dead.Load() {
		return nil
	}
	return s.hub.PlayIndex(s.m.ctx, s.id, itemID, seek)
}

func (s *maSession) seek(to float64) {
	s.account()
	if s.status == statusEnded {
		s.setStatus(statusPaused)
		s.stopped = true
		stopTimer(&s.linger)
	}
	s.seekTo(to)
	switch {
	case s.loading:
		s.seeked = true
	case s.stopped:
	default:
		pos := int(s.pos)
		s.send("seek", expectation{itemID: s.ids[s.index], seek: float64(pos)}, func(ctx context.Context) error { return s.hub.Seek(ctx, s.id, pos) })
	}
}

// Following the hub.

func (s *maSession) applyPlayer(p HubPlayer) {
	s.volumeFixed = p.VolumeFixed
	if time.Now().Before(s.expect.volume) {
		return
	}
	if p.Volume >= 0 {
		s.volume = math.Min(p.Volume, 1)
	}
	s.muted = p.Muted
}

// matches says whether the hub has done what the last command asked for.
func (s *maSession) matches(q *HubQueue) bool {
	e := s.expect
	if e.itemID != "" && q.CurrentID != e.itemID {
		return false
	}
	if e.state != "" && q.State != e.state && (e.state != statusPlaying || q.State != statusBuffering) {
		return false
	}
	since := 0.0
	if !e.until.IsZero() {
		since = (s.m.o.Timing.HubSettle - time.Until(e.until)).Seconds()
	}
	return e.seek < 0 || q.State == statusBuffering || (q.Elapsed >= e.seek-2 && q.Elapsed <= e.seek+since+3)
}

// apply takes over what the hub says about its queue.
func (s *maSession) apply(q *HubQueue) {
	active := q.State == statusPlaying || q.State == statusPaused || q.State == statusBuffering
	if i := slices.Index(s.ids, q.CurrentID); q.CurrentID != "" && i >= 0 && i != s.index && (active || (q.Ended && !s.stopped)) {
		s.songChanged(s.items, s.ids, i, q)
	}
	if !active {
		switch {
		case s.stopped:
			if s.status == statusConnecting {
				s.setStatus(statusPaused)
			}
		case q.Ended || (s.index == len(s.items)-1 && s.nearEnd(q)):
			s.seekTo(s.duration())
			s.report(false)
			s.ended()
		default: // stopped in the hub
			s.setStatus(statusPaused)
			s.wantPlay, s.stopped = false, true
		}
		return
	}
	if s.status == statusEnded { // started again in the hub
		s.listen = s.newListen()
		stopTimer(&s.linger)
	}
	s.stopped = false
	switch q.State {
	case statusPlaying:
		s.wantPlay = true
		s.setStatus(statusPlaying)
		s.seekTo(q.Elapsed)
	case statusPaused:
		s.wantPlay = false
		s.setStatus(statusPaused)
		s.seekTo(q.Elapsed)
	default:
		s.setStatus(statusBuffering)
		if q.Elapsed > 0 {
			s.seekTo(q.Elapsed)
		}
	}
}

func (s *maSession) nearEnd(q *HubQueue) bool {
	d := s.duration()
	slack := min(max(5, (s.m.o.Timing.HubPoll+time.Second).Seconds()), d/2)
	return d > 0 && (s.position() >= d-slack || q.Elapsed >= d-slack)
}

// songChanged moves on to another song that the hub started by itself: the
// old one is recorded, and what the new one already played counts for it.
func (s *maSession) songChanged(items []Item, ids []string, index int, q *HubQueue) {
	s.account()
	var shift time.Duration
	if s.status == statusPlaying && q.State == statusPlaying && q.Elapsed > 0 && q.Elapsed <= maxShiftedStart {
		shift = min(time.Duration(q.Elapsed*float64(time.Second)), s.listened)
		s.listened -= shift
	}
	d := s.duration()
	slack := (s.m.o.Timing.HubPoll + time.Second).Seconds()
	ran := d > 0 && (s.position() >= min(d*0.9, max(d-slack, d/2)) || s.listened.Seconds() >= d*0.9)
	s.report(!ran)
	s.items, s.ids = items, ids
	s.changeSong(index)
	s.listened = shift
	s.startedAt = s.m.o.Now().Add(-shift).UTC().Format(startStamp)
	if s.status == statusPlaying {
		s.mark = s.posAt
	}
	stopTimer(&s.linger)
}
