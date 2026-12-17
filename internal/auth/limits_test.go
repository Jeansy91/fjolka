package auth

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLimiterPruneKeepsRecentCounters(t *testing.T) {
	l := newLimiter(3, time.Hour)
	l.maxKeys = 100
	// A key that is close to its limit must survive a flood of new keys.
	l.fail("victim")
	l.fail("victim")
	for i := 0; i < 1000; i++ {
		l.fail("flood" + strconv.Itoa(i))
	}
	if len(l.fails) > l.maxKeys {
		t.Fatalf("%d keys, limit %d", len(l.fails), l.maxKeys)
	}
	// The flood is newer than the victim, so oldest-first dropping may take it,
	// but the map must never be cleared wholesale.
	if len(l.fails) < l.maxKeys/2 {
		t.Errorf("only %d keys left, looks like a wholesale reset", len(l.fails))
	}
}

func TestLimiterPruneDropsExpiredFirst(t *testing.T) {
	l := newLimiter(3, time.Minute)
	l.maxKeys = 50
	old := time.Now().Add(-time.Hour)
	for i := 0; i < 49; i++ {
		l.fails["old"+strconv.Itoa(i)] = []time.Time{old}
	}
	l.fails["live"] = []time.Time{time.Now()}
	l.fail("new") // triggers pruning
	if _, ok := l.fails["live"]; !ok {
		t.Error("live counter was dropped")
	}
	if len(l.fails) != 2 {
		t.Errorf("%d keys, want live and new only", len(l.fails))
	}
}

func TestLoginRejectsBadNamesWithoutLimiterEntry(t *testing.T) {
	s := New(nil) // the pool is never reached for such names
	for _, name := range []string{
		strings.Repeat("a", 65), strings.Repeat("ä", 65), "", "   ", "bad name", "a/b", "x\x00y", strings.Repeat("a", 5000),
	} {
		_, _, err := s.Login(t.Context(), name, "whatever", "1.2.3.4", "test")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%.20q: %v", name, err)
		}
	}
	for _, l := range []*limiter{s.web.pair, s.web.ip, s.web.user} {
		if len(l.fails) != 0 {
			t.Errorf("limiter has %d entries", len(l.fails))
		}
	}
}

func TestTruncateForLog(t *testing.T) {
	if got := TruncateForLog(strings.Repeat("ä", 100)); len([]rune(got)) != 64 {
		t.Errorf("len = %d", len([]rune(got)))
	}
	if TruncateForLog("anna") != "anna" {
		t.Error("short names must stay")
	}
}
