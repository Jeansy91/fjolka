package acquisition

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// scanClock is the service's clock; the pauses of a scan only move it.
type scanClock struct {
	start  time.Time
	offset atomic.Int64
}

func (c *scanClock) now() time.Time          { return c.start.Add(time.Duration(c.offset.Load())) }
func (c *scanClock) advance(d time.Duration) { c.offset.Add(int64(d)) }

func newResumeEnv(t *testing.T) (*importEnv, *scanClock) {
	t.Helper()
	e := newLeftoverEnv(t)
	c := &scanClock{start: time.Now()}
	e.svc.now = c.now
	e.svc.leftovers.retry = 0 // the real pauses, passed to wait
	return e, c
}

// failOn lets the fake fail searches that contain s; "" none.
func (e *importEnv) failOn(s string) {
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	e.fake.failing = s
}

// asked counts the searches that name the title.
func (e *importEnv) asked(title string) (n int) {
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	for _, q := range e.fake.queries {
		if strings.Contains(q, title) {
			n++
		}
	}
	return n
}

func (e *importEnv) scanState(t *testing.T) (status, code string, done, total int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT status, error, done, total FROM leftover_scan`).Scan(&status, &code, &done, &total); err != nil {
		t.Error(err)
	}
	return status, code, done, total
}

func (e *importEnv) waitScan(t *testing.T) {
	t.Helper()
	e.svc.leftovers.scanMu.Lock()
	done := e.svc.leftovers.done
	e.svc.leftovers.scanMu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("scan does not end")
	}
}

func unknownAlbums(t *testing.T, e *importEnv, titles ...string) {
	t.Helper()
	for _, title := range titles {
		old(t, filepath.Join(e.dl, title), album{title: title}, ".flac", 1)
	}
}

func TestLeftoverScanWaitsForMusicBrainz(t *testing.T) {
	e, clock := newResumeEnv(t)
	old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
	e.fake.setDown(true)
	var waits []time.Duration
	e.svc.leftovers.wait = func(_ context.Context, d time.Duration) error {
		if status, code, done, _ := e.scanState(t); status != "running" || code != ErrMusicBrainzDown || done != 0 {
			t.Errorf("while waiting: %s %q %d", status, code, done)
		}
		if waits = append(waits, d); len(waits) == 8 {
			e.fake.setDown(false)
		}
		clock.advance(d)
		return nil
	}
	o := e.scanLeft(t)
	m := time.Minute
	want := []time.Duration{30 * time.Second, m, 2 * m, 4 * m, 8 * m, 15 * m, 15 * m, 15 * m}
	if !slices.Equal(waits, want) {
		t.Errorf("waits: %v", waits)
	}
	if o.Scan.Status != "done" || o.Scan.Error != "" || o.Scan.Done != 1 || o.Counts["fits"].N != 1 {
		t.Errorf("scan: %+v %+v", o.Scan, o.Counts)
	}
}

func TestLeftoverScanGivesUpAfterADay(t *testing.T) {
	e, clock := newResumeEnv(t)
	unknownAlbums(t, e, "Amnesiac", "In Rainbows")
	e.fake.setDown(true)
	start := clock.now()
	e.svc.leftovers.wait = func(_ context.Context, d time.Duration) error { clock.advance(d); return nil }
	o := e.scanLeft(t)
	if o.Scan.Status != "paused" || o.Scan.Error != ErrMusicBrainzDown || o.Scan.Done != 0 || o.Scan.Total != 2 {
		t.Errorf("scan: %+v", o.Scan)
	}
	if d := clock.now().Sub(start); d < 24*time.Hour || d > 25*time.Hour {
		t.Errorf("after %v", d)
	}
}

func TestLeftoverScanSkipsAFailingItem(t *testing.T) {
	e, clock := newResumeEnv(t)
	unknownAlbums(t, e, "Amnesiac", "In Rainbows", "The King of Limbs")
	old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
	e.failOn("Amnesiac")
	var waits []time.Duration
	e.svc.leftovers.wait = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		clock.advance(d)
		return nil
	}
	o := e.scanLeft(t)
	if o.Scan.Status != "done" || o.Scan.Error != "" || o.Scan.Done != 4 || o.Scan.Total != 4 || o.Counts["unknown"].N != 2 || o.Counts["fits"].N != 1 {
		t.Errorf("scan: %+v %+v", o.Scan, o.Counts)
	}
	// Each success starts the pause over; alone at the end it grows again.
	if n := e.asked("Amnesiac"); n != leftoverTries || len(waits) != 3 || waits[0] != 30*time.Second || waits[1] != 30*time.Second {
		t.Errorf("tries %d, waits %v", n, waits)
	}
	// A later scan takes it again.
	e.failOn("")
	if o = e.scanLeft(t); o.Counts["unknown"].N != 3 {
		t.Errorf("later: %+v", o.Counts)
	}
}

func TestLeftoverScanStopAndShutdown(t *testing.T) {
	e, _ := newResumeEnv(t)
	ctx := context.Background()
	unknownAlbums(t, e, "Amnesiac")
	e.fake.setDown(true)
	waiting := make(chan struct{}, 1)
	e.svc.leftovers.wait = func(ctx context.Context, _ time.Duration) error {
		waiting <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}

	// The admin's stop stays.
	if err := e.svc.StartLeftoverScan(ctx, ctx); err != nil {
		t.Fatal(err)
	}
	<-waiting
	e.svc.StopLeftoverScan()
	if status, code, _, _ := e.scanState(t); status != "paused" || code != "" {
		t.Errorf("stopped: %s %q", status, code)
	}
	e.svc.resumeLeftoverScan(ctx)
	if status, _, _, _ := e.scanState(t); status != "paused" {
		t.Errorf("resumed after stop: %s", status)
	}

	// A shutdown doesn't: the next start goes on.
	base, shutdown := context.WithCancel(ctx)
	if err := e.svc.StartLeftoverScan(ctx, base); err != nil {
		t.Fatal(err)
	}
	<-waiting
	shutdown()
	e.waitScan(t)
	if status, _, _, _ := e.scanState(t); status != "running" {
		t.Errorf("shut down: %s", status)
	}
	// Without online lookups it can't, and is shown as paused.
	e.svc.online = false
	e.svc.resumeLeftoverScan(ctx)
	if status, _, _, _ := e.scanState(t); status != "paused" {
		t.Errorf("offline: %s", status)
	}
	e.svc.online = true
	e.exec(t, `UPDATE leftover_scan SET status = 'running'`) // as after a kill
	e.fake.setDown(false)
	e.svc.resumeLeftoverScan(ctx)
	e.waitScan(t)
	if status, _, _, _ := e.scanState(t); status != "done" {
		t.Errorf("resumed: %s", status)
	}
}

func TestLeftoverResumedScanDoesNotAskTwice(t *testing.T) {
	e, clock := newResumeEnv(t)
	ctx := context.Background()
	unknownAlbums(t, e, "Amnesiac", "In Rainbows")
	e.failOn("In Rainbows")
	e.svc.leftovers.wait = func(context.Context, time.Duration) error { return nil }
	e.scanLeft(t)
	// As the server had it: given up with one item looked up.
	e.exec(t, `UPDATE leftover_scan SET status = 'paused', error = 'musicbrainz_unavailable'`)
	e.failOn("")
	clock.advance(7 * time.Hour)
	first, second := e.asked("Amnesiac"), e.asked("In Rainbows")
	e.svc.resumeLeftoverScan(ctx)
	e.waitScan(t)
	if status, code, _, _ := e.scanState(t); status != "done" || code != "" {
		t.Errorf("resumed: %s %q", status, code)
	}
	if e.asked("Amnesiac") != first || e.asked("In Rainbows") == second {
		t.Errorf("asked %d->%d and %d->%d", first, e.asked("Amnesiac"), second, e.asked("In Rainbows"))
	}
	// A fresh scan asks again.
	clock.advance(2 * time.Hour)
	e.scanLeft(t)
	if e.asked("Amnesiac") == first {
		t.Error("a fresh scan did not ask")
	}
}

// A server that refuses every request a few times: each try gets further, and
// as that is progress, neither the pause grows nor is the item given up,
// although another one succeeds meanwhile.
func TestLeftoverLookupMakesProgress(t *testing.T) {
	e, clock := newResumeEnv(t)
	// Found by words only, among three groups without lengths: many requests,
	// one after the other.
	for i, r := range e.fake.releases {
		if r.ReleaseGroup.ID == lOKC.group {
			for j := range e.fake.releases[i].Media[0].Tracks {
				e.fake.releases[i].Media[0].Tracks[j].Length = 0
			}
		}
	}
	for _, id := range []string{"a", "b"} {
		r := lOKC.mb()
		r.ID = "11111111-1111-4111-8111-11111111111" + id
		r.Title = "OK Computer " + id
		r.ReleaseGroup.ID = "11111111-0000-4111-8111-11111111111" + id
		for j := range r.Media[0].Tracks {
			r.Media[0].Tracks[j].Length = 0
		}
		e.add(r)
	}
	tagged(t, filepath.Join(e.dl, "okc"), "OK Computer Sessions", "OK Computer One", "OK Computer Two", "OK Computer Three")
	old(t, filepath.Join(e.dl, "pablo"), lPablo, ".flac", 3)
	// The client of the tests tries twice: a request needs a second try.
	e.fake.shed = 3
	var waits []time.Duration
	e.svc.leftovers.wait = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		clock.advance(d)
		return nil
	}
	o := e.scanLeft(t)
	if o.Scan.Status != "done" || o.Scan.Error != "" || o.Counts["fits"].N != 1 || o.Counts["unsure"].N != 1 {
		t.Fatalf("scan: %+v %+v", o.Scan, o.Counts)
	}
	// The pause grows only over tries that got nothing new, and starts over.
	if len(waits) <= 2*leftoverTries || slices.Max(waits) > 4*leftoverRetry || waits[len(waits)-1] != leftoverRetry {
		t.Errorf("waits: %v", waits)
	}
	for u, n := range e.fake.served {
		if n != 1 && !strings.Contains(u, "query=release%3A%22") { // empty results
			t.Errorf("answered %d times: %s", n, u)
		}
	}
}

func TestLeftoverAsksEmptySearchesAgain(t *testing.T) {
	e, _ := newResumeEnv(t)
	unknownAlbums(t, e, "Amnesiac")
	// The search by words fails twice, after the phrase found nothing.
	e.failOn("release:(amnesiac)")
	waits := 0
	e.svc.leftovers.wait = func(context.Context, time.Duration) error {
		if waits++; waits == 2 {
			e.failOn("")
		}
		return nil
	}
	if o := e.scanLeft(t); o.Scan.Status != "done" || o.Counts["unknown"].N != 1 {
		t.Fatalf("scan: %+v", o.Scan)
	}
	if n := e.asked(`release:"Amnesiac" AND`); n != 3 {
		t.Errorf("phrase asked %d times in 3 tries", n)
	}
}

func TestLeftoverWaitsForAllReleases(t *testing.T) {
	e, _ := newResumeEnv(t)
	old(t, filepath.Join(e.dl, "pablo"), lPablo, ".flac", 3)
	// Another edition with a track more answers, the fitting one doesn't at first.
	r := lPablo.mb()
	fitting := r.ID
	r.ID = "22222222-2222-4222-8222-222222222222"
	extra := r.Media[0].Tracks[0]
	extra.ID, extra.Title, extra.Position = "extra", "Bonus", len(r.Media[0].Tracks)+1
	r.Media[0].Tracks = append(r.Media[0].Tracks, extra)
	r.Media[0].TrackCount++
	e.add(r)
	e.failOn("release/" + fitting)
	waits := 0
	e.svc.leftovers.wait = func(context.Context, time.Duration) error {
		waits++
		e.failOn("")
		return nil
	}
	if o := e.scanLeft(t); o.Counts["fits"].N != 1 || waits != 1 {
		t.Fatalf("%d waits: %+v", waits, o.Counts)
	}
}
