package auth

import (
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// A passkey ceremony is the time between the server's challenge and the
// browser's answer. They live in memory only: after a restart the person
// simply starts again.
const (
	ceremonyTTL = 5 * time.Minute
	// Anybody may start a login, so the number of open ceremonies is bounded,
	// overall and per client address. Logins and registrations are counted
	// apart: a flood of logins must not push out somebody's registration.
	maxLoginCeremonies    = 10000
	maxRegisterCeremonies = 1000
	maxCeremoniesPerAddr  = 20
)

type ceremonyKind int

const (
	loginCeremony ceremonyKind = iota + 1
	registerCeremony
)

type ceremony struct {
	kind    ceremonyKind
	session webauthn.SessionData
	rp      RelyingParty
	// userID and token bind a registration to the session that started it.
	userID  int64
	token   [32]byte
	addr    string
	expires time.Time
}

type ceremonies struct {
	mu   sync.Mutex
	open map[string]ceremony
}

func newCeremonies() *ceremonies { return &ceremonies{open: map[string]ceremony{}} }

// add stores c under id. Over a limit the oldest ceremony of the same kind
// goes, of the same address first.
func (cs *ceremonies) add(id string, c ceremony, now time.Time) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c.expires = now.Add(ceremonyTTL)
	var oldest, oldestOfAddr string
	total, ofAddr := 0, 0
	limit := maxLoginCeremonies
	if c.kind == registerCeremony {
		limit = maxRegisterCeremonies
	}
	for k, o := range cs.open {
		if !now.Before(o.expires) {
			delete(cs.open, k)
			continue
		}
		if o.kind != c.kind {
			continue
		}
		total++
		if oldest == "" || o.expires.Before(cs.open[oldest].expires) {
			oldest = k
		}
		if o.addr == c.addr {
			ofAddr++
			if oldestOfAddr == "" || o.expires.Before(cs.open[oldestOfAddr].expires) {
				oldestOfAddr = k
			}
		}
	}
	switch {
	case ofAddr >= maxCeremoniesPerAddr:
		delete(cs.open, oldestOfAddr)
	case total >= limit:
		delete(cs.open, oldest)
	}
	cs.open[id] = c
}

// take removes and returns a ceremony, so each is answered at most once.
func (cs *ceremonies) take(id string, kind ceremonyKind, now time.Time) (ceremony, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, ok := cs.open[id]
	delete(cs.open, id)
	if !ok || c.kind != kind || !now.Before(c.expires) {
		return ceremony{}, false
	}
	return c, true
}
