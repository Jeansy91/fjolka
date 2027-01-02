package cast_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicassistant"
	"github.com/jeansy91/fjolka/internal/musicassistant/matest"
)

const (
	device = "ma-p1"
	settle = 300 * time.Millisecond
)

type rig struct {
	cast.HubRig
	t  *testing.T
	ma *matest.Server
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ma := matest.New(t, "p1", "p2")
	hub := musicassistant.NewHub(ma.URL, matest.Token, matest.Instance)
	r := cast.NewHubRig(t, func(o *cast.Options) {
		o.Hub = func(context.Context) (cast.Hub, error) { return hub, nil }
		o.Tracks = func(_ context.Context, _ int64, ids []int64) ([]library.Track, error) {
			var out []library.Track
			for _, it := range cast.SampleItems(20) {
				if slices.Contains(ids, it.Track.ID) {
					out = append(out, it.Track)
				}
			}
			return out, nil
		}
		ms := time.Millisecond
		o.Timing.HubPoll, o.Timing.HubSlow, o.Timing.HubPlayer = 10*ms, 15*ms, 20*ms
		o.Timing.HubCheck, o.Timing.HubSettle, o.Timing.HubSync = 30*ms, settle, 20*ms
		o.Timing.HubListAge, o.Timing.HubEndWait = ms, 300*ms
		o.Timing.HubReconnect = []time.Duration{5 * ms, 10 * ms, 20 * ms, 40 * ms, 80 * ms, 160 * ms, 320 * ms}
	})
	return &rig{HubRig: r, t: t, ma: ma}
}

func request(items []cast.Item, index int) cast.PlayRequest {
	return cast.PlayRequest{DeviceID: device, Items: items, Index: index, Play: true, Quality: "original", Context: "album:7"}
}

func (r *rig) play(user int64, req cast.PlayRequest) *cast.State {
	r.t.Helper()
	st, err := r.Manager.Play(context.Background(), user, req)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

func (r *rig) wait(what string, cond func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s; state %+v, queue %+v, log %v", what, r.Manager.State(1, true), r.ma.View("p1"), r.ma.Commands())
		}
		time.Sleep(time.Millisecond)
	}
}

func (r *rig) state(what string, cond func(*cast.State) bool) *cast.State {
	r.t.Helper()
	var st *cast.State
	r.wait(what, func() bool {
		st = r.Manager.State(1, true)
		return st != nil && cond(st)
	})
	return st
}

func (r *rig) playing(index int) *cast.State {
	r.t.Helper()
	// Once MA plays the song too, and the state says so.
	return r.state("playing", func(s *cast.State) bool {
		p := r.ma.View("p1")
		return s.Status == "playing" && s.Index == index && p.State == "playing" && p.Current >= 0 &&
			p.Items[p.Current].Track == s.Items[index].Track.ID
	})
}

// settled gives the session time to see the queue as it is.
func (r *rig) settled() { time.Sleep(100 * time.Millisecond) }

func (r *rig) command(action string, value float64) *cast.State {
	r.t.Helper()
	st, _, err := r.Manager.Command(1, action, value)
	if err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
	return st
}

func ids(st *cast.State) (out []int64) {
	for _, it := range st.Items {
		out = append(out, it.Track.ID)
	}
	return out
}

func keys(st *cast.State) string {
	var out []string
	for _, it := range st.Items {
		out = append(out, string(it.Key))
	}
	return strings.Join(out, ",")
}

