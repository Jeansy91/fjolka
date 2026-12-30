package cast

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"sync/atomic"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// A session plays one person's queue on one device. Everything below is owned
// by the goroutine of run; others get in through do. Nothing in it blocks on
// the network.

const (
	statusConnecting = "connecting"
	statusPlaying    = "playing"
	statusPaused     = "paused"
	statusBuffering  = "buffering"
	statusEnded      = "ended"
	statusError      = "error"
)

// Error codes of a failed session.
const (
	errConnect  = "connect_failed"
	errLaunch   = "launch_failed"
	errPlayback = "playback_failed"
	errLost     = "connection_lost"
)

type phase int

const (
	phaseIdle      phase = iota // no connection, or one that is being made
	phaseLaunching              // waiting for the app to start
	phaseRejoining              // connected again, looking for our app
	phaseJoined
)

const (
	// A play shorter than this isn't recorded, as in the web app.
	minPlayed  = time.Second
	maxFailed  = 3
	restartGap = 3.0 // "previous" restarts the song after this many seconds
)

type dialResult struct {
	c   net.Conn
	err error
}

// listen is the listening of one song, from its start on.
type listen struct {
	listened  time.Duration
	startedAt string // RFC 3339, as it is recorded and shown
}

// startStamp is a start time as a browser writes it (toISOString).
const startStamp = "2006-01-02T15:04:05.000Z07:00"

func (s *session) newListen() listen { return listen{startedAt: s.m.o.Now().UTC().Format(startStamp)} }

// handOver continues the client's play of the current song, if it sent one.
// The server's own listening of the same play is part of the client's total.
func (s *session) handOver(req PlayRequest) {
	s.account()
	if req.StartedAt != "" {
		s.startedAt = req.StartedAt
	}
	s.listened = max(s.listened, req.Listened)
}

type session struct {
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
	quality string
	base    string

	status   string
	errCode  string
	pos      float64 // seconds in the track at posAt
	posAt    time.Time
	wantPlay bool
	volume   float64
	muted    bool
	setVol   bool // the volume was set before there was a connection
	// volumeFixed: the device only controls its volume itself.
	volumeFixed bool

	listen
	mark     time.Time // listening counts since then; zero while not playing
	forced   bool      // the current song is retried as MP3
	failures int       // failed songs in a row

	conn        *conn
	dialing     chan dialResult
	cancelDial  context.CancelFunc
	phase       phase
	appID       string
	sessionID   string
	transportID string
	reqID       int
	attempts    int

	cmdReq     int    // the last PLAY, PAUSE or SEEK
	loadReq    int    // waiting for the answer to this LOAD
	resyncReq  int    // waiting for the media status after a reconnect
	loadURL    string // of the last LOAD
	autoplay   bool   // of the last LOAD
	mediaID    int    // the media session of the current song
	maxMedia   int
	transcoded bool
	offset     float64

	timeout *time.Timer // launching, loading
	linger  *time.Timer
	retry   *time.Timer
}

func (m *Manager) newSession(userID int64, dev entry, req PlayRequest, c *listen) *session {
	s := &session{m: m, userID: userID, dev: dev, cmds: make(chan func()), done: make(chan struct{}), volume: 1}
	s.items, s.index, s.context, s.quality, s.base = req.Items, req.Index, req.Context, req.Quality, req.Base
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
	return s
}

// do runs f in the session's goroutine; it does nothing once that has ended.
func (s *session) do(f func()) {
	ran := make(chan struct{})
	select {
	case s.cmds <- func() { defer close(ran); f() }:
		<-ran
	case <-s.done:
	}
}

// end stops the session and waits for it. stopApp also stops the receiver app.
// It returns the play when next continues it.
func (s *session) end(stopApp bool, next PlayRequest) *listen {
	var c *listen
	s.do(func() {
		if next.Index < len(next.Items) && s.continues(next) && s.status != statusEnded {
			s.account()
			p := s.listen
			c = &p
			s.listened = 0
		}
		s.finish(stopApp)
	})
	<-s.done
	return c
}

