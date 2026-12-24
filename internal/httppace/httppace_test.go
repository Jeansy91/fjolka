package httppace

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWaitSpacesRequests(t *testing.T) {
	const interval = 20 * time.Millisecond
	p := Pacer{Interval: interval}
	start := time.Now()
	for range 4 {
		if err := p.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 3*interval {
		t.Errorf("four waits took %v, want at least three intervals", d)
	}
}

func TestWaitCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := Pacer{Interval: time.Hour}
	// The first call has no pause to sit out, the second one has.
	for range 2 {
		if err := p.Wait(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	}
}

func TestWaitCancelledWhileWaiting(t *testing.T) {
	p := Pacer{Interval: time.Hour}
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := p.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

func TestWaitZeroInterval(t *testing.T) {
	for _, interval := range []time.Duration{0, -1} {
		p := Pacer{Interval: interval}
		for range 3 {
			if err := p.Wait(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if !p.next.IsZero() {
			t.Errorf("interval %v reserved a slot", interval)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := p.Wait(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("interval %v: err = %v, want context.Canceled", interval, err)
		}
	}
}

// queued waits until n callers are waiting at p.
func queued(t *testing.T, p *Pacer, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		p.mu.Lock()
		got := len(p.urgent) + len(p.normal)
		p.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d callers waiting, want %d", got, n)
		}
	}
}

func TestWaitInteractiveFirst(t *testing.T) {
	const interval = 100 * time.Millisecond
	p := Pacer{Interval: interval}
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var order []string
	var times []time.Time
	var wg sync.WaitGroup
	for i, name := range []string{"b1", "b2", "i1", "i2"} {
		ctx := context.Background()
		if name[0] == 'i' {
			ctx = Interactive(ctx)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.Wait(ctx); err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			order, times = append(order, name), append(times, time.Now())
		}()
		queued(t, &p, i+1)
	}
	wg.Wait()
	if got := strings.Join(order, " "); got != "i1 i2 b1 b2" {
		t.Errorf("order = %s", got)
	}
	for i := 1; i < len(times); i++ {
		if d := times[i].Sub(times[i-1]); d < interval/2 {
			t.Errorf("requests %d and %d are only %v apart", i-1, i, d)
		}
	}
}

func TestWaitCancelledKeepsTheSlot(t *testing.T) {
	const interval = 200 * time.Millisecond
	p := Pacer{Interval: interval}
	start := time.Now()
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- p.Wait(ctx) }()
	queued(t, &p, 1)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	queued(t, &p, 0)
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The cancelled caller's slot goes to the next one.
	if d := time.Since(start); d < interval || d >= 2*interval {
		t.Errorf("second request after %v, want one interval", d)
	}
}

func TestInteractive(t *testing.T) {
	ctx := context.Background()
	if IsInteractive(ctx) || !IsInteractive(Interactive(ctx)) {
		t.Error("IsInteractive")
	}
}

func TestRetryAfter(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"":            0,
		"0":           0,
		"7":           7 * time.Second,
		" 7 ":         7 * time.Second,
		"-5":          0,
		"1.5":         0,
		"soon":        0,
		"Mon, garble": 0,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat): 0,
	} {
		if got := RetryAfter(value); got != want {
			t.Errorf("RetryAfter(%q) = %v, want %v", value, got, want)
		}
	}
	date := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	if got := RetryAfter(date); got < 59*time.Minute || got > time.Hour {
		t.Errorf("RetryAfter(%q) = %v, want about an hour", date, got)
	}
}

func TestUserAgent(t *testing.T) {
	if got, want := UserAgent("1.2"), "Fjolka/1.2 ( https://github.com/Jeansy91/fjolka )"; got != want {
		t.Errorf("UserAgent = %q, want %q", got, want)
	}
}
