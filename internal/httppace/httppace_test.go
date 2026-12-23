package httppace

import (
	"context"
	"errors"
	"net/http"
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
