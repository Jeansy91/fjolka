package playback

import (
	"sync"
	"time"
)

const (
	// maxStreams is how many event streams one person may have open.
	maxStreams = 32
	// commandBuffer is how many commands may wait for a slow client before
	// its stream is closed.
	commandBuffer = 16
)

// Command is what one device tells another to do.
type Command struct {
	Action     string `json:"action"`
	PositionMS *int64 `json:"positionMs,omitempty"`
	// From is the device whose queue is taken over (action "take"), or the
	// one that has just taken over this device's queue (action "pause").
	From string `json:"from,omitempty"`
}

// Stream is one open event stream. Nothing that sends to it ever blocks.
type Stream struct {
	hub    *hub
	userID int64
	device string
	tab    string
	// seq orders the streams by the time they connected.
	seq uint64
	// changed holds at most one pending "the device list changed"; the list
	// is read when it is sent.
	changed  chan struct{}
	commands chan Command
	closed   chan struct{}
}

// Changed receives when the device list should be sent again.
func (s *Stream) Changed() <-chan struct{} { return s.changed }

// Commands receives the commands for this device.
func (s *Stream) Commands() <-chan Command { return s.commands }

// Closed is closed when the hub dropped the stream because it was too slow.
func (s *Stream) Closed() <-chan struct{} { return s.closed }

// Close removes the stream. It may be called more than once.
func (s *Stream) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.remove(s)
}

type deviceKey struct {
	userID int64
	device string
}

// hub knows the open streams. It lives in memory: there is one server process.
type hub struct {
	// grace is the time a device stays online after its last stream closed.
	grace time.Duration

	mu    sync.Mutex
	users map[int64]map[*Stream]struct{}
	seq   uint64
	// leaving holds the devices whose last stream closed a moment ago. They
	// still count as online until the timer fires, so a page reload does not
	// make them flicker.
	leaving map[deviceKey]*time.Timer
}

func newHub() *hub {
	return &hub{users: map[int64]map[*Stream]struct{}{}, leaving: map[deviceKey]*time.Timer{}}
}

// add opens a stream. It returns false at the limit.
func (h *hub) add(userID int64, device, tab string) (*Stream, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.users[userID]) >= maxStreams {
		return nil, false
	}
	h.seq++
	s := &Stream{
		hub: h, userID: userID, device: device, tab: tab, seq: h.seq,
		changed: make(chan struct{}, 1), commands: make(chan Command, commandBuffer), closed: make(chan struct{}),
	}
	if h.users[userID] == nil {
		h.users[userID] = map[*Stream]struct{}{}
	}
	h.users[userID][s] = struct{}{}
	key := deviceKey{userID, device}
	if t := h.leaving[key]; t != nil {
		t.Stop()
		delete(h.leaving, key)
	}
	return s, true
}

// remove drops a stream and, if it was the last one of its device, notifies
// the other streams of the person after the grace period. The caller holds the
// lock.
func (h *hub) remove(s *Stream) {
	if _, ok := h.users[s.userID][s]; !ok {
		return
	}
	delete(h.users[s.userID], s)
	if len(h.users[s.userID]) == 0 {
		delete(h.users, s.userID)
	}
	key := deviceKey{s.userID, s.device}
	if h.connected(key) || h.leaving[key] != nil {
		return
	}
	var t *time.Timer
	t = time.AfterFunc(h.grace, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.leaving[key] != t {
			return
		}
		delete(h.leaving, key)
		h.notifyLocked(key.userID)
	})
	h.leaving[key] = t
}

func (h *hub) connected(key deviceKey) bool {
	for s := range h.users[key.userID] {
		if s.device == key.device {
			return true
		}
	}
	return false
}

// online returns the devices of a person that have an open stream or are
// within the grace period.
func (h *hub) online(userID int64) map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]bool{}
	for s := range h.users[userID] {
		out[s.device] = true
	}
	for key := range h.leaving {
		if key.userID == userID {
			out[key.device] = true
		}
	}
	return out
}

func (h *hub) notify(userID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notifyLocked(userID)
}

func (h *hub) notifyLocked(userID int64) {
	for s := range h.users[userID] {
		select {
		case s.changed <- struct{}{}:
		default: // one is pending already
		}
	}
}

// send delivers a command to exactly one stream of a device, so it never runs
// twice with several tabs open: the stream of the tab that owns the state,
// else the latest one. A stream whose buffer is full is dropped and the next
// one is tried. It returns false when no stream got the command.
func (h *hub) send(userID int64, device, ownerTab string, c Command) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for {
		var best *Stream
		for s := range h.users[userID] {
			if s.device == device && (best == nil || preferred(s, best, ownerTab)) {
				best = s
			}
		}
		if best == nil {
			return false
		}
		select {
		case best.commands <- c:
			return true
		default:
			close(best.closed)
			h.remove(best)
		}
	}
}

// preferred reports whether a should get a command rather than b.
func preferred(a, b *Stream, ownerTab string) bool {
	if (a.tab == ownerTab) != (b.tab == ownerTab) {
		return a.tab == ownerTab
	}
	return a.seq > b.seq
}