func TestStartAdvanceAndEnd(t *testing.T) {
	r := newRig(t)
	st := r.play(1, request(cast.SampleItems(3), 1))
	if st.Status != "connecting" || st.Via != "music-assistant" || st.DeviceName != "Player p1" || st.Volume != 0.4 {
		t.Errorf("first state = %+v", st)
	}
	r.playing(1)
	if p := r.ma.View("p1"); !slices.Equal(p.Tracks(), []int64{1, 2, 3}) {
		t.Fatalf("queue = %v", p.Tracks())
	}
	want := []string{"player_queues/clear", "player_queues/repeat", "player_queues/autoplay", "player_queues/play_media", "player_queues/play_index"}
	if got := r.ma.Commands(); !slices.Equal(got, want) {
		t.Errorf("commands = %v", got)
	}
	r.Advance(200 * time.Second)
	r.ma.Advance("p1")
	r.playing(2)
	r.settled()
	p := r.Plays()
	if len(p) != 1 || p[0].TrackID != 2 || p[0].PlayedMS != 200_000 || p[0].Skipped || p[0].Context != "album:7" {
		t.Fatalf("plays = %+v", p)
	}
	r.Advance(190 * time.Second)
	r.ma.Advance("p1") // past the last song
	st = r.state("ended", func(s *cast.State) bool { return s.Status == "ended" })
	r.settled()
	if p = r.Plays(); st.Index != 2 || st.Position != 200 || len(p) != 2 || p[1].TrackID != 3 || p[1].Skipped {
		t.Errorf("ended = %+v, plays %+v", st, p)
	}
	r.command("play", 0)
	r.playing(2)
}

func TestCommands(t *testing.T) {
	r := newRig(t)
	r.play(1, request(cast.SampleItems(3), 0))
	r.playing(0)
	r.Advance(20 * time.Second)
	if st := r.command("pause", 0); st.Status != "paused" {
		t.Errorf("pause = %+v", st)
	}
	r.wait("paused", func() bool { return r.ma.View("p1").State == "paused" })
	r.Advance(time.Hour)
	if st := r.command("seek", 150.7); st.Position != 150.7 {
		t.Errorf("seek = %+v", st)
	}
	r.wait("seek", func() bool { return r.ma.View("p1").Elapsed == 150 })
	r.command("play", 0)
	r.playing(0)
	r.Advance(5 * time.Second)
	r.command("volume", 0.8)
	r.wait("volume", func() bool {
		var v any
		r.ma.Do(func() { v = r.ma.Player("p1").Info["volume_level"] })
		return v == 80
	})
	r.command("next", 0)
	r.playing(1)
	if p := r.Plays(); len(p) != 1 || p[0].PlayedMS != 25_000 || !p[0].Skipped {
		t.Fatalf("plays = %+v", p)
	}
	r.command("previous", 0) // at the start: the one before
	r.playing(0)
	r.command("jump", 2)
	r.playing(2)
	r.command("next", 0) // on the last song: shown again, paused
	st := r.state("paused", func(s *cast.State) bool { return s.Status == "paused" && r.ma.View("p1").State == "idle" })
	if st.Index != 2 || st.Position != 0 {
		t.Errorf("end = %+v", st)
	}
	r.command("seek", 30)
	r.command("play", 0)
	r.playing(2)
	if e := r.ma.View("p1").Elapsed; e != 30 {
		t.Errorf("elapsed = %v", e)
	}
	// Stopped in Music Assistant: paused there; "play" goes on from where it was.
	r.ma.Do(func() { p := r.ma.Player("p1"); p.State, p.Elapsed = "idle", 0 })
	st = r.state("stopped there", func(s *cast.State) bool { return s.Status == "paused" })
	if st.Position != 30 {
		t.Errorf("stopped = %+v", st)
	}
	r.command("play", 0)
	r.playing(2)
	if e := r.ma.View("p1").Elapsed; e != 30 {
		t.Errorf("elapsed = %v", e)
	}
	_, last, err := r.Manager.Command(1, "stop", 0)
	if err != nil || last == nil || last.Index != 2 || !last.Playing {
		t.Fatalf("stop = %+v %v", last, err)
	}
	r.wait("stop", func() bool { return r.ma.View("p1").State == "idle" })
	if r.Manager.State(1, false) != nil {
		t.Error("session still there")
	}
}

func TestLoadOnly(t *testing.T) {
	r := newRig(t)
	req := request(cast.SampleItems(3), 1)
	req.Play, req.Position = false, 40
	r.play(1, req)
	st := r.state("loaded", func(s *cast.State) bool { return s.Status == "paused" })
	r.settled()
	if slices.Contains(r.ma.Commands(), "player_queues/play_index") || st.Position != 40 {
		t.Fatalf("state = %+v, %v", st, r.ma.Commands())
	}
	r.command("play", 0)
	r.playing(1)
	if e := r.ma.View("p1").Elapsed; e != 40 {
		t.Errorf("elapsed = %v", e)
	}
}

