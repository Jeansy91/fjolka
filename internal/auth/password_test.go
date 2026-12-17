package auth

import "testing"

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
