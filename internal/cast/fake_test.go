package cast

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

type load struct {
	URL, ContentType string
	Autoplay         bool
	CurrentTime      float64
	Meta             metadata
}

// fake is a Cast device: a TLS server that speaks enough CASTV2.
type fake struct {
	t  *testing.T
	ln net.Listener

	mu      sync.Mutex
	conns   []net.Conn
	accepts int

	appID, session string // running app
	sessions       int
	launched       []string
	refuse         string // app ID that fails to launch
	stops, closes  int

	media    int
	state    string
	idle     string
	time     float64
	loads    []load
	failLoad func(url string) bool
	volume   float64
	muted    bool
	// controlType of the volume; "" leaves it out. volumeSets counts SET_VOLUME.
	controlType string
	volumeSets  int
	commands    []string
	transport   string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t, ln: ln, volume: 0.5}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.accepts++
			f.mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.serve(c)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		f.drop()
		wg.Wait()
	})
	return f
}

func (f *fake) port() uint16 { return f.ln.Addr().(*net.TCPAddr).AddrPort().Port() }

func (f *fake) serve(c net.Conn) {
	defer c.Close()
	for {
		m, err := readFrame(c)
		if err != nil {
			return
		}
		f.handle(c, m)
	}
}

// send must be called with f.mu held.
func (f *fake) send(c net.Conn, source, ns string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		f.t.Error(err)
		return
	}
	frame, err := encode(message{Source: source, Destination: senderID, Namespace: ns, Payload: string(b)})
	if err != nil {
		f.t.Error(err)
		return
	}
	_, _ = c.Write(frame)
}

func (f *fake) receiverStatus(c net.Conn, req int) {
	vol := map[string]any{"level": f.volume, "muted": f.muted}
	if f.controlType != "" {
		vol["controlType"] = f.controlType
	}
	st := map[string]any{"volume": vol}
	if f.appID != "" {
		st["applications"] = []map[string]any{{"appId": f.appID, "sessionId": f.session, "transportId": f.transport}}
	}
	f.send(c, receiverID, nsReceiver, map[string]any{"type": "RECEIVER_STATUS", "requestId": req, "status": st})
}

func (f *fake) mediaStatusMsg(c net.Conn, req int) {
	list := []map[string]any{}
	if f.media != 0 && len(f.loads) > 0 {
		e := map[string]any{"mediaSessionId": f.media, "playerState": f.state, "currentTime": f.time,
			"media": map[string]any{"contentId": f.loads[len(f.loads)-1].URL}}
		if f.idle != "" {
			e["idleReason"] = f.idle
		}
		list = append(list, e)
	}
	f.send(c, f.transport, nsMedia, map[string]any{"type": "MEDIA_STATUS", "requestId": req, "status": list})
}

func (f *fake) handle(c net.Conn, m message) {
	var p struct {
		Type           string
		RequestID      int `json:"requestId"`
		AppID          string
		Autoplay       bool
		CurrentTime    float64
		MediaSessionID int
		Media          mediaInfo
		Volume         struct {
			Level *float64
			Muted *bool
		}
	}
	if err := json.Unmarshal([]byte(m.Payload), &p); err != nil {
		f.t.Error(err)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch m.Namespace {
	case nsHeartbeat:
		if p.Type == "PING" {
			f.send(c, receiverID, nsHeartbeat, map[string]string{"type": "PONG"})
		}
	case nsConnection:
		if p.Type == "CLOSE" {
			f.closes++
		}
	case nsReceiver:
		switch p.Type {
		case "LAUNCH":
			f.launched = append(f.launched, p.AppID)
			if p.AppID == f.refuse {
				f.send(c, receiverID, nsReceiver, map[string]any{"type": "LAUNCH_ERROR", "requestId": p.RequestID})
				return
			}
			if f.appID != p.AppID {
				f.sessions++
				f.appID, f.session, f.transport = p.AppID, "s"+strconv.Itoa(f.sessions), "t"+strconv.Itoa(f.sessions)
				f.media = 0
			}
		case "STOP":
			f.stops++
			f.appID, f.media = "", 0
		case "SET_VOLUME":
			f.volumeSets++
			if p.Volume.Level != nil {
				f.volume = *p.Volume.Level
			}
			if p.Volume.Muted != nil {
				f.muted = *p.Volume.Muted
			}
		}
		f.receiverStatus(c, p.RequestID)
	case nsMedia:
		f.commands = append(f.commands, p.Type)
		switch p.Type {
		case "LOAD":
			l := load{URL: p.Media.ContentID, ContentType: p.Media.ContentType, Autoplay: p.Autoplay, CurrentTime: p.CurrentTime}
			if p.Media.Metadata != nil {
				l.Meta = *p.Media.Metadata
			}
			f.loads = append(f.loads, l)
			if f.failLoad != nil && f.failLoad(l.URL) {
				f.send(c, f.transport, nsMedia, map[string]any{"type": "LOAD_FAILED", "requestId": p.RequestID})
				return
			}
			f.media++
			f.state, f.idle, f.time = "PLAYING", "", p.CurrentTime
			if !p.Autoplay {
				f.state = "PAUSED"
			}
		case "PLAY":
			f.state = "PLAYING"
		case "PAUSE":
			f.state = "PAUSED"
		case "SEEK":
			f.time = p.CurrentTime
		}
		f.mediaStatusMsg(c, p.RequestID)
	}
}

func (f *fake) each(fn func(c net.Conn)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.conns) > 0 {
		fn(f.conns[len(f.conns)-1])
	}
}

