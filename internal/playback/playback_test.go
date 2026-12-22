package playback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func newService(t *testing.T) (*Service, int64) {
	t.Helper()
	pool := testdb.New(t)
	u, err := auth.New(pool).CreateUser(context.Background(), "jens", "", "correct horse", auth.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, library.New(pool))
	s.SetGrace(20 * time.Millisecond)
	return s, u.ID
}

func update() Update {
	return Update{Name: "Edge · Android", Kind: "phone", Tab: "tab-00001"}
}

func pending(st *Stream) bool {
	select {
	case <-st.Changed():
		return true
	default:
		return false
	}
}

func TestExtrapolate(t *testing.T) {
	now := time.Now()
	then := now.Add(-10 * time.Second)
	for _, c := range []struct {
		playing  bool
		duration int
		want     int64
	}{{true, 0, 11000}, {false, 0, 1000}, {true, 5000, 5000}} {
		if got := extrapolate(1000, c.playing, then, now, c.duration); got != c.want {
			t.Errorf("extrapolate(%v, %d) = %d, want %d", c.playing, c.duration, got, c.want)
		}
	}
}

func TestCleanName(t *testing.T) {
	if got := cleanName("  Küche\x00\n\u0085 "); got != "Küche" {
		t.Errorf("got %q", got)
	}
	if got := cleanName(strings.Repeat("ä", 70)); got != strings.Repeat("ä", 60) {
		t.Errorf("got %q", got)
	}
}

func TestPutKeepAndNotify(t *testing.T) {
	s, user := newService(t)
	ctx := context.Background()
	st, err := s.Subscribe(ctx, user, "watcher-1", "tab-00001")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	put := func(u Update, want bool) {
		t.Helper()
		pending(st)
		if err := s.Put(ctx, user, "device-01", u); err != nil {
			t.Fatal(err)
		}
		if got := pending(st); got != want {
			t.Errorf("notified = %v, want %v (%+v)", got, want, u.State)
		}
	}
	state := func(playing bool, pos int64, length int) *State {
		return &State{Progress: json.RawMessage(`{"i":1}`), Playing: playing, PositionMS: pos, QueueLength: length}
	}
	u := update()
	put(u, true) // new
	put(u, false)
	u.Queue = json.RawMessage(`{"q":[1]}`)
	u.State = state(true, 1000, 1)
	put(u, true)
	u.Queue = nil
	u.State = state(true, 2000, 1)
	put(u, false) // plain tick
	u.State = state(true, 60000, 1)
	put(u, true) // jump
	u.State = state(false, 60000, 1)
	put(u, true)
	u.State = state(false, 60000, 2)
	put(u, true)
	u.State = nil
	put(u, false)
	other := update()
	other.Tab = "tab-00002" // a second tab only registers: the owner stays
	put(other, false)

	got, err := s.State(ctx, user, "device-01")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Queue) != `{"q": [1]}` || string(got.Progress) != `{"i": 1}` || got.PositionMS != 60000 || got.Device.QueueLength != 2 || got.Device.Tab != "tab-00001" {
		t.Errorf("state = %s %s %+v", got.Queue, got.Progress, got)
	}

	// A zero character can't be stored in jsonb: a bad request, not a failure.
	u.Queue = json.RawMessage(`{"q":"\u0000"}`)
	if err := s.Put(ctx, user, "device-01", u); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("zero character: %v", err)
	}
}

