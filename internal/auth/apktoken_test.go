package auth

import (
	"testing"
	"time"
)

func TestAPKToken(t *testing.T) {
	keys, err := NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tok := keys.NewAPKToken(42, now.Add(APKTokenTTL))
	if id, ok := keys.ParseAPKToken(tok, now); !ok || id != 42 {
		t.Fatalf("valid token: id=%d ok=%v", id, ok)
	}
	if _, ok := keys.ParseAPKToken(tok, now.Add(APKTokenTTL+time.Second)); ok {
		t.Error("expired token accepted")
	}
	// A token is for one purpose only, in both directions.
	if _, err := keys.ParseCastToken(tok, now); err == nil {
		t.Error("app token accepted for casting")
	}
	if _, ok := keys.ParseAPKToken(keys.NewCastToken(42, now.Add(time.Hour)), now); ok {
		t.Error("cast token accepted for the app")
	}
}
