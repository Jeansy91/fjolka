package cast

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLaunchAndLoad(t *testing.T) {
	r := newRig(t, nil)
	st := r.play(1, items(3), 0)
	if st.DeviceName != "Wohnzimmer" || st.Status != statusConnecting {
		t.Errorf("first state = %+v", st)
	}
	st = r.playing(0)
	v := r.f.view()
	if len(v.Launched) != 1 || v.Launched[0] != DefaultAppID || len(v.Loads) != 1 {
		t.Fatalf("device = %+v", v)
	}
	l := v.Loads[0]
	if l.URL != "https://fjolka.example/api/cast/token1/tracks/1/stream" || l.ContentType != "audio/flac" || !l.Autoplay {
		t.Errorf("load = %+v", l)
	}
	m := l.Meta
	if m.MetadataType != 3 || m.Title != "Song 1" || m.Artist != "Artist" || m.AlbumName != "Album" || m.AlbumArtist != "Various" ||
		len(m.Images) != 1 || m.Images[0].URL != "https://fjolka.example/api/cast/token1/albums/7/cover?size=512&v=3" {
		t.Errorf("metadata = %+v", m)
	}
	if st.Duration != 200 || st.Volume != 0.5 || st.Context != "album:7" {
		t.Errorf("state = %+v", st)
	}
	r.clock.add(10 * time.Second)
	if st = r.m.State(1, true); st.Position != 10 || len(st.Items) != 3 {
		t.Errorf("extrapolated = %+v", st)
	}
	if r.m.State(2, true) != nil {
		t.Error("another person sees the session")
	}
	d, state, err := r.m.Devices(context.Background(), false, false)
	if err != nil || state != "ok" || len(d) != 1 || !d[0].InUse || d[0].Host != "" {
		t.Errorf("devices = %+v %s %v", d, state, err)
	}
	if st, last, err := r.m.Command(1, "stop", 0); st != nil || err != nil || last == nil || last.TrackID != 1 || last.Index != 0 ||
		last.Position != 10 || last.ListenedMS != 10_000 || !last.Playing || last.StartedAt != "2026-01-01T12:00:00.000Z" {
		t.Errorf("stop = %v %+v %v", st, last, err)
	}
	if p := r.plays.all(); len(p) != 1 || p[0].PlayedMS != 10_000 {
		t.Errorf("plays = %+v", p)
	}
	r.wait("stop", func() bool { return r.f.view().Stops == 1 })
	if r.m.State(1, false) != nil {
		t.Error("session still there")
	}
	if d, _, _ := r.m.Devices(context.Background(), false, true); d[0].InUse || d[0].Host != "127.0.0.1" {
		t.Errorf("devices = %+v", d)
	}
}

func TestAutoAdvanceRecordsPlaysAndSkipsOnce(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(3), 0)
	r.playing(0)
	r.clock.add(200 * time.Second)
	r.f.finish("FINISHED", 1)
	r.playing(1)
	// The old event again, for the media session that is gone.
	r.f.each(func(c net.Conn) {
		f := r.f
		f.send(c, f.transport, nsMedia, map[string]any{"type": "MEDIA_STATUS", "status": []map[string]any{{"mediaSessionId": 1, "playerState": "IDLE", "idleReason": "FINISHED"}}})
	})
	r.sync(0.3)
	if st := r.m.State(1, false); st.Index != 1 || len(r.f.view().Loads) != 2 {
		t.Fatalf("skipped twice: %+v", st)
	}
	p := r.plays.all()
	if len(p) != 1 || p[0].TrackID != 1 || p[0].PlayedMS != 200_000 || p[0].Skipped || p[0].Context != "album:7" || p[0].DurationMS != 200_000 {
		t.Fatalf("plays = %+v", p)
	}
	r.clock.add(30 * time.Second)
	r.f.finish("FINISHED", 2)
	r.playing(2)
	r.f.finish("FINISHED", 1) // nothing listened: not recorded
	st := r.waitState("ended", func(s *State) bool { return s.Status == statusEnded })
	if st.Index != 2 || st.Position != 200 {
		t.Errorf("ended = %+v", st)
	}
	if n := len(r.plays.all()); n != 2 {
		t.Errorf("%d plays", n)
	}
	r.command("play", 0)
	r.playing(2)
}

func TestEndedSessionCloses(t *testing.T) {
	r := newRig(t, func(o *Options, _ *fake) { o.Timing.Linger = 20 * time.Millisecond })
	r.play(1, items(1), 0)
	r.playing(0)
	r.f.finish("FINISHED", 1)
	r.wait("closed", func() bool { return r.m.State(1, false) == nil && r.f.view().Stops == 1 })
}

