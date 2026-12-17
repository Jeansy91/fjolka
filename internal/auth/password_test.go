package auth

import (
	"context"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := CheckPassword(h, "correct horse"); !ok || err != nil {
		t.Fatalf("right password: %v %v", ok, err)
	}
	if ok, _ := CheckPassword(h, "wrong horse"); ok {
		t.Fatal("wrong password accepted")
	}
	if _, err := CheckPassword("$bcrypt$x", "x"); err == nil {
		t.Fatal("expected error for malformed hash")
	}
	h2, _ := HashPassword("correct horse")
	if h == h2 {
		t.Fatal("hashes must be salted")
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(2, 60e9)
	l.fail("a")
	if !l.allow("a") {
		t.Fatal("one failure should be allowed")
	}
	l.fail("a")
	if l.allow("a") {
		t.Fatal("two failures should lock")
	}
	if !l.allow("b") {
		t.Fatal("other keys unaffected")
	}
	l.reset("a")
	if !l.allow("a") {
		t.Fatal("reset should unlock")
	}
}

func TestLimiterReserveRelease(t *testing.T) {
	l := newLimiter(2, 60e9)
	if !l.reserve("a") {
		t.Fatal("first reservation fits")
	}
	if !l.reserve("a") {
		t.Fatal("second reservation fits")
	}
	if l.reserve("a") {
		t.Fatal("third must be refused")
	}
	l.release("a")
	if !l.reserve("a") {
		t.Fatal("release frees a slot")
	}
}

func TestArgonSlotsRespectContext(t *testing.T) {
	var releases []func()
	for range cap(argonSlots) {
		r, err := acquireArgon(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := CheckPasswordContext(ctx, dummyHash, "x"); err == nil {
		t.Fatal("expected the wait to end with the context")
	}
	for _, r := range releases {
		r()
	}
}
