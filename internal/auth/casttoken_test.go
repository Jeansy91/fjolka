package auth

import (
	"strings"
	"testing"
	"time"
)

func TestCastToken(t *testing.T) {
	keys, err := NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tok := keys.NewCastToken(42, now.Add(time.Hour))
	if id, err := keys.ParseCastToken(tok, now); err != nil || id != 42 {
		t.Fatalf("valid token: id=%d err=%v", id, err)
	}
	if _, err := keys.ParseCastToken(tok, now.Add(2*time.Hour)); err == nil {
		t.Error("expired token accepted")
	}
	// Another user id with the old mac, a damaged mac, junk.
	p, m, _ := strings.Cut(tok, ".")
	other := keys.NewCastToken(43, now.Add(time.Hour))
	op, _, _ := strings.Cut(other, ".")
	for _, bad := range []string{op + "." + m, p + "." + m[:len(m)-2] + "AA", p, "", ".", "a.b", strings.Repeat("x", 300)} {
		if _, err := keys.ParseCastToken(bad, now); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// Another key does not accept it.
	keys2, _ := NewKeys("/wECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if _, err := keys2.ParseCastToken(tok, now); err == nil {
		t.Error("token of another key accepted")
	}
}
