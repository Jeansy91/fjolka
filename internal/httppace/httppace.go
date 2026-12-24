// Package httppace holds what the clients of public web services share: the
// pause between requests, the Retry-After header and the User-Agent.
package httppace

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Pacer spaces requests at least Interval apart. Waiters marked with
// Interactive go first; within a class the order is first come, first served.
// It is safe for concurrent use and must not be copied after the first Wait.
type Pacer struct {
	// Interval is the pause between two requests; zero or less means none.
	// Set it before the first Wait.
	Interval time.Duration

	mu sync.Mutex
	// next is the earliest time the next request may be sent.
	next time.Time
	// urgent and normal are the waiting callers, oldest first.
	urgent, normal []*waiter
	// timer wakes the queue at next; nil when none is pending.
	timer *time.Timer
}

// waiter is one blocked Wait.
type waiter struct {
	// ready is closed when the waiter may send.
	ready chan struct{}
	// prev and next are Pacer.next before and after the grant, to give an
	// unused slot back.
	prev, next time.Time
}

type interactiveKey struct{}

// Interactive marks ctx as belonging to a request a person is waiting for.
// Don't hand such a context to background work.
func Interactive(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

// IsInteractive reports whether ctx was marked with Interactive.
func IsInteractive(ctx context.Context) bool {
	v, _ := ctx.Value(interactiveKey{}).(bool)
	return v
}

// Wait blocks until the next request may be sent. It returns ctx.Err(); a
// cancelled caller uses up no slot.
func (p *Pacer) Wait(ctx context.Context) error {
	if p.Interval <= 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	w := &waiter{ready: make(chan struct{})}
	p.mu.Lock()
	queue := &p.normal
	if IsInteractive(ctx) {
		queue = &p.urgent
	}
	*queue = append(*queue, w)
	p.dispatch()
	p.mu.Unlock()

	select {
	case <-w.ready:
	case <-ctx.Done():
	}
	err := ctx.Err()
	if err != nil {
		p.abandon(queue, w)
	}
	return err
}

// abandon takes a cancelled waiter out of the queue, or gives its slot back
// if it was granted and no later grant has been made.
func (p *Pacer) abandon(queue *[]*waiter, w *waiter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i := slices.Index(*queue, w); i >= 0 {
		*queue = slices.Delete(*queue, i, i+1)
		return
	}
	if p.next.Equal(w.next) {
		p.next = w.prev
		if p.timer != nil {
			p.timer.Stop()
			p.timer = nil
		}
		p.dispatch()
	}
}

// dispatch lets the first waiter go if its time has come, and otherwise sets
// the timer. p.mu must be held.
func (p *Pacer) dispatch() {
	for len(p.urgent)+len(p.normal) > 0 {
		if d := time.Until(p.next); d > 0 {
			if p.timer == nil {
				p.timer = time.AfterFunc(d, p.tick)
			}
			return
		}
		queue := &p.urgent
		if len(*queue) == 0 {
			queue = &p.normal
		}
		w := (*queue)[0]
		*queue = slices.Delete(*queue, 0, 1)
		w.prev = p.next
		p.next = time.Now().Add(p.Interval)
		w.next = p.next
		close(w.ready)
	}
}

func (p *Pacer) tick() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.timer = nil
	p.dispatch()
}

// RetryAfter reads a Retry-After header in seconds or as an HTTP date. It is
// zero for a missing or unreadable value and for a date in the past.
func RetryAfter(value string) time.Duration {
	if value == "" {
		return 0
	}
	if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

// UserAgent is how Fjolka identifies itself to the services.
func UserAgent(version string) string {
	return "Fjolka/" + version + " ( https://github.com/Jeansy91/fjolka )"
}
