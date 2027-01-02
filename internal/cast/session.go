package cast

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net"
	"time"
)

// A session plays one person's queue on a Chromecast. Everything below is owned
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

// session plays on a Chromecast.
type session struct {
	core

	quality string
	base    string

	setVol   bool // the volume was set before there was a connection
	forced   bool // the current song is retried as MP3
	failures int  // failed songs in a row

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
	s := &session{}
	s.init(m, userID, dev, req, c)
	s.quality, s.base = req.Quality, req.Base
	return s
}

// end stops the session and waits for it. stopApp also stops the receiver app.
// It returns the play when next continues it.
func (s *session) end(stopApp bool, next PlayRequest) *listen {
	var c *listen
	s.do(func() {
		c = s.carry(next)
		s.finish(stopApp)
	})
	<-s.done
	return c
}

// stop ends the session on request. keep means the client goes on with the
// current play, so it isn't recorded here.
func (s *session) stop(keep bool) *Last {
	l := s.last(keep)
	s.finish(true)
	return l
}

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
		s.appID = cmp.Or(s.m.o.AppID, DefaultAppID)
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
	s.m.remove(s.userID, s.dev.ID, s)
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
	s.changeSong(index)
	s.forced = false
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
	if err := s.checkCommand(action, value); err != nil {
		return err
	}
	if action == "volume" {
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