func TestErrorTranscodesThenSkips(t *testing.T) {
	r := newRig(t, func(_ *Options, f *fake) {
		f.failLoad = func(u string) bool { return trackOf(u) == "1" }
	})
	r.play(1, items(3), 0)
	r.playing(1)
	l := r.f.view().Loads
	if len(l) != 3 || strings.Contains(l[0].URL, "format=") || !strings.Contains(l[1].URL, "/tracks/1/stream?bitrate=320&format=mp3") ||
		l[1].ContentType != "audio/mpeg" || trackOf(l[2].URL) != "2" {
		t.Fatalf("loads = %+v", l)
	}
	// An error while playing does the same.
	r.f.finish("ERROR", 2)
	r.waitState("retry", func(s *State) bool { return s.Status == statusPlaying && len(r.f.view().Loads) == 4 })
	if u := r.f.view().Loads[3].URL; trackOf(u) != "2" || !strings.Contains(u, "format=mp3") {
		t.Errorf("retry = %s", u)
	}
}

func TestThreeFailuresEndPlayback(t *testing.T) {
	r := newRig(t, func(_ *Options, f *fake) { f.failLoad = func(string) bool { return true } })
	r.play(1, items(6), 0)
	st := r.waitState("error", func(s *State) bool { return s.Status == statusError })
	if st.Error != errPlayback || st.Index != 2 || len(r.f.view().Loads) != 6 {
		t.Errorf("state = %+v, %d loads", st, len(r.f.view().Loads))
	}
	d, _, _ := r.m.Devices(context.Background(), false, false)
	if d[0].InUse {
		t.Error("a failed session keeps the device")
	}
	// A new start replaces it.
	r.f.mu.Lock()
	r.f.failLoad = nil
	r.f.mu.Unlock()
	r.play(1, items(6), 3)
	r.playing(3)
}

func TestPauseSeekVolumeAndSkipping(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(3), 0)
	r.playing(0)
	r.clock.add(20 * time.Second)
	if st := r.command("pause", 0); st.Status != statusPaused || st.Position != 20 {
		t.Errorf("pause = %+v", st)
	}
	r.clock.add(time.Hour) // paused time doesn't count
	if st := r.command("seek", 150); st.Position != 150 {
		t.Errorf("seek = %+v", st)
	}
	r.command("play", 0)
	r.wait("play", func() bool { return slices.Contains(r.f.view().Commands, "PLAY") })
	r.sync(0.4)
	if v := r.f.view(); v.Time != 150 || len(v.Loads) != 1 {
		t.Errorf("device = %+v", v)
	}
	r.clock.add(5 * time.Second)
	r.command("volume", 0.8)
	r.wait("volume", func() bool { return r.f.view().Volume == 0.8 })

	// Previous restarts after 3 seconds, else goes back.
	r.command("next", 0)
	r.playing(1)
	p := r.plays.all()
	if len(p) != 1 || p[0].PlayedMS != 25_000 || !p[0].Skipped {
		t.Fatalf("plays = %+v", p)
	}
	r.clock.add(10 * time.Second)
	if st := r.command("previous", 0); st.Index != 1 || st.Position != 0 {
		t.Errorf("restart = %+v", st)
	}
	r.command("previous", 0)
	r.playing(0)
	r.command("jump", 2)
	r.playing(2)
	// Next at the end shows the last song again, paused (like the web player).
	r.command("next", 0)
	st := r.waitState("paused", func(s *State) bool { return s.Status == statusPaused })
	if st.Index != 2 || st.Position != 0 {
		t.Errorf("end = %+v", st)
	}
	for _, c := range []struct {
		action string
		value  float64
	}{{"jump", 3}, {"jump", 1.5}, {"volume", 2}, {"dance", 0}} {
		if _, _, err := r.m.Command(1, c.action, c.value); !errors.Is(err, ErrBadCommand) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, _, err := r.m.Command(2, "stop", 0); !errors.Is(err, ErrNoSession) {
		t.Errorf("other person: %v", err)
	}
}

func TestFixedVolume(t *testing.T) {
	r := newRig(t, func(_ *Options, f *fake) { f.controlType = "fixed" })
	r.play(1, items(1), 0)
	// Asked for before the device said that its volume is fixed: dropped.
	r.command("volume", 0.9)
	r.playing(0)
	st := r.command("volume", 0.8)
	if !st.VolumeFixed || st.Volume != 0.5 {
		t.Errorf("state = %+v", st)
	}
	// Once the pause has arrived, so would have a volume sent before it.
	r.command("pause", 0)
	r.wait("pause", func() bool { return r.f.view().State == "PAUSED" })
	if v := r.f.view(); v.VolumeSets != 0 || v.Volume != 0.5 {
		t.Errorf("device = %+v", v)
	}
}