// continues says whether a request goes on with the current play.
func (s *session) continues(req PlayRequest) bool {
	return s.items[s.index].same(req.Items[req.Index]) && (req.StartedAt == "" || req.StartedAt == s.startedAt)
}

// stop ends the session on request. keep means the client goes on with the
// current play, so it isn't recorded here.
func (s *session) stop(keep bool) *Last {
	s.account()
	l := &Last{
		TrackID: s.items[s.index].Track.ID, Index: s.index, Position: s.position(),
		StartedAt: s.startedAt, ListenedMS: s.listened.Milliseconds(),
		Playing: s.status == statusPlaying || (s.wantPlay && (s.status == statusBuffering || s.status == statusConnecting)),
	}
	if keep {
		s.listened = 0
	}
	s.finish(true)
	return l
}

func (s *session) alive() bool { return !s.over && s.status != statusError }

func timerC(t *time.Timer) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C
}

func stopTimer(t **time.Timer) {
	if *t != nil {
		(*t).Stop()
		*t = nil
	}
}

func setTimer(t **time.Timer, d time.Duration) {
	stopTimer(t)
	*t = time.NewTimer(d)
}

func (s *session) run() {
	defer close(s.done)
	poll := time.NewTicker(s.m.o.Timing.Poll)
	defer poll.Stop()
	s.dial()
	for !s.over {
		var in <-chan message
		if s.conn != nil {
			in = s.conn.in
		}
		select {
		case <-s.m.ctx.Done():
			s.finish(false)
		case f := <-s.cmds:
			f()
		case r := <-s.dialing:
			s.dialed(r)
		case msg, ok := <-in:
			if !ok {
				s.dropped()
			} else {
				s.receive(msg)
			}
		case <-timerC(s.timeout):
			s.timeout = nil
			s.timedOut()
		case <-timerC(s.linger):
			s.linger = nil
			s.finish(s.status == statusEnded)
		case <-timerC(s.retry):
			s.retry = nil
			s.dial()
		case <-poll.C:
			if s.phase == phaseJoined && s.mediaID != 0 && (s.status == statusPlaying || s.status == statusBuffering) {
				s.sendMedia(map[string]any{"type": "GET_STATUS", "mediaSessionId": s.mediaID})
			}
		}
	}
}

// Connection.

func (s *session) dial() {
	ctx, cancel := context.WithTimeout(s.m.ctx, s.m.o.Timing.Dial)
	ch := make(chan dialResult, 1)
	s.dialing, s.cancelDial = ch, cancel
	s.m.wg.Add(1)
	go func() {
		defer s.m.wg.Done()
		c, err := s.m.dialDevice(ctx, s.dev)
		ch <- dialResult{c, err}
	}()
}

func (s *session) dialed(r dialResult) {
	s.dialing = nil
	s.cancelDial()
	if r.err != nil {
		s.m.o.Log.Debug("cast connect failed", "device", s.dev.ID, "err", r.err)
		if s.sessionID != "" {
			s.reconnect()
		} else {
			s.abort(errConnect)
		}
		return
	}
	s.conn = newConn(r.c, s.m.o.Timing.Ping, s.m.o.Timing.Dead, &s.m.wg)
	s.connect(receiverID)
	if s.sessionID != "" {
		s.phase = phaseRejoining
		s.sendReceiver(map[string]any{"type": "GET_STATUS"})
	} else {
		s.appID = DefaultAppID
		if f := s.m.o.AppID; f != nil {
			ctx, cancel := context.WithTimeout(s.m.ctx, 5*time.Second)
			defer cancel()
			if id, err := f(ctx); err != nil {
				s.m.o.Log.Warn("read cast receiver ID", "err", err)
			} else if id != "" {
				s.appID = id
			}
		}
		s.launch()
	}
	setTimer(&s.timeout, s.m.o.Timing.Launch)
}

func (s *session) launch() {
	s.phase = phaseLaunching
	s.sendReceiver(map[string]any{"type": "LAUNCH", "appId": s.appID})
}