func TestPrune(t *testing.T) {
	s, user := newService(t)
	ctx := context.Background()
	add := func(i int) {
		t.Helper()
		if err := s.Put(ctx, user, fmt.Sprintf("device-%02d", i), update()); err != nil {
			t.Fatal(err)
		}
	}
	for i := range maxDevices {
		add(i)
	}
	// device-00 is the oldest but online; device-01 is the oldest offline one.
	st, err := s.Subscribe(ctx, user, "device-00", "tab-00001")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := s.pool.Exec(ctx, `UPDATE playback_devices SET last_seen = now() - interval '2 days' WHERE device_id = 'device-00'`); err != nil {
		t.Fatal(err)
	}
	add(maxDevices)
	ids := func() map[string]bool {
		t.Helper()
		ds, err := s.Devices(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, d := range ds {
			m[d.ID] = true
		}
		return m
	}
	if m := ids(); len(m) != maxDevices || !m["device-00"] || m["device-01"] || !m["device-20"] {
		t.Fatalf("after limit: %v", m)
	}
	// Old devices go when a new one appears.
	if _, err := s.pool.Exec(ctx, `UPDATE playback_devices SET last_seen = now() - interval '91 days' WHERE device_id IN ('device-05', 'device-06')`); err != nil {
		t.Fatal(err)
	}
	add(21)
	if m := ids(); len(m) != maxDevices-1 || m["device-05"] || m["device-06"] {
		t.Fatalf("after age: %v", m)
	}
}

func TestStreams(t *testing.T) {
	s, user := newService(t)
	ctx := context.Background()
	if err := s.Put(ctx, user, "device-01", update()); err != nil {
		t.Fatal(err)
	}
	watcher, err := s.Subscribe(ctx, user, "watcher-1", "tab-00001")
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	slow, err := s.Subscribe(ctx, user, "device-01", "tab-00001")
	if err != nil {
		t.Fatal(err)
	}
	pause := Command{Action: "pause"}
	for range commandBuffer {
		if err := s.Send(ctx, user, "device-01", pause); err != nil {
			t.Fatal(err)
		}
	}
	pending(watcher)
	// The buffer is full: the slow stream is dropped instead of blocking.
	if err := s.Send(ctx, user, "device-01", pause); !errors.Is(err, ErrOffline) {
		t.Fatalf("overflow: %v", err)
	}
	select {
	case <-slow.Closed():
	default:
		t.Fatal("slow stream not closed")
	}
	// Still online during the grace period, then the others are told.
	if !s.hub.online(user)["device-01"] {
		t.Error("offline before the grace period ended")
	}
	select {
	case <-watcher.Changed():
	case <-time.After(5 * time.Second):
		t.Fatal("no change after the grace period")
	}
	if s.hub.online(user)["device-01"] {
		t.Error("still online")
	}
	slow.Close() // again is fine

	for range maxStreams - 1 {
		st, err := s.Subscribe(ctx, user, "device-02", "tab-00001")
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
	}
	if _, err := s.Subscribe(ctx, user, "device-02", "tab-00001"); !errors.Is(err, ErrTooManyStreams) {
		t.Errorf("limit: %v", err)
	}
}

func TestCommandGoesToOneStream(t *testing.T) {
	s, user := newService(t)
	ctx := context.Background()
	if err := s.Put(ctx, user, "device-01", update()); err != nil { // owner: tab-00001
		t.Fatal(err)
	}
	open := func(tab string) *Stream {
		t.Helper()
		st, err := s.Subscribe(ctx, user, "device-01", tab)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		return st
	}
	owner, older, newer := open("tab-00001"), open("tab-00002"), open("tab-00003")
	send := func(want *Stream) {
		t.Helper()
		if err := s.Send(ctx, user, "device-01", Command{Action: "next"}); err != nil {
			t.Fatal(err)
		}
		for _, st := range []*Stream{owner, older, newer} {
			got := 0
			for len(st.Commands()) > 0 {
				<-st.Commands()
				got++
			}
			if wanted := map[bool]int{true: 1}[st == want]; got != wanted {
				t.Errorf("stream of %s got %d commands, want %d", st.tab, got, wanted)
			}
		}
	}
	// A pause may say who took over; other commands carry no sender.
	for action, want := range map[string]string{"pause": "device-02", "next": ""} {
		if err := s.Send(ctx, user, "device-01", Command{Action: action, From: "device-02"}); err != nil {
			t.Fatal(err)
		}
		if c := <-owner.Commands(); c.From != want {
			t.Errorf("%s from = %q, want %q", action, c.From, want)
		}
	}
	send(owner)
	owner.Close()
	send(newer)
	newer.Close()
	send(older)
}
