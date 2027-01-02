package cast

import (
	"context"
	"math"
	"sync/atomic"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// player is a session of one person on one device: a Chromecast (session) or a
// player of a hub (maSession). run owns it; the others get in through do,
// and call everything below from there unless noted.
type player interface {
	run()
	do(f func())
	replace(req PlayRequest)
	replaceQueue(items []Item, index int)
	command(action string, value float64) error
	stop(keep bool) *Last
	state(withQueue bool) *State
	alive() bool
	queueVersion() int64
	// From outside the session's goroutine.
	end(stopDevice bool, next PlayRequest) *listen
	deviceID() string
	doneCh() <-chan struct{}
	isBusy() bool
}

// listen is the listening of one song, from its start on.
type listen struct {
	listened  time.Duration
	startedAt string // RFC 3339, as it is recorded and shown
}

// startStamp is a start time as a browser writes it (toISOString).
const startStamp = "2006-01-02T15:04:05.000Z07:00"

// core is what both kinds of session keep: the queue, the current song and
// the listening of it.
type core struct {
	m      *Manager
	userID int64
	dev    entry
	cmds   chan func()
	done   chan struct{}
	busy   atomic.Bool // occupies the device
	over   bool

	items   []Item
	index   int
	version int64
	context string

	status   string
	errCode  string
	pos      float64 // seconds in the track at posAt
	posAt    time.Time
	wantPlay bool
	volume   float64
	muted    bool
	// volumeFixed: the device only controls its volume itself.
	volumeFixed bool

	listen
	mark time.Time // listening counts since then; zero while not playing
}

func (s *core) init(m *Manager, userID int64, dev entry, req PlayRequest, c *listen) {
	s.m, s.userID, s.dev = m, userID, dev
	s.cmds, s.done, s.volume = make(chan func()), make(chan struct{}), 1
	s.items, s.index, s.context = req.Items, req.Index, req.Context
	s.version = m.nextVersion()
	s.wantPlay = req.Play
	s.listen = s.newListen()
	if c != nil {
		s.listen = *c
	}
	s.handOver(req)
	s.pos, s.posAt = s.clamp(req.Position), m.o.Now()
	s.status = statusConnecting
	s.busy.Store(true)
}

// do runs f in the session's goroutine; it does nothing once that has ended.
func (s *core) do(f func()) {
	ran := make(chan struct{})
	select {
	case s.cmds <- func() { defer close(ran); f() }:
		<-ran
	case <-s.done:
	}
}

func (s *core) deviceID() string        { return s.dev.ID }
func (s *core) doneCh() <-chan struct{} { return s.done }
func (s *core) isBusy() bool            { return s.busy.Load() }
func (s *core) queueVersion() int64     { return s.version }
func (s *core) alive() bool             { return !s.over && s.status != statusError }

func (s *core) newListen() listen { return listen{startedAt: s.m.o.Now().UTC().Format(startStamp)} }

// handOver continues the client's play of the current song, if it sent one.
// The server's own listening of the same play is part of the client's total.
func (s *core) handOver(req PlayRequest) {
	s.account()
	if req.StartedAt != "" {
		s.startedAt = req.StartedAt
	}
	s.listened = max(s.listened, req.Listened)
}

// continues says whether a request goes on with the current play.
func (s *core) continues(req PlayRequest) bool {
	return s.items[s.index].same(req.Items[req.Index]) && (req.StartedAt == "" || req.StartedAt == s.startedAt)
}

// carry takes the current play out of a session that ends, when next goes on
// with it.
func (s *core) carry(next PlayRequest) *listen {
	if next.Index >= len(next.Items) || !s.continues(next) || s.status == statusEnded {
		return nil
	}
	s.account()
	p := s.listen
	s.listened = 0
	return &p
}

// last is where a session is when it is stopped on request.
func (s *core) last(keep bool) *Last {
	s.account()
	l := &Last{
		TrackID: s.items[s.index].Track.ID, Index: s.index, Position: s.position(),
		StartedAt: s.startedAt, ListenedMS: s.listened.Milliseconds(),
		Playing: s.status == statusPlaying || (s.wantPlay && (s.status == statusBuffering || s.status == statusConnecting)),
	}
	if keep {
		s.listened = 0
	}
	return l
}

func (s *core) duration() float64 { return float64(s.items[s.index].Track.DurationMS) / 1000 }

func (s *core) clamp(p float64) float64 {
	if math.IsNaN(p) || p < 0 {
		return 0
	}
	if d := s.duration(); d > 0 && p > d {
		return d
	}
	return p
}

func (s *core) position() float64 {
	if s.status == statusPlaying {
		return s.clamp(s.pos + s.m.o.Now().Sub(s.posAt).Seconds())
	}
	return s.pos
}

// account adds the time listened since the last call.
func (s *core) account() {
	if s.status == statusPlaying && !s.mark.IsZero() {
		now := s.m.o.Now()
		s.listened += now.Sub(s.mark)
		s.mark = now
	}
}

func (s *core) listenedNow() time.Duration {
	if s.status == statusPlaying && !s.mark.IsZero() {
		return s.listened + s.m.o.Now().Sub(s.mark)
	}
	return s.listened
}

func (s *core) setStatus(status string) {
	s.account()
	s.pos, s.posAt = s.position(), s.m.o.Now()
	s.status = status
	s.mark = time.Time{}
	if status == statusPlaying {
		s.mark = s.posAt
	}
	s.busy.Store(status != statusEnded && status != statusError)
}

func (s *core) seekTo(p float64) { s.pos, s.posAt = s.clamp(p), s.m.o.Now() }

// report records the current song's play once. movedOn means the listener left
// it before it ended, which counts as a skip.
func (s *core) report(movedOn bool) {
	s.account()
	played := s.listened
	s.listened = 0
	if played < minPlayed || s.m.o.Record == nil {
		return
	}
	t := s.items[s.index].Track
	ms := int(played.Milliseconds())
	startedAt, err := time.Parse(time.RFC3339Nano, s.startedAt)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.ctx), 5*time.Second)
	defer cancel()
	err = s.m.o.Record(ctx, s.userID, library.Play{
		TrackID: t.ID, StartedAt: startedAt, PlayedMS: ms, DurationMS: t.DurationMS,
		Skipped: movedOn && float64(ms) < float64(t.DurationMS)*0.9, Context: s.context,
	})
	if err != nil {
		s.m.o.Log.Warn("record cast play", "err", err)
	}
}