// launchFailed falls back to the default receiver if an own one did not start.
func (s *session) launchFailed() {
	if s.appID != DefaultAppID {
		s.m.o.Log.Warn("own cast receiver did not start, using the default", "appId", s.appID)
		s.appID = DefaultAppID
		s.launch()
		setTimer(&s.timeout, s.m.o.Timing.Launch)
		return
	}
	s.abort(errLaunch)
}

func (s *session) dropped() {
	s.conn = nil
	stopTimer(&s.timeout)
	s.phase = phaseIdle
	switch {
	case s.status == statusError:
	case s.sessionID == "":
		s.abort(errConnect)
	default:
		s.loadReq, s.resyncReq = 0, 0
		if s.status != statusEnded {
			s.setStatus(statusConnecting)
		}
		s.reconnect()
	}
}

func (s *session) reconnect() {
	if s.attempts >= len(s.m.o.Timing.Reconnect) {
		s.abort(errLost)
		return
	}
	setTimer(&s.retry, s.m.o.Timing.Reconnect[s.attempts])
	s.attempts++
}

func (s *session) closeConn() {
	if s.conn != nil {
		s.conn.close()
		s.conn = nil
	}
	s.phase = phaseIdle
}

func (s *session) timedOut() {
	switch {
	case s.phase == phaseLaunching:
		s.launchFailed()
	case s.phase == phaseRejoining:
		s.closeConn()
		s.reconnect()
	case s.loadReq != 0:
		s.loadReq = 0
		s.failed()
	case s.resyncReq != 0:
		s.resyncReq = 0
		s.load()
	}
}

// abort ends playback with an error that stays visible for a while.
func (s *session) abort(code string) {
	s.report(true)
	s.errCode = code
	s.setStatus(statusError)
	s.stopApp()
	s.closeConn()
	stopTimer(&s.timeout)
	stopTimer(&s.retry)
	setTimer(&s.linger, s.m.o.Timing.Linger)
}

// finish records the play and leaves the device.
func (s *session) finish(stopApp bool) {
	if s.over {
		return
	}
	s.report(true)
	if stopApp {
		s.stopApp()
	}
	if s.conn != nil {
		if s.transportID != "" {
			s.conn.send(s.transportID, nsConnection, map[string]any{"type": "CLOSE"})
		}
		s.conn.send(receiverID, nsConnection, map[string]any{"type": "CLOSE"})
	}
	s.closeConn()
	if s.dialing != nil {
		s.cancelDial()
		if r := <-s.dialing; r.err == nil {
			_ = r.c.Close()
		}
		s.dialing = nil
	}
	stopTimer(&s.timeout)
	stopTimer(&s.linger)
	stopTimer(&s.retry)
	s.over = true
	s.busy.Store(false)
	s.m.remove(s)
}

// Sending.

func (s *session) nextReq() int {
	s.reqID++
	return s.reqID
}

func (s *session) connect(dest string) {
	s.conn.send(dest, nsConnection, map[string]any{"type": "CONNECT", "origin": map[string]any{}, "userAgent": "Fjolka"})
}

func (s *session) sendReceiver(p map[string]any) {
	if s.conn != nil {
		p["requestId"] = s.nextReq()
		s.conn.send(receiverID, nsReceiver, p)
	}
}

// sendMedia sends to the app and returns the request's ID.
func (s *session) sendMedia(p map[string]any) int {
	id := s.nextReq()
	if s.conn != nil && s.transportID != "" {
		p["requestId"] = id
		s.conn.send(s.transportID, nsMedia, p)
	}
	return id
}

func (s *session) stopApp() {
	if s.sessionID != "" {
		s.sendReceiver(map[string]any{"type": "STOP", "sessionId": s.sessionID})
	}
}

// control sends PLAY, PAUSE or SEEK for the current media session.
func (s *session) control(p map[string]any) {
	p["mediaSessionId"] = s.mediaID
	s.cmdReq = s.sendMedia(p)
}

// Receiving.

type application struct {
	AppID       string `json:"appId"`
	SessionID   string `json:"sessionId"`
	TransportID string `json:"transportId"`
	IdleScreen  bool   `json:"isIdleScreen"`
}

