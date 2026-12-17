package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestSetupToken(t *testing.T) {
	tok, shown, err := NewSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(normalizeSetupToken(shown)); n != 32 {
		t.Fatalf("token length %d", n)
	}
	if err := tok.Check("1.1.1.1", ""); !errors.Is(err, ErrSetupToken) {
		t.Errorf("empty: %v", err)
	}
	if err := tok.Check("1.1.1.1", "AAAA-AAAA"); !errors.Is(err, ErrSetupToken) {
		t.Errorf("wrong: %v", err)
	}
	if err := tok.Check("1.1.1.1", " "+strings.ToLower(shown)+" "); err != nil {
		t.Errorf("right, lower case: %v", err)
	}
	tok.Invalidate()
	if err := tok.Check("1.1.1.1", shown); !errors.Is(err, ErrSetupToken) {
		t.Errorf("after invalidate: %v", err)
	}
	var nilTok *SetupToken
	if err := nilTok.Check("1.1.1.1", shown); !errors.Is(err, ErrSetupToken) {
		t.Errorf("nil: %v", err)
	}
	if _, err := SetupTokenFrom("short"); err == nil {
		t.Error("short configured token accepted")
	}
}