func TestAdjustableVolume(t *testing.T) {
	for _, controlType := range []string{"", "attenuation", "master"} {
		r := newRig(t, func(_ *Options, f *fake) { f.controlType = controlType })
		r.play(1, items(1), 0)
		r.playing(0)
		if st := r.command("volume", 0.8); st.VolumeFixed || st.Volume != 0.8 {
			t.Errorf("%q: state = %+v", controlType, st)
		}
		r.wait("volume", func() bool { return r.f.view().Volume == 0.8 })
	}
}

func TestPauseOnTheDevice(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(1), 0)
	r.playing(0)
	r.clock.add(4 * time.Second)
	r.f.each(func(c net.Conn) {
		r.f.state, r.f.time = "PAUSED", 4
		r.f.mediaStatusMsg(c, 0)
	})
	r.waitState("paused", func(s *State) bool { return s.Status == statusPaused && s.Position == 4 })
}

func TestTranscodeSeekReloads(t *testing.T) {
	r := newRig(t, nil)
	it := items(1)
	it[0].Track.Format = "alac"
	r.play(1, it, 0)
	r.playing(0)
	r.command("seek", 90)
	r.waitState("reload", func(s *State) bool { return s.Status == statusPlaying && len(r.f.view().Loads) == 2 })
	l := r.f.view().Loads[1]
	if !strings.Contains(l.URL, "start=90.0") || l.CurrentTime != 0 {
		t.Errorf("load = %+v", l)
	}
	if st := r.m.State(1, false); st.Position != 90 {
		t.Errorf("position = %v", st.Position)
	}
}

func TestQueueReplace(t *testing.T) {
	r := newRig(t, nil)
	all := items(4)
	st := r.play(1, all, 1)
	r.playing(1)
	if _, err := r.m.ReplaceQueue(1, all, 0, st.QueueVersion+1); !errors.Is(err, ErrStale) {
		t.Errorf("stale: %v", err)
	}
	// The current key stays: nothing is interrupted.
	next, err := r.m.ReplaceQueue(1, []Item{all[3], all[0], all[1]}, 0, st.QueueVersion)
	if err != nil || next.Index != 2 || next.Status != statusPlaying || next.QueueVersion <= st.QueueVersion || len(r.f.view().Loads) != 1 {
		t.Fatalf("replace = %+v %v", next, err)
	}
	if _, err := r.m.ReplaceQueue(1, all, 0, st.QueueVersion); !errors.Is(err, ErrStale) {
		t.Errorf("old version: %v", err)
	}
	// It is gone: the song at index plays.
	if _, err := r.m.ReplaceQueue(1, []Item{all[2], all[3]}, 1, next.QueueVersion); err != nil {
		t.Fatal(err)
	}
	r.playing(1)
	if u := r.f.view().Loads[1].URL; trackOf(u) != "4" {
		t.Errorf("load = %s", u)
	}
}

func TestTakeover(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(2), 0)
	r.playing(0)
	r.clock.add(15 * time.Second)
	r.f.takeover("YOUTUBE1")
	r.wait("gone", func() bool { return r.m.State(1, false) == nil })
	if v := r.f.view(); v.Stops != 0 || v.AppID != "YOUTUBE1" {
		t.Errorf("the other app was stopped: %+v", v)
	}
	if p := r.plays.all(); len(p) != 1 || p[0].PlayedMS != 15_000 {
		t.Errorf("plays = %+v", p)
	}
}

func TestInterrupted(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(2), 0)
	r.playing(0)
	r.f.finish("INTERRUPTED", 1)
	r.wait("gone", func() bool { return r.m.State(1, false) == nil })
	if r.f.view().Stops != 0 {
		t.Error("stopped somebody else's app")
	}
}

func TestSessionPerPersonAndDevice(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(2), 0)
	r.playing(0)
	r.clock.add(12 * time.Second)
	// Another person takes the device.
	r.play(2, items(2), 1)
	r.wait("second", func() bool { s := r.m.State(2, false); return s != nil && s.Status == statusPlaying })
	if r.m.State(1, false) != nil || r.f.view().Stops != 0 {
		t.Error("first session should be replaced without stopping the app")
	}
	if p := r.plays.all(); len(p) != 1 || p[0].PlayedMS != 12_000 {
		t.Errorf("plays = %+v", p)
	}
	// The same person again: one session, the same connection.
	before := r.f.view().Accepts
	r.play(2, items(3), 2)
	r.wait("again", func() bool { s := r.m.State(2, false); return s.Status == statusPlaying && s.Index == 2 })
	if r.f.view().Accepts != before {
		t.Error("reconnected for the same device")
	}
}