type mediaStatus struct {
	MediaSessionID int        `json:"mediaSessionId"`
	PlayerState    string     `json:"playerState"`
	IdleReason     string     `json:"idleReason"`
	CurrentTime    float64    `json:"currentTime"`
	Media          *mediaInfo `json:"media"`
}

type incoming struct {
	Type      string          `json:"type"`
	RequestID int             `json:"requestId"`
	Status    json.RawMessage `json:"status"`
}

func (s *session) receive(msg message) {
	var in incoming
	if json.Unmarshal([]byte(msg.Payload), &in) != nil {
		return
	}
	switch msg.Namespace {
	case nsConnection:
		if in.Type == "CLOSE" && s.phase == phaseJoined && msg.Source == s.transportID {
			s.sendReceiver(map[string]any{"type": "GET_STATUS"}) // why did the app close?
		}
	case nsReceiver:
		switch in.Type {
		case "RECEIVER_STATUS":
			s.receiverStatus(in)
		case "LAUNCH_ERROR":
			if s.phase == phaseLaunching {
				s.launchFailed()
			}
		}
	case nsMedia:
		if s.phase != phaseJoined || msg.Source != s.transportID {
			return
		}
		switch in.Type {
		case "MEDIA_STATUS":
			var st []mediaStatus
			if json.Unmarshal(in.Status, &st) == nil {
				s.mediaStatus(in.RequestID, st)
			}
		case "LOAD_FAILED", "ERROR", "INVALID_REQUEST":
			if s.loadReq != 0 && in.RequestID == s.loadReq {
				s.loadReq = 0
				stopTimer(&s.timeout)
				s.failed()
			}
		}
	}
}

func (s *session) receiverStatus(in incoming) {
	var st struct {
		Applications []application `json:"applications"`
		Volume       *struct {
			Level *float64 `json:"level"`
			Muted *bool    `json:"muted"`
			// "attenuation", "master" or "fixed".
			ControlType string `json:"controlType"`
		} `json:"volume"`
	}
	if json.Unmarshal(in.Status, &st) != nil {
		return
	}
	if v := st.Volume; v != nil {
		s.volumeFixed = v.ControlType == "fixed"
		if s.volumeFixed {
			s.setVol = false // nothing to send; the device's own level counts
		}
		if !s.setVol {
			if v.Level != nil {
				s.volume = math.Max(0, math.Min(1, *v.Level))
			}
			if v.Muted != nil {
				s.muted = *v.Muted
			}
		}
	}
	var ours, other *application
	for i, a := range st.Applications {
		switch {
		case s.phase == phaseLaunching && a.AppID == s.appID && a.TransportID != "":
			ours = &st.Applications[i]
		case s.phase != phaseLaunching && a.SessionID == s.sessionID:
			ours = &st.Applications[i]
		case !a.IdleScreen:
			other = &st.Applications[i]
		}
	}
	switch s.phase {
	case phaseLaunching:
		if ours != nil {
			s.join(ours, false)
		}
	case phaseRejoining, phaseJoined:
		switch {
		case ours != nil:
			if s.phase == phaseRejoining {
				s.join(ours, true)
			}
		default:
			// Another app took the device over (leave it alone), or ours was stopped.
			if other != nil {
				s.m.o.Log.Info("cast device taken over", "device", s.dev.ID)
			}
			s.sessionID, s.transportID = "", ""
			s.finish(false)
		}
	}
}

func (s *session) join(a *application, resync bool) {
	stopTimer(&s.timeout)
	s.sessionID, s.transportID = a.SessionID, a.TransportID
	s.phase = phaseJoined
	s.attempts = 0
	s.connect(s.transportID)
	if s.setVol {
		s.setVol = false
		s.sendVolume()
	}
	switch {
	case s.status == statusEnded:
	case resync:
		s.resyncReq = s.sendMedia(map[string]any{"type": "GET_STATUS"})
		setTimer(&s.timeout, s.m.o.Timing.Load)
	default:
		s.maxMedia = 0
		s.load()
	}
}

