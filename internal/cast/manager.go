package cast

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

var (
	// ErrNoSession means the person plays on no device.
	ErrNoSession = errors.New("no session")
	// ErrStale means the queue changed since the caller read it.
	ErrStale = errors.New("the queue changed meanwhile")
	// ErrBadCommand means an unknown action or a value out of range.
	ErrBadCommand = errors.New("invalid command")
	errClosed     = errors.New("shutting down")
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Store keeps the manual devices (the settings store).
type Store interface {
	Get(ctx context.Context, key, def string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Timing holds the durations; zero values get defaults. Tests shorten them.
type Timing struct {
	Dial, Launch, Load, Ping, Dead, Poll time.Duration
	// Linger is how long an ended or failed session stays visible.
	Linger time.Duration
	// Reconnect are the pauses before the attempts to get a lost connection back.
	Reconnect []time.Duration
	// CacheTTL is how long an unseen device stays listed; QueryAge how old the
	// last query may be before listing asks again.
	CacheTTL, QueryAge, Collect, Probe time.Duration

	// For the players of a hub: how often the queue is asked for while playing
	// and otherwise, the player, and the queue's order; how long the hub may
	// still answer with the state from before a command; how long edits of the
	// queue are collected; and the pauses before asking a silent hub again.
	HubPoll, HubSlow, HubPlayer, HubCheck, HubSettle, HubSync time.Duration
	HubReconnect                                              []time.Duration
	// HubListAge is how old a list of players may be to start on one of them;
	// HubEndWait how long ending all sessions waits for the hub.
	HubListAge, HubEndWait time.Duration
}

func (t *Timing) defaults() {
	def := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	def(&t.Dial, 8*time.Second)
	def(&t.Launch, 20*time.Second)
	def(&t.Load, 30*time.Second)
	def(&t.Ping, 5*time.Second)
	def(&t.Dead, 15*time.Second)
	def(&t.Poll, 5*time.Second)
	def(&t.Linger, 5*time.Minute)
	def(&t.CacheTTL, 5*time.Minute)
	def(&t.QueryAge, 30*time.Second)
	def(&t.Collect, 2*time.Second)
	def(&t.Probe, 3*time.Second)
	def(&t.HubPoll, 2*time.Second)
	def(&t.HubSlow, 5*time.Second)
	def(&t.HubPlayer, 5*time.Second)
	def(&t.HubCheck, 10*time.Second)
	def(&t.HubSettle, 5*time.Second)
	def(&t.HubSync, 300*time.Millisecond)
	def(&t.HubListAge, 2*time.Second)
	def(&t.HubEndWait, 5*time.Second)
	if t.HubReconnect == nil {
		t.HubReconnect = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	}
	if t.Reconnect == nil {
		t.Reconnect = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	}
}

// Options are the services the manager needs.
type Options struct {
	Store Store
	// Record stores a play (library.RecordPlay).
	Record func(ctx context.Context, userID int64, p library.Play) error
	// Token returns a fresh Cast token of a person.
	Token func(userID int64) string
	// AlbumArtist names the artist of an album; optional.
	AlbumArtist func(ctx context.Context, albumID int64) (string, error)
	// AppID is the receiver to start, "" for the default.
	AppID string
	// CanTranscode says whether MP3 transcodes are available; optional.
	CanTranscode func() bool
	// Hub returns the hub whose players can be used too, nil when none is set
	// up; optional.
	Hub func(ctx context.Context) (Hub, error)
	// Tracks looks up songs for a person, for queues a hub changed; optional.
	Tracks func(ctx context.Context, userID int64, ids []int64) ([]library.Track, error)
	Log    *slog.Logger
	Timing Timing
	// Now, Dial and Browse are replaced in tests.
	Now    func() time.Time
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	Browse func(ctx context.Context) BrowseResult
}

// Manager finds devices and runs the playback sessions.
type Manager struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// Test hooks: loopback is refused otherwise, and fakes use random ports.
	discoveredAllowed, manualAllowed func(netip.Addr) bool
	castPort, eurekaPort             uint16

	storeMu sync.Mutex // changes of the manual devices
	startMu sync.Mutex // starting and replacing sessions

	mu         sync.Mutex
	closed     bool
	found      map[string]seenDevice
	querying   chan struct{}
	lastQuery  time.Time
	answered   bool
	sendFailed bool
	byUser     map[int64]player
	byDevice   map[string]player
	// hubTail is closed when the last session of a hub player has sent all it had to.
	hubTail map[string]<-chan struct{}
	hubGen  uint64
	players hubList
	version int64
}

// New returns a manager; its sessions end when ctx does.
func New(ctx context.Context, o Options) *Manager {
	o.Timing.defaults()
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Dial == nil {
		o.Dial = (&net.Dialer{}).DialContext
	}
	if o.Browse == nil {
		collect := o.Timing.Collect
		o.Browse = func(ctx context.Context) BrowseResult { return browse(ctx, collect) }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	m := &Manager{
		o: o, discoveredAllowed: discoveredAddr, manualAllowed: manualAddr, castPort: castPort, eurekaPort: eurekaPort,
		found: map[string]seenDevice{}, byUser: map[int64]player{}, byDevice: map[string]player{}, hubTail: map[string]<-chan struct{}{},
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	return m
}

// Close ends all sessions, records their plays and waits for the goroutines.
func (m *Manager) Close() {
	m.startMu.Lock() // no session starts meanwhile
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.startMu.Unlock()
	m.wg.Wait()
}

// Item is a queue entry: a track and the client's key for it.
type Item struct {
	Track library.Track
	Key   json.RawMessage
}

func (i Item) same(o Item) bool { return i.Track.ID == o.Track.ID && bytes.Equal(i.Key, o.Key) }

// PlayRequest starts a session or moves it.
type PlayRequest struct {
	DeviceID string
	Items    []Item
	Index    int
	Position float64
	Play     bool
	Quality  string
	Context  string
	// Base is the address the receiver fetches from, e.g. https://fjolka.example.
	Base string
	// StartedAt and Listened continue a play of the track at Index that began
	// elsewhere (in the browser); zero means there is none. StartedAt keeps
	// the client's spelling, so both sides report the same play.
	StartedAt string
	Listened  time.Duration
}

// State is what a person's session looks like.
type State struct {
	DeviceID     string  `json:"deviceId"`
	DeviceName   string  `json:"deviceName"`
	Status       string  `json:"status"`
	Error        string  `json:"error,omitempty"`
	Index        int     `json:"index"`
	Position     float64 `json:"position"`
	Duration     float64 `json:"duration"`
	Volume       float64 `json:"volume"`
	Muted        bool    `json:"muted"`
	VolumeFixed  bool    `json:"volumeFixed,omitempty"`
	QueueVersion int64   `json:"queueVersion"`
	Context      string  `json:"context"`
	UpdatedAt    string  `json:"updatedAt"`
	// StartedAt and ListenedMS are the play of the current song so far.
	StartedAt  string `json:"startedAt"`
	ListenedMS int64  `json:"listenedMs"`
	// Via names the hub the device is reached through.
	Via string `json:"via,omitempty"`
	// Items is the queue, only filled when asked for.
	Items []Item `json:"-"`
}

func (m *Manager) nextVersion() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.version++
	return m.version
}

func (m *Manager) session(userID int64) player {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byUser[userID]
}

func (m *Manager) remove(userID int64, deviceID string, s player) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byUser[userID] == s {
		delete(m.byUser, userID)
	}
	if m.byDevice[deviceID] == s {
		delete(m.byDevice, deviceID)
	}
}

// Play starts playing on a device, or changes what the person's session plays.
func (m *Manager) Play(ctx context.Context, userID int64, req PlayRequest) (*State, error) {
	if req.Index < 0 || req.Index >= len(req.Items) {
		return nil, ErrBadCommand
	}
	var dev entry
	var hub *hubDevice
	var err error
	for {
		gen := m.hubGeneration()
		if IsHubDevice(req.DeviceID) {
			dev, hub, err = m.hubDevice(ctx, req.DeviceID)
		} else {
			dev, err = m.device(ctx, req.DeviceID)
		}
		if err != nil {
			return nil, err
		}
		m.startMu.Lock()
		// The hub may have been replaced while it was asked.
		if hub == nil || gen == m.hubGeneration() {
			break
		}
		m.startMu.Unlock()
	}
	defer m.startMu.Unlock()
	m.mu.Lock()
	closed, mine, other := m.closed, m.byUser[userID], m.byDevice[dev.ID]
	m.mu.Unlock()
	if closed {
		return nil, errClosed
	}

	if mine != nil && mine.deviceID() == dev.ID {
		var st *State
		mine.do(func() {
			if mine.alive() {
				mine.replace(req)
				st = mine.state(false)
			}
		})
		if st != nil {
			return st, nil
		}
	}
	var carried *listen
	if mine != nil {
		carried = mine.end(true, req)
		// A late "stop" of a hub must not hit what is started now.
		if ma, ok := mine.(*maSession); ok {
			select {
			case <-ma.netDone:
			case <-time.After(hubStopWait):
			}
		}
	}
	if other != nil && other != mine {
		// The new session takes the device over; stopping the app would race with it.
		other.end(false, PlayRequest{})
	}
	var s player
	if hub != nil {
		s = m.newMASession(userID, dev, hub, req, carried)
	} else {
		s = m.newSession(userID, dev, req, carried)
	}
	m.mu.Lock()
	m.byUser[userID] = s
	m.byDevice[dev.ID] = s
	m.mu.Unlock()
	st := s.state(false) // before the goroutine owns the session
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		s.run()
	}()
	return st, nil
}

// State returns the person's session, nil without one.
func (m *Manager) State(userID int64, withQueue bool) *State {
	s := m.session(userID)
	if s == nil {
		return nil
	}
	var st *State
	s.do(func() { st = s.state(withQueue) })
	return st
}

// ReplaceQueue changes the queue without interrupting the current song if its
// key stays. version must be the current one.
func (m *Manager) ReplaceQueue(userID int64, items []Item, index int, version int64) (*State, error) {
	if index < 0 || index >= len(items) {
		return nil, ErrBadCommand
	}
	s := m.session(userID)
	if s == nil {
		return nil, ErrNoSession
	}
	var st *State
	err := ErrNoSession
	s.do(func() {
		if s.queueVersion() != version {
			err = ErrStale
			return
		}
		s.replaceQueue(items, index)
		st, err = s.state(false), nil
	})
	return st, err
}

// Last is where a stopped session was, so playback can go on elsewhere.
type Last struct {
	TrackID    int64   `json:"trackId"`
	Index      int     `json:"index"`
	Position   float64 `json:"position"`
	StartedAt  string  `json:"startedAt"`
	ListenedMS int64   `json:"listenedMs"`
	Playing    bool    `json:"playing"`
}

// Command controls the session. "stop" ends it and returns where it was
// instead of a state; with value 1 the client goes on with the current play
// and the server doesn't record it.
func (m *Manager) Command(userID int64, action string, value float64) (*State, *Last, error) {
	s := m.session(userID)
	if s == nil {
		return nil, nil, ErrNoSession
	}
	var st *State
	var last *Last
	err := ErrNoSession
	s.do(func() {
		if action == "stop" {
			last, err = s.stop(value == 1), nil
			return
		}
		if err = s.command(action, value); err == nil {
			st = s.state(false)
		}
	})
	if action == "stop" && err == nil {
		<-s.doneCh()
	}
	return st, last, err
}

// EndUser ends the session of a person, e.g. when the account is deleted.
func (m *Manager) EndUser(userID int64) {
	if s := m.session(userID); s != nil {
		s.end(true, PlayRequest{})
	}
}
