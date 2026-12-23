// Package httppace holds what the clients of public web services share: the
// pause between requests, the Retry-After header and the User-Agent.
package httppace

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Pacer spaces requests at least Interval apart. It is safe for concurrent
// use and must not be copied after the first Wait.
type Pacer struct {
	// Interval is the pause between two requests; zero or less means none.
	// Set it before the first Wait.
	Interval time.Duration

	mu   sync.Mutex
	next time.Time
}

// Wait blocks until the next request may be sent. It returns ctx.Err().
func (p *Pacer) Wait(ctx context.Context) error {
	if p.Interval <= 0 {
		return ctx.Err()
	}
	p.mu.Lock()
	at := p.next
	if now := time.Now(); at.Before(now) {
		at = now
	}
	p.next = at.Add(p.Interval)
	p.mu.Unlock()
	if d := time.Until(at); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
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