func (s *session) mediaStatus(reqID int, list []mediaStatus) {
	find := func(ok func(mediaStatus) bool) *mediaStatus {
		for i := range list {
			if ok(list[i]) {
				return &list[i]
			}
		}
		return nil
	}
	current := find(func(e mediaStatus) bool { return s.mediaID != 0 && e.MediaSessionID == s.mediaID })
	foreign := find(func(e mediaStatus) bool {
		return e.MediaSessionID > s.maxMedia && e.PlayerState != "IDLE" && e.Media != nil && e.Media.ContentID != s.loadURL
	})
	switch {
	case s.resyncReq != 0:
		if reqID != s.resyncReq && current == nil {
			return
		}
		s.resyncReq = 0
		stopTimer(&s.timeout)
		switch {
		case current != nil:
			s.apply(*current)
		case foreign != nil:
			s.takenOver()
		case s.pos > 0 && s.pos >= s.duration()-5:
			s.finished()
		default:
			s.load()
		}
	case s.loadReq != 0:
		e := find(func(e mediaStatus) bool {
			if e.MediaSessionID <= s.maxMedia || e.IdleReason == "INTERRUPTED" || e.IdleReason == "CANCELLED" {
				return false
			}
			// The answer to our LOAD carries its request ID; a failure may be broadcast without one.
			return reqID == s.loadReq || (reqID == 0 && e.IdleReason == "ERROR")
		})
		if e == nil {
			return
		}
		s.loadReq = 0
		stopTimer(&s.timeout)
		s.mediaID, s.maxMedia = e.MediaSessionID, e.MediaSessionID
		switch {
		case e.PlayerState == "IDLE" && e.IdleReason == "":
			// still loading
		case e.PlayerState != "IDLE" && !s.wantPlay:
			if e.PlayerState != "PAUSED" {
				s.control(map[string]any{"type": "PAUSE"})
			}
			s.setStatus(statusPaused)
		case e.PlayerState == "PAUSED" && !s.autoplay:
			s.control(map[string]any{"type": "PLAY"})
			s.setStatus(statusBuffering)
		default:
			s.apply(*e)
		}
	case current != nil:
		// An answer to something sent before our last command is out of date.
		if reqID == 0 || reqID >= s.cmdReq || current.PlayerState == "IDLE" {
			s.apply(*current)
		}
	case foreign != nil:
		s.takenOver()
	}
}

// takenOver: somebody else plays in our app now; leave it running.
func (s *session) takenOver() {
	s.m.o.Log.Info("cast device taken over", "device", s.dev.ID)
	s.sessionID = ""
	s.finish(false)
}

// apply takes over the state of the current media session.
func (s *session) apply(e mediaStatus) {
	at := s.offset + e.CurrentTime
	switch e.PlayerState {
	case "PLAYING":
		s.failures = 0
		s.wantPlay = true
		s.setStatus(statusPlaying)
		s.seekTo(at)
	case "PAUSED":
		s.wantPlay = false
		s.setStatus(statusPaused)
		s.seekTo(at)
	case "BUFFERING", "LOADING":
		s.setStatus(statusBuffering)
		if e.CurrentTime > 0 {
			s.seekTo(at)
		}
	case "IDLE":
		switch e.IdleReason {
		case "FINISHED":
			s.mediaID = 0
			s.finished()
		case "ERROR":
			s.mediaID = 0
			s.failed()
		case "INTERRUPTED":
			s.takenOver()
		case "CANCELLED":
			s.mediaID = 0
			s.wantPlay = false
			s.setStatus(statusPaused)
		}
	}
}

// Playback state.

func (s *session) duration() float64 { return float64(s.items[s.index].Track.DurationMS) / 1000 }

func (s *session) clamp(p float64) float64 {
	if math.IsNaN(p) || p < 0 {
		return 0
	}
	if d := s.duration(); d > 0 && p > d {
		return d
	}
	return p
}

func (s *session) position() float64 {
	if s.status == statusPlaying {
		return s.clamp(s.pos + s.m.o.Now().Sub(s.posAt).Seconds())
	}
	return s.pos
}