func TestSongsLeftOut(t *testing.T) {
	r := newRig(t)
	r.ma.Do(func() { r.ma.Unplayable[2] = true })
	r.play(1, request(cast.SampleItems(4), 1))
	r.playing(2)
	r.command("previous", 0)
	r.playing(0)
	r.command("next", 0)
	r.playing(2)
	r.ma.Do(func() { r.ma.Unplayable = map[int64]bool{1: true, 2: true, 3: true, 4: true} })
	r.play(1, request(cast.SampleItems(4), 0))
	st := r.state("error", func(s *cast.State) bool { return s.Status == "error" })
	if st.Error != "playback_failed" {
		t.Errorf("error = %q", st.Error)
	}
}

func TestEditInFjolka(t *testing.T) {
	r := newRig(t)
	all := cast.SampleItems(6)
	st := r.play(1, request(all[:4], 1))
	r.playing(1)
	// Only what follows changes: the current song plays on.
	st, err := r.Manager.ReplaceQueue(1, []cast.Item{all[0], all[1], all[4]}, 1, st.QueueVersion)
	if err != nil {
		t.Fatal(err)
	}
	st, err = r.Manager.ReplaceQueue(1, []cast.Item{all[0], all[1], all[5], all[3]}, 1, st.QueueVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.wait("sent", func() bool { return slices.Equal(r.ma.View("p1").Tracks(), []int64{1, 2, 6, 4}) })
	r.settled()
	now := r.playing(1)
	if now.QueueVersion != st.QueueVersion || keys(now) != "100,101,105,103" {
		t.Errorf("state = %+v %s", now, keys(now))
	}
	plays := func() int {
		n := 0
		for _, c := range r.ma.Commands() {
			if c == "player_queues/play_index" {
				n++
			}
		}
		return n
	}
	if plays() != 1 {
		t.Errorf("restarted: %v", r.ma.Commands())
	}
	// Nothing after the current song.
	_, err = r.Manager.ReplaceQueue(1, []cast.Item{all[0], all[1]}, 1, st.QueueVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.wait("deleted", func() bool { return slices.Equal(r.ma.View("p1").Tracks(), []int64{1, 2}) })
	r.settled()
	// Only what comes before changes: nothing to send.
	r.command("next", 0)
	r.state("paused", func(s *cast.State) bool { return s.Status == "paused" })
	r.command("play", 0)
	r.playing(1)
	before := len(r.ma.Commands())
	_, err = r.Manager.ReplaceQueue(1, []cast.Item{all[2], all[1]}, 1, r.Manager.State(1, false).QueueVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.settled()
	if n := len(r.ma.Commands()); n != before {
		t.Errorf("sent %v", r.ma.Commands()[before:])
	}
	r.command("previous", 0) // a song MA doesn't have there: the queue is sent again
	r.playing(0)
	if got := r.ma.View("p1").Tracks(); !slices.Equal(got, []int64{3, 2}) {
		t.Errorf("queue = %v", got)
	}
	// The current song goes: the one at the index plays.
	if _, err = r.Manager.ReplaceQueue(1, []cast.Item{all[4], all[5]}, 1, r.Manager.State(1, false).QueueVersion); err != nil {
		t.Fatal(err)
	}
	r.playing(1)
	if got := r.ma.View("p1").Tracks(); !slices.Equal(got, []int64{5, 6}) {
		t.Errorf("queue = %v", got)
	}
}

func TestBufferedSong(t *testing.T) {
	r := newRig(t)
	r.ma.Do(func() { r.ma.Buffered = true })
	all := cast.SampleItems(4)
	st := r.play(1, request(all[:3], 0))
	r.playing(0)
	if _, err := r.Manager.ReplaceQueue(1, []cast.Item{all[0], all[3]}, 0, st.QueueVersion); err != nil {
		t.Fatal(err)
	}
	r.wait("sent", func() bool { return slices.Equal(r.ma.View("p1").Tracks(), []int64{1, 2, 4}) })
	r.settled()
	r.ma.Advance("p1")
	now := r.state("adopted", func(s *cast.State) bool { return s.Status == "playing" && s.Items[s.Index].Track.ID == 2 })
	if !slices.Equal(ids(now), []int64{1, 2, 4}) || now.Index != 1 {
		t.Errorf("state = %+v %v", now, ids(now))
	}
}

func TestEditInMusicAssistant(t *testing.T) {
	r := newRig(t)
	st := r.play(1, request(cast.SampleItems(3), 0))
	r.playing(0)
	// Added, moved and a song from elsewhere behind the current one.
	r.ma.Do(func() {
		p := r.ma.Player("p1")
		p.Items = []matest.Item{p.Items[0], p.Items[2], r.ma.NewItem(9), r.ma.NewItem(0), p.Items[1]}
	})
	now := r.state("adopted", func(s *cast.State) bool { return len(s.Items) == 4 })
	if !slices.Equal(ids(now), []int64{1, 3, 9, 2}) || keys(now) != "100,102,103,101" || now.Index != 0 || now.QueueVersion == st.QueueVersion {
		t.Errorf("state = %+v %v %s", now, ids(now), keys(now))
	}
	if _, err := r.Manager.ReplaceQueue(1, now.Items, 0, st.QueueVersion); !errors.Is(err, cast.ErrStale) {
		t.Errorf("stale: %v", err)
	}
	// The same number of songs in another order.
	r.ma.Do(func() { p := r.ma.Player("p1"); p.Items[1], p.Items[2] = p.Items[2], p.Items[1] })
	r.state("reordered", func(s *cast.State) bool { return slices.Equal(ids(s), []int64{1, 9, 3, 2}) })
	// Another song of Fjolka's, chosen there.
	r.Advance(30 * time.Second)
	r.settled()
	r.ma.Do(func() { p := r.ma.Player("p1"); p.Items, p.Current = append(p.Items, r.ma.NewItem(7)), len(p.Items) })
	now = r.state("new song", func(s *cast.State) bool { return s.Status == "playing" && s.Items[s.Index].Track.ID == 7 })
	if p := r.Plays(); now.Index != 4 || len(p) != 1 || p[0].TrackID != 1 || !p[0].Skipped {
		t.Errorf("state = %+v, plays %+v", now, p)
	}
	// A song from elsewhere ends the session and is left alone.
	r.ma.Do(func() {
		p := r.ma.Player("p1")
		p.Items, p.Current = append(p.Items, r.ma.NewItem(0)), len(p.Items)
	})
	r.wait("gone", func() bool { return r.Manager.State(1, false) == nil })
	if p := r.ma.View("p1"); p.State != "playing" || slices.Contains(r.ma.Commands(), "player_queues/stop") {
		t.Errorf("stopped: %+v", p)
	}
}

func TestTakenOver(t *testing.T) {
	for name, take := range map[string]func(s *matest.Server, p *matest.Player){
		"cleared":  func(_ *matest.Server, p *matest.Player) { p.Items, p.Current, p.State = nil, -1, "idle" },
		"replaced": func(s *matest.Server, p *matest.Player) { p.Items = []matest.Item{s.NewItem(1), s.NewItem(2)} },
		"source":   func(_ *matest.Server, p *matest.Player) { p.Info["active_source"] = "spotify" },
		"inactive": func(_ *matest.Server, p *matest.Player) { p.Active = false },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.play(1, request(cast.SampleItems(2), 0))
			r.playing(0)
			r.settled()
			r.Advance(15 * time.Second)
			r.ma.Do(func() { take(r.ma, r.ma.Player("p1")) })
			r.wait("gone", func() bool { return r.Manager.State(1, false) == nil })
			if p := r.Plays(); len(p) != 1 || p[0].PlayedMS != 15_000 {
				t.Errorf("plays = %+v", p)
			}
			if slices.Contains(r.ma.Commands(), "player_queues/stop") {
				t.Error("stopped somebody else's music")
			}
		})
	}
}

func TestReconnectAndLost(t *testing.T) {
	r := newRig(t)
	r.play(1, request(cast.SampleItems(2), 0))
	r.playing(0)
	r.ma.Do(func() { r.ma.Down = true })
	r.state("connecting", func(s *cast.State) bool { return s.Status == "connecting" })
	r.ma.Do(func() { r.ma.Down = false })
	r.playing(0)
	// A command while it is away.
	r.ma.Do(func() { r.ma.Down = true })
	r.command("jump", 1)
	r.state("connecting", func(s *cast.State) bool { return s.Status == "connecting" })
	r.ma.Do(func() { r.ma.Down = false })
	r.state("back", func(s *cast.State) bool { return s.Status == "playing" })
	r.ma.Do(func() { r.ma.Down = true })
	st := r.state("error", func(s *cast.State) bool { return s.Status == "error" })
	if st.Error != "connection_lost" {
		t.Errorf("error = %q", st.Error)
	}
}

func TestStartUnreachable(t *testing.T) {
	r := newRig(t)
	// The player is listed, but the queue can't be filled.
	r.ma.Do(func() { r.ma.Unplayable[1] = true })
	r.play(1, request(cast.SampleItems(1), 0))
	r.state("error", func(s *cast.State) bool { return s.Status == "error" && s.Error == "playback_failed" })
	r.ma.Do(func() { r.ma.Down = true })
	if _, err := r.Manager.Play(context.Background(), 2, request(cast.SampleItems(1), 0)); !errors.Is(err, cast.ErrNoDevice) {
		t.Errorf("err = %v", err)
	}
}

func TestMoveBetweenDevices(t *testing.T) {
	r := newRig(t)
	const started = "2026-01-01T11:59:00.000Z"
	req := request(cast.SampleItems(2), 0)
	req.StartedAt, req.Listened, req.Position = started, 40*time.Second, 40
	r.play(1, req)
	st := r.playing(0)
	if st.StartedAt != started || st.ListenedMS != 40_000 {
		t.Errorf("browser to MA = %+v", st)
	}
	r.Advance(10 * time.Second)
	move := func(to string) *cast.State {
		req := request(cast.SampleItems(2), 0)
		req.DeviceID, req.Position, req.Base = to, 50, "https://fjolka.example"
		return r.play(1, req)
	}
	st = move("fake")
	if st.StartedAt != started || st.ListenedMS != 50_000 || st.Via != "" {
		t.Errorf("MA to Chromecast = %+v", st)
	}
	r.wait("MA stopped", func() bool { return r.ma.View("p1").State == "idle" })
	r.wait("cast loads", func() bool { return r.CastLoads() == 1 })
	st = move(device)
	if st.StartedAt != started || st.ListenedMS < 50_000 {
		t.Errorf("Chromecast to MA = %+v", st)
	}
	r.playing(0)
	st = move("ma-p2")
	if st.StartedAt != started || st.DeviceID != "ma-p2" {
		t.Errorf("MA to MA = %+v", st)
	}
	r.wait("second player", func() bool { return r.ma.View("p2").State == "playing" && r.ma.View("p1").State == "idle" })
	if p := r.Plays(); len(p) != 0 {
		t.Errorf("recorded while moving: %+v", p)
	}
	// Another person takes the player over; it is not stopped for that.
	other := request(cast.SampleItems(3), 2)
	other.DeviceID = "ma-p2"
	r.play(2, other)
	r.wait("second person", func() bool {
		p := r.ma.View("p2")
		return p.State == "playing" && len(p.Items) == 3
	})
	if r.Manager.State(1, false) != nil {
		t.Error("the first session is still there")
	}
	devices, _, err := r.Manager.Devices(context.Background(), true, false)
	if err != nil || len(devices) != 3 || devices[0].ID != "fake" || devices[1].ID != "ma-p1" || !devices[2].InUse {
		t.Errorf("devices = %+v %v", devices, err)
	}
	r.Manager.EndHub()
	if r.Manager.State(2, false) != nil || r.ma.View("p2").State != "idle" {
		t.Error("EndHub left a session")
	}
}

func TestGroupAndFixedVolume(t *testing.T) {
	r := newRig(t)
	r.ma.Do(func() {
		r.ma.Player("p1").Info["type"] = "group"
		r.ma.Player("p1").Info["group_volume"] = 30
		r.ma.Player("p2").Info["volume_control"] = "none"
	})
	st := r.play(1, request(cast.SampleItems(1), 0))
	if st.Volume != 0.3 || st.VolumeFixed {
		t.Errorf("group = %+v", st)
	}
	r.playing(0)
	r.command("volume", 0.5)
	r.wait("group volume", func() bool { return slices.Contains(r.ma.Commands(), "players/cmd/group_volume") })
	req := request(cast.SampleItems(1), 0)
	req.DeviceID = "ma-p2"
	if st := r.play(1, req); !st.VolumeFixed {
		t.Errorf("fixed = %+v", st)
	}
	if st := r.command("volume", 0.9); st.Volume != 0.4 {
		t.Errorf("volume = %+v", st)
	}
}

func TestShutdownLeavesItPlaying(t *testing.T) {
	r := newRig(t)
	r.play(1, request(cast.SampleItems(1), 0))
	r.playing(0)
	r.Advance(5 * time.Second)
	r.Manager.Close()
	if p := r.Plays(); len(p) != 1 || p[0].PlayedMS != 5000 || slices.Contains(r.ma.Commands(), "player_queues/stop") {
		t.Errorf("plays = %+v, %v", p, r.ma.Commands())
	}
}

// oddHub answers like a hub gone wrong.
type oddHub struct {
	cast.Hub
	index bool          // a current song far beyond the queue
	stuck chan struct{} // closed once reading the queue hangs; nil reads it
}

func (h oddHub) Queue(ctx context.Context, id string) (*cast.HubQueue, error) {
	q, err := h.Hub.Queue(ctx, id)
	if q != nil && h.index {
		q.Index = math.MaxInt - 3
	}
	return q, err
}

func (h oddHub) Items(ctx context.Context, id string, limit, offset int) ([]cast.HubItem, error) {
	if h.stuck != nil {
		close(h.stuck)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return h.Hub.Items(ctx, id, limit, offset)
}

func (h oddHub) Stop(ctx context.Context, id string) error {
	if h.stuck != nil {
		time.Sleep(time.Second) // longer than EndHub waits
	}
	return h.Hub.Stop(ctx, id)
}

// hubRig is a rig whose hub is what pick returns.
func hubRig(t *testing.T, pick func(m *cast.Manager) cast.Hub) cast.HubRig {
	var r cast.HubRig
	r = cast.NewHubRig(t, func(o *cast.Options) {
		o.Hub = func(context.Context) (cast.Hub, error) { return pick(r.Manager), nil }
		o.Timing.HubPoll, o.Timing.HubCheck = 10*time.Millisecond, time.Millisecond
		o.Timing.HubEndWait = 200 * time.Millisecond
	})
	return r
}

func TestHugeCurrentIndex(t *testing.T) {
	ma := matest.New(t, "p1")
	hub := oddHub{Hub: musicassistant.NewHub(ma.URL, matest.Token, matest.Instance), index: true}
	r := &rig{HubRig: hubRig(t, func(*cast.Manager) cast.Hub { return hub }), t: t, ma: ma}
	r.play(1, request(cast.SampleItems(3), 0))
	r.playing(0)
	ma.Advance("p1")
	r.playing(1)
}

func TestEndHubDoesNotHang(t *testing.T) {
	ma := matest.New(t, "p1")
	stuck := make(chan struct{})
	hub := oddHub{Hub: musicassistant.NewHub(ma.URL, matest.Token, matest.Instance), stuck: stuck}
	r := &rig{HubRig: hubRig(t, func(*cast.Manager) cast.Hub { return hub }), t: t, ma: ma}
	r.play(1, request(cast.SampleItems(2), 0))
	<-stuck
	start := time.Now()
	r.Manager.EndHub()
	if d := time.Since(start); d > 800*time.Millisecond {
		t.Errorf("EndHub took %v", d)
	}
	if r.Manager.State(1, false) != nil {
		t.Error("session still there")
	}
}

func TestPlayAfterEndHubUsesTheNewHub(t *testing.T) {
	old, fresh := matest.New(t, "p1"), matest.New(t, "p1")
	var calls atomic.Int32
	r := &rig{HubRig: hubRig(t, func(m *cast.Manager) cast.Hub {
		if calls.Add(1) == 1 { // the hub is replaced while this one is asked
			m.EndHub()
			return musicassistant.NewHub(old.URL, matest.Token, matest.Instance)
		}
		return musicassistant.NewHub(fresh.URL, matest.Token, matest.Instance)
	}), t: t, ma: fresh}
	r.play(1, request(cast.SampleItems(1), 0))
	r.playing(0)
	if c := old.Commands(); len(c) != 0 {
		t.Errorf("the replaced hub was told %v", c)
	}
}
