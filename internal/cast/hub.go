package cast

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// A hub (Music Assistant) has players of its own with a queue each. They are
// used like devices; what plays on them is run by an maSession.

const (
	hubPrefix = "ma-"
	viaHub    = "music-assistant"
	// hubListTimeout bounds how long a hub may hold up the device list.
	hubListTimeout = 3 * time.Second
	hubStopWait    = 3 * time.Second
)

// IsHubDevice says whether an ID names a player of the hub.
func IsHubDevice(id string) bool { return strings.HasPrefix(id, hubPrefix) }

var (
	// ErrHubUnreachable means the hub didn't answer.
	ErrHubUnreachable = errors.New("music assistant cannot be reached")
	// ErrHubToken means the hub refused the token.
	ErrHubToken = errors.New("music assistant refused the token")
)

// HubMaxItems is the longest queue of a hub that is read; a current song beyond
// it counts as none.
const HubMaxItems = 20000

// HubPlayer is a player of a hub.
type HubPlayer struct {
	ID, Name, Model string
	Group           bool
	Available       bool
	// Volume is from 0 to 1, or negative when unknown.
	Volume      float64
	Muted       bool
	VolumeFixed bool
	// ActiveSource is the queue or input the player plays from, "" when unknown.
	ActiveSource string
	// CastID (without dashes) and IP tell which Chromecast it is, if any.
	CastID []string
	IP     string
}

// same says whether a Chromecast is the device behind the player.
func (p HubPlayer) same(e entry) bool {
	if slices.Contains(p.CastID, strings.ToLower(e.ID)) {
		return true
	}
	// A group has the address of one of its members, and a Cast group another port.
	ip, err := netip.ParseAddr(p.IP)
	if err != nil || p.Group || e.Port != castPort {
		return false
	}
	return slices.Contains(e.Addrs, ip) || e.addr == ip.String()
}

// kind is what the Chromecast behind the player says, if there is one.
func (p HubPlayer) kind(entries []entry) string {
	if p.Group {
		return "group"
	}
	for _, e := range entries {
		if p.same(e) && e.Kind != "" {
			return e.Kind
		}
	}
	return "audio"
}

// HubQueue is the state of a player's queue.
type HubQueue struct {
	Items     int
	Index     int // -1 without a current song
	CurrentID string
	Elapsed   float64
	State     string // "idle", "playing", "paused" or "buffering"
	Active    bool   // the player plays from this queue
	Ended     bool
	Available bool
}

// HubItem is an entry of a queue. TrackID is 0 for a song that isn't Fjolka's.
type HubItem struct {
	ID      string
	TrackID int64
}

// Hub controls the players and queues of a hub. A player's ID is its queue's.
type Hub interface {
	// Players are the ones to offer; without refresh a recent failure is repeated.
	Players(ctx context.Context, refresh bool) ([]HubPlayer, error)
	// Player and Queue return nil for an unknown ID.
	Player(ctx context.Context, id string) (*HubPlayer, error)
	Queue(ctx context.Context, id string) (*HubQueue, error)
	Items(ctx context.Context, id string, limit, offset int) ([]HubItem, error)
	Clear(ctx context.Context, id string) error
	// Prepare switches off what would change the queue's order or add to it.
	Prepare(ctx context.Context, id string) error
	// Add appends songs, or replaces the ones after the current song.
	Add(ctx context.Context, id string, trackIDs []int64, replaceNext bool) error
	Delete(ctx context.Context, id, itemID string) error
	PlayIndex(ctx context.Context, id, itemID string, seek int) error
	Play(ctx context.Context, id string) error
	Pause(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Seek(ctx context.Context, id string, position int) error
	SetVolume(ctx context.Context, id string, level int, group, unmute bool) error
}

// hubDevice is a player as Play needs it.
type hubDevice struct {
	hub    Hub
	player HubPlayer
}

func (m *Manager) hub(ctx context.Context) Hub {
	if m.o.Hub == nil {
		return nil
	}
	h, err := m.o.Hub(ctx)
	if err != nil {
		m.o.Log.Warn("music assistant settings", "err", err)
		return nil
	}
	return h
}

// hubPlayers lists the hub's players by name; none if it can't be asked.
func (m *Manager) hubPlayers(ctx context.Context, refresh bool) []HubPlayer {
	gen := m.hubGeneration()
	h := m.hub(ctx)
	if h == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hubListTimeout)
	defer cancel()
	list, err := h.Players(ctx, refresh)
	if err != nil {
		m.o.Log.Debug("music assistant players", "err", err)
		return nil
	}
	slices.SortFunc(list, func(a, b HubPlayer) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	m.keepPlayers(gen, list)
	return list
}

// hubList is the hub's players as last listed.
type hubList struct {
	list []HubPlayer
	gen  uint64
	at   time.Time
}

// hubGeneration changes with every EndHub: what was resolved before is outdated.
func (m *Manager) hubGeneration() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hubGen
}

func (m *Manager) keepPlayers(gen uint64, list []HubPlayer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.players = hubList{list: slices.Clone(list), gen: gen, at: time.Now()}
}

// recentPlayer finds a player in a list that was just read.
func (m *Manager) recentPlayer(id string) (HubPlayer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.players.gen == m.hubGen && time.Since(m.players.at) < m.o.Timing.HubListAge {
		for _, p := range m.players.list {
			if hubPrefix+p.ID == id {
				return p, true
			}
		}
	}
	return HubPlayer{}, false
}

func (m *Manager) hubDevice(ctx context.Context, id string) (entry, *hubDevice, error) {
	gen := m.hubGeneration()
	h := m.hub(ctx)
	if h == nil {
		return entry{}, nil, ErrNoDevice
	}
	p, ok := m.recentPlayer(id)
	if !ok {
		ctx, cancel := context.WithTimeout(ctx, hubListTimeout)
		defer cancel()
		list, err := h.Players(ctx, true)
		if err != nil {
			return entry{}, nil, ErrNoDevice
		}
		m.keepPlayers(gen, list)
		i := slices.IndexFunc(list, func(p HubPlayer) bool { return hubPrefix+p.ID == id })
		if i < 0 {
			return entry{}, nil, ErrNoDevice
		}
		p = list[i]
	}
	return entry{Device: Device{ID: id, Name: p.Name, Model: p.Model}}, &hubDevice{hub: h, player: p}, nil
}

// EndHub ends all sessions on hub players and stops them, before the hub is
// removed or replaced. It returns once the hub has been told, or after a while.
func (m *Manager) EndHub() {
	list := m.endHubSessions()
	limit := time.After(m.o.Timing.HubEndWait)
	for _, s := range list {
		select {
		case <-s.netDone:
		case <-limit:
			return
		}
	}
}

func (m *Manager) endHubSessions() []*maSession {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	m.hubGen++
	var list []*maSession
	for _, p := range m.byUser {
		if s, ok := p.(*maSession); ok {
			list = append(list, s)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		s.end(true, PlayRequest{})
	}
	return list
}