// account adds the time listened since the last call.
func (s *session) account() {
	if s.status == statusPlaying && !s.mark.IsZero() {
		now := s.m.o.Now()
		s.listened += now.Sub(s.mark)
		s.mark = now
	}
}

func (s *session) listenedNow() time.Duration {
	if s.status == statusPlaying && !s.mark.IsZero() {
		return s.listened + s.m.o.Now().Sub(s.mark)
	}
	return s.listened
}

func (s *session) setStatus(status string) {
	s.account()
	s.pos, s.posAt = s.position(), s.m.o.Now()
	s.status = status
	s.mark = time.Time{}
	if status == statusPlaying {
		s.mark = s.posAt
	}
	s.busy.Store(status != statusEnded && status != statusError)
}

func (s *session) seekTo(p float64) { s.pos, s.posAt = s.clamp(p), s.m.o.Now() }

// report records the current song's play once. movedOn means the listener left
// it before it ended, which counts as a skip.
func (s *session) report(movedOn bool) {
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

// load sends the current song to the receiver, from the current position. Until
// the app runs it does nothing; join loads then.
func (s *session) load() {
	s.mediaID, s.loadReq, s.resyncReq = 0, 0, 0
	stopTimer(&s.linger)
	if s.phase != phaseJoined {
		s.setStatus(statusConnecting)
		return
	}
	s.setStatus(statusBuffering)
	t := s.items[s.index].Track
	canTranscode := s.m.o.CanTranscode != nil && s.m.o.CanTranscode()
	src := pickSource(t, s.quality, canTranscode, s.forced, s.pos)
	s.transcoded, s.offset = src.transcoded, src.offset
	start := s.pos
	if src.transcoded {
		start = 0
	}
	base := s.base + "/api/cast/" + s.m.o.Token(s.userID)
	meta := &metadata{MetadataType: 3, Title: t.Title, Artist: t.Artist.Name, AlbumName: t.Album.Name}
	if f := s.m.o.AlbumArtist; f != nil {
		ctx, cancel := context.WithTimeout(s.m.ctx, 5*time.Second)
		defer cancel()
		if name, err := f(ctx, t.Album.ID); err == nil {
			meta.AlbumArtist = name
		}
	}
	if t.HasCover {
		meta.Images = []image{{URL: base + coverPath(t)}}
	}
	s.loadURL = base + src.path
	s.autoplay = s.wantPlay
	s.loadReq = s.sendMedia(map[string]any{
		"type": "LOAD", "sessionId": s.sessionID, "autoplay": s.autoplay, "currentTime": start,
		"media": mediaInfo{ContentID: s.loadURL, ContentType: src.contentType, StreamType: "BUFFERED", Duration: s.duration(), Metadata: meta},
	})
	setTimer(&s.timeout, s.m.o.Timing.Load)
}

// change makes another queue entry the current one, without loading it.
func (s *session) change(index int) {
	s.index = index
	s.listen = s.newListen()
	s.forced = false
	s.mark = time.Time{}
	s.pos, s.posAt = 0, s.m.o.Now()
}

func (s *session) goTo(index int, play bool) {
	s.change(index)
	s.wantPlay = play
	s.load()
}

func (s *session) finished() {
	s.seekTo(s.duration())
	s.report(false)
	s.failures = 0
	if s.index+1 < len(s.items) {
		s.goTo(s.index+1, true)
		return
	}
	s.ended()
}

func (s *session) ended() {
	s.setStatus(statusEnded)
	s.mediaID, s.loadReq, s.wantPlay = 0, 0, false
	setTimer(&s.linger, s.m.o.Timing.Linger)
}

// failed retries the song once as MP3, then skips it.
func (s *session) failed() {
	s.mediaID, s.loadReq = 0, 0
	if !s.forced && !s.transcoded && s.m.o.CanTranscode != nil && s.m.o.CanTranscode() {
		s.forced = true
		s.load()
		return
	}
	s.failures++
	s.report(true)
	switch {
	case s.failures >= maxFailed:
		s.abort(errPlayback)
	case s.index+1 < len(s.items):
		s.goTo(s.index+1, s.wantPlay)
	default:
		s.ended()
	}
}

// Changes by the person.

// replace takes over a new request for the same device.
func (s *session) replace(req PlayRequest) {
	if !s.continues(req) {
		s.report(true)
		s.items = req.Items
		s.change(req.Index)
	} else {
		s.account()
		s.items, s.index, s.forced = req.Items, req.Index, false
		if s.status == statusEnded { // that play is recorded already
			s.listen = s.newListen()
		}
	}
	s.handOver(req)
	s.context, s.quality, s.base = req.Context, req.Quality, req.Base
	s.version = s.m.nextVersion()
	s.failures = 0
	s.wantPlay = req.Play
	s.setStatus(statusBuffering)
	s.seekTo(req.Position)
	s.load()
}

func (s *session) replaceQueue(items []Item, index int) {
	cur := s.items[s.index]
	s.version = s.m.nextVersion()
	for i := range items {
		if items[i].same(cur) {
			s.items, s.index = items, i
			if s.status == statusEnded {
				setTimer(&s.linger, s.m.o.Timing.Linger)
			}
			return
		}
	}
	s.report(true)
	s.items = items
	if s.status == statusError {
		s.change(index)
		return
	}
	s.goTo(index, s.wantPlay)
}

func (s *session) command(action string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return ErrBadCommand
	}
	switch action {
	case "volume":
		if value < 0 || value > 1 {
			return ErrBadCommand
		}
		if s.volumeFixed {
			return nil
		}
		s.volume = value
		if s.phase == phaseJoined {
			s.sendVolume()
		} else {
			s.setVol = true
		}
		return nil
	case "jump":
		if value != math.Trunc(value) || value < 0 || value >= float64(len(s.items)) {
			return ErrBadCommand
		}
	case "play", "pause", "next", "previous", "seek":
	default:
		return ErrBadCommand
	}
	if s.status == statusError {
		return nil // nothing to control; "stop" or a new start is needed
	}
	switch action {
	case "play":
		s.play()
	case "pause":
		s.pause()
	case "next":
		s.report(true)
		if s.index+1 < len(s.items) {
			s.goTo(s.index+1, true)
		} else {
			s.goTo(s.index, false) // like the web player: the last song again, paused
		}
	case "previous":
		if s.position() > restartGap || s.index == 0 {
			s.seek(0)
		} else {
			s.report(true)
			s.goTo(s.index-1, true)
		}
	case "jump":
		s.report(true)
		s.goTo(int(value), true)
	case "seek":
		s.seek(value)
	}
	return nil
}