// finish ends the current media with a reason, twice if asked (an old event
// repeated).
func (f *fake) finish(reason string, times int) {
	f.each(func(c net.Conn) {
		f.state, f.idle = "IDLE", reason
		for range times {
			f.mediaStatusMsg(c, 0)
		}
	})
}

func (f *fake) setVolume(v float64) {
	f.each(func(c net.Conn) {
		f.volume = v
		f.receiverStatus(c, 0)
	})
}

func (f *fake) takeover(appID string) {
	f.each(func(c net.Conn) {
		f.appID, f.session, f.transport = appID, "other", "other"
		f.receiverStatus(c, 0)
	})
}

func (f *fake) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.Close()
	}
}

// view copies what the device saw.
type view struct {
	Loads          []load
	Launched       []string
	Commands       []string
	Stops, Accepts int
	Volume, Time   float64
	State, AppID   string
	Muted          bool
	VolumeSets     int
}

func (f *fake) view() view {
	f.mu.Lock()
	defer f.mu.Unlock()
	return view{
		Loads: slices.Clone(f.loads), Launched: slices.Clone(f.launched), Commands: slices.Clone(f.commands),
		Stops: f.stops, Accepts: f.accepts, Volume: f.volume, Time: f.time, State: f.state, AppID: f.appID, Muted: f.muted, VolumeSets: f.volumeSets,
	}
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memStore) Get(_ context.Context, k, def string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.m[k]; ok {
		return v, nil
	}
	return def, nil
}

func (s *memStore) Set(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

type plays struct {
	mu   sync.Mutex
	list []library.Play
}

func (p *plays) record(_ context.Context, _ int64, pl library.Play) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = append(p.list, pl)
	return nil
}

func (p *plays) all() []library.Play {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

type rig struct {
	t     *testing.T
	m     *Manager
	f     *fake
	clock *clock
	plays *plays
}

func newRig(t *testing.T, tweak func(o *Options, f *fake)) *rig {
	t.Helper()
	f := newFake(t)
	cl := &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	pl := &plays{}
	o := Options{
		Store: &memStore{m: map[string]string{}}, Record: pl.record, Now: cl.Now,
		Token:        func(id int64) string { return "token" + strconv.FormatInt(id, 10) },
		AlbumArtist:  func(context.Context, int64) (string, error) { return "Various", nil },
		CanTranscode: func() bool { return true },
		Timing: Timing{
			Ping: 50 * time.Millisecond, Dead: 5 * time.Second, Poll: time.Hour,
			Reconnect: []time.Duration{time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond},
		},
		Browse: func(context.Context) BrowseResult {
			return BrowseResult{Sent: true, Devices: []Device{{ID: "fake", Name: "Wohnzimmer", Kind: "audio", Port: f.port(), Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}}
		},
	}
	if tweak != nil {
		tweak(&o, f)
	}
	m := New(context.Background(), o)
	allow := func(netip.Addr) bool { return true }
	m.discoveredAllowed, m.manualAllowed = allow, allow
	m.castPort = f.port()
	t.Cleanup(m.Close)
	return &rig{t: t, m: m, f: f, clock: cl, plays: pl}
}

func items(n int) []Item {
	out := make([]Item, n)
	for i := range out {
		id := int64(i + 1)
		out[i] = Item{Key: json.RawMessage(strconv.Itoa(100 + i)), Track: library.Track{
			ID: id, Title: "Song " + strconv.Itoa(i+1), Artist: library.Ref{ID: 1, Name: "Artist"}, Album: library.Ref{ID: 7, Name: "Album"},
			DurationMS: 200_000, Format: "flac", HasCover: true, CoverRev: 3,
		}}
	}
	return out
}

func (r *rig) play(user int64, it []Item, index int) *State {
	r.t.Helper()
	st, err := r.m.Play(context.Background(), user, PlayRequest{DeviceID: "fake", Items: it, Index: index, Play: true, Quality: "original", Context: "album:7", Base: "https://fjolka.example"})
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// wait polls until cond holds.
func (r *rig) wait(what string, cond func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			st := r.m.State(1, false)
			r.t.Fatalf("timed out waiting for %s; state %+v, device %+v", what, st, r.f.view())
		}
		time.Sleep(time.Millisecond)
	}
}

// waitState waits until the person's session fits.
func (r *rig) waitState(what string, cond func(*State) bool) *State {
	r.t.Helper()
	var st *State
	r.wait(what, func() bool {
		st = r.m.State(1, false)
		return st != nil && cond(st)
	})
	return st
}

func (r *rig) playing(index int) *State {
	r.t.Helper()
	return r.waitState("playing "+strconv.Itoa(index), func(s *State) bool { return s.Status == statusPlaying && s.Index == index })
}

// sync makes sure that everything the device sent before has been handled.
func (r *rig) sync(v float64) {
	r.t.Helper()
	r.f.setVolume(v)
	r.waitState("sync", func(s *State) bool { return s.Volume == v })
}

func (r *rig) command(action string, value float64) *State {
	r.t.Helper()
	st, _, err := r.m.Command(1, action, value)
	if err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
	return st
}

func trackOf(url string) string {
	_, rest, _ := strings.Cut(url, "/tracks/")
	id, _, _ := strings.Cut(rest, "/")
	return id
}