func TestReconnect(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(2), 0)
	r.playing(0)
	r.clock.add(10 * time.Second)
	r.f.mu.Lock()
	r.f.time = 10
	r.f.mu.Unlock()
	r.f.drop()
	r.wait("second connection", func() bool { return r.f.view().Accepts == 2 })
	r.playing(0)
	v := r.f.view()
	if len(v.Loads) != 1 || len(v.Launched) != 1 {
		t.Errorf("rejoin must not load again: %+v", v)
	}
	// The new connection works.
	r.command("pause", 0)
	r.wait("pause", func() bool { return r.f.view().State == "PAUSED" })
}

func TestHeartbeatAndUnreachable(t *testing.T) {
	r := newRig(t, func(o *Options, _ *fake) {
		o.Timing.Dead = 200 * time.Millisecond
		o.Timing.Ping = 20 * time.Millisecond
	})
	r.play(1, items(1), 0)
	r.playing(0)
	// The pings keep the connection alive beyond the dead time.
	end := time.Now().Add(400 * time.Millisecond)
	r.wait("time", func() bool { return time.Now().After(end) })
	if r.f.view().Accepts != 1 {
		t.Error("connection dropped although the device answers")
	}
	_ = r.f.ln.Close()
	r.f.drop()
	st := r.waitState("lost", func(s *State) bool { return s.Status == statusError })
	if st.Error != errLost {
		t.Errorf("error = %q", st.Error)
	}
}

func TestOwnReceiver(t *testing.T) {
	for _, c := range []struct {
		refuse string
		want   []string
	}{
		{"", []string{"1234ABCD"}},
		{"1234ABCD", []string{"1234ABCD", DefaultAppID}},
	} {
		r := newRig(t, func(o *Options, f *fake) {
			o.AppID = func(context.Context) (string, error) { return "1234ABCD", nil }
			f.refuse = c.refuse
		})
		r.play(1, items(1), 0)
		r.playing(0)
		if got := r.f.view().Launched; strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("launched %v, want %v", got, c.want)
		}
	}
}

func TestLaunchFails(t *testing.T) {
	r := newRig(t, func(_ *Options, f *fake) { f.refuse = DefaultAppID })
	r.play(1, items(1), 0)
	st := r.waitState("error", func(s *State) bool { return s.Status == statusError })
	if st.Error != errLaunch {
		t.Errorf("error = %q", st.Error)
	}
}

func TestShutdownRecords(t *testing.T) {
	r := newRig(t, nil)
	r.play(1, items(1), 0)
	r.playing(0)
	r.clock.add(5 * time.Second)
	r.m.Close()
	if p := r.plays.all(); len(p) != 1 || p[0].PlayedMS != 5000 {
		t.Errorf("plays = %+v", p)
	}
}

func TestHandover(t *testing.T) {
	r := newRig(t, nil)
	const started = "2026-01-01T11:59:00.123456Z"
	req := PlayRequest{DeviceID: "fake", Items: items(2), Position: 40, Play: true, Quality: "original", Base: "https://fjolka.example",
		StartedAt: started, Listened: 40 * time.Second}
	start := func() *State {
		t.Helper()
		st, err := r.m.Play(context.Background(), 1, req)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := start(); st.StartedAt != started || st.ListenedMS != 40_000 {
		t.Errorf("start = %+v", st)
	}
	r.playing(0)
	r.clock.add(5 * time.Second)
	if st := r.m.State(1, false); st.ListenedMS != 45_000 {
		t.Errorf("listened = %d", st.ListenedMS)
	}
	// The same request again must not count anything twice.
	if st := start(); st.ListenedMS != 45_000 {
		t.Errorf("repeated = %+v", st)
	}
	r.playing(0)
	// Back to the browser: the client records it, not the server.
	_, last, err := r.m.Command(1, "stop", 1)
	if err != nil || last.StartedAt != started || last.ListenedMS != 45_000 || !last.Playing {
		t.Fatalf("stop = %+v %v", last, err)
	}
	if p := r.plays.all(); len(p) != 0 {
		t.Fatalf("plays = %+v", p)
	}
	// And to the server again, which then records the sum.
	req.Listened = 50 * time.Second
	start()
	r.playing(0)
	r.clock.add(150 * time.Second)
	r.f.finish("FINISHED", 1)
	r.playing(1)
	p := r.plays.all()
	want, _ := time.Parse(time.RFC3339Nano, started)
	if len(p) != 1 || p[0].PlayedMS != 200_000 || !p[0].StartedAt.Equal(want) {
		t.Fatalf("plays = %+v", p)
	}
	if st := r.m.State(1, false); st.ListenedMS != 0 || st.StartedAt == started {
		t.Errorf("next song = %+v", st)
	}
}