// changeSong makes another queue entry the current one.
func (s *core) changeSong(index int) {
	s.index = index
	s.listen = s.newListen()
	s.mark = time.Time{}
	s.pos, s.posAt = 0, s.m.o.Now()
}

func (s *core) checkCommand(action string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return ErrBadCommand
	}
	switch action {
	case "volume":
		if value < 0 || value > 1 {
			return ErrBadCommand
		}
	case "jump":
		if value != math.Trunc(value) || value < 0 || value >= float64(len(s.items)) {
			return ErrBadCommand
		}
	case "play", "pause", "next", "previous", "seek":
	default:
		return ErrBadCommand
	}
	return nil
}

func (s *core) state(withQueue bool) *State {
	now := s.m.o.Now()
	st := &State{
		DeviceID: s.dev.ID, DeviceName: s.dev.Name, Status: s.status, Error: s.errCode, Index: s.index,
		Position: s.position(), Duration: s.duration(), Volume: s.volume, Muted: s.muted, VolumeFixed: s.volumeFixed,
		QueueVersion: s.version, Context: s.context, UpdatedAt: now.UTC().Format(time.RFC3339Nano),
		StartedAt: s.startedAt, ListenedMS: s.listenedNow().Milliseconds(),
	}
	if withQueue {
		st.Items = append([]Item(nil), s.items...)
	}
	return st
}