func (s *session) sendVolume() {
	s.sendReceiver(map[string]any{"type": "SET_VOLUME", "volume": map[string]any{"level": s.volume}})
	if s.muted && s.volume > 0 {
		s.muted = false
		s.sendReceiver(map[string]any{"type": "SET_VOLUME", "volume": map[string]any{"muted": false}})
	}
}

func (s *session) play() {
	s.wantPlay = true
	switch {
	case s.status == statusEnded:
		s.goTo(s.index, true)
	case s.phase != phaseJoined || s.loadReq != 0 || s.resyncReq != 0:
		// applied when the answer is there
	case s.mediaID == 0:
		s.load()
	default:
		s.control(map[string]any{"type": "PLAY"})
		s.setStatus(statusPlaying)
	}
}

func (s *session) pause() {
	s.wantPlay = false
	if s.status == statusEnded || s.phase != phaseJoined {
		return
	}
	if s.mediaID != 0 {
		s.control(map[string]any{"type": "PAUSE"})
	}
	s.setStatus(statusPaused)
}

func (s *session) seek(to float64) {
	s.account()
	if s.status == statusEnded {
		s.setStatus(statusPaused)
		stopTimer(&s.linger)
	}
	s.seekTo(to)
	switch {
	case s.phase != phaseJoined:
	case s.loadReq != 0 || (s.mediaID != 0 && s.transcoded):
		s.load() // a transcode starts anew at the position
	case s.mediaID != 0:
		s.control(map[string]any{"type": "SEEK", "currentTime": s.pos})
	}
}

func (s *session) state(withQueue bool) *State {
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
