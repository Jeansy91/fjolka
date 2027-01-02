package auth

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The SHA-1 test vectors of RFC 6238 (appendix B), with their eight digits.
func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59: "94287082", 1111111109: "07081804", 1111111111: "14050471",
		1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130",
	} {
		if got := hotp(secret, uint64(unix/totpPeriod), 8); got != want {
			t.Errorf("%d: %s, want %s", unix, got, want)
		}
	}
}

func TestMatchTOTPWindow(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	current := now.Unix() / totpPeriod
	for offset := int64(-3); offset <= 3; offset++ {
		code := hotp(secret, uint64(current+offset), totpDigits)
		step, ok := matchTOTP(secret, code, now)
		if want := offset >= -1 && offset <= 1; ok != want || ok && step != current+offset {
			t.Errorf("offset %d: step %d, ok %v", offset, step, ok)
		}
	}
}

func TestRecoveryCodeForm(t *testing.T) {
	code, err := newRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[a-km-np-z2-9]{4}-[a-km-np-z2-9]{4}-[a-km-np-z2-9]{4}$`).MatchString(code) {
		t.Errorf("code %q", code)
	}
	want := hashRecoveryCode("abcd-efgh-ijkm")
	for _, typed := range []string{"ABCD-EFGH-IJKM", " abcd efgh ijkm ", "abcdefghijkm"} {
		if string(hashRecoveryCode(typed)) != string(want) {
			t.Errorf("%q is not normalised", typed)
		}
	}
}

func TestOtpauthURI(t *testing.T) {
	got := otpauthURI("jö@x:y", "ABC")
	want := "otpauth://totp/Fjolka:j%C3%B6@x%3Ay?secret=ABC&issuer=Fjolka"
	if got != want {
		t.Errorf("uri = %s", got)
	}
}

func TestParseRelyingParty(t *testing.T) {
	for _, c := range []struct{ origin, host, id, want string }{
		{"https://music.example.com", "music.example.com", "music.example.com", "https://music.example.com"},
		{"https://Music.Example.com", "music.example.COM:443", "music.example.com", "https://music.example.com"},
		{"https://music.example.com:443", "music.example.com", "music.example.com", "https://music.example.com"},
		{"https://music.example.com:8443", "music.example.com:8443", "music.example.com", "https://music.example.com:8443"},
		{"http://localhost:8090", "localhost:8090", "localhost", "http://localhost:8090"},
		{"https://nas", "nas", "nas", "https://nas"},
	} {
		rp, err := ParseRelyingParty(c.origin, c.host)
		if err != nil || rp.ID != c.id || rp.Origin != c.want {
			t.Errorf("%s on %s: %+v, %v", c.origin, c.host, rp, err)
		}
	}
	for _, c := range []struct{ origin, host string }{
		{"", "music.example.com"},
		{"null", "music.example.com"},
		{"http://music.example.com", "music.example.com"},
		{"https://192.168.1.10", "192.168.1.10"},
		{"https://[::1]:8090", "[::1]:8090"},
		{"http://127.0.0.1:8090", "127.0.0.1:8090"},
		{"https://evil.example.com", "music.example.com"},
		{"https://music.example.com:8443", "music.example.com"},
		{"https://music.example.com", "music.example.com:80"},
		{"ftp://music.example.com", "music.example.com"},
		{"https://user@music.example.com", "music.example.com"},
		{"https://music.example.com/path", "music.example.com"},
	} {
		if rp, err := ParseRelyingParty(c.origin, c.host); !errors.Is(err, ErrPasskeysUnavailable) {
			t.Errorf("%s on %s: %+v, %v", c.origin, c.host, rp, err)
		}
	}
}

func TestCeremonies(t *testing.T) {
	now := time.Now()
	cs := newCeremonies()
	cs.add("a", ceremony{kind: loginCeremony, addr: "1"}, now)
	if _, ok := cs.take("a", registerCeremony, now); ok {
		t.Error("a login ceremony answered a registration")
	}
	cs.add("a", ceremony{kind: loginCeremony, addr: "1"}, now)
	if _, ok := cs.take("a", loginCeremony, now.Add(ceremonyTTL-time.Second)); !ok {
		t.Error("ceremony gone before it expired")
	}
	if _, ok := cs.take("a", loginCeremony, now); ok {
		t.Error("ceremony used twice")
	}
	cs.add("b", ceremony{kind: loginCeremony, addr: "1"}, now)
	if _, ok := cs.take("b", loginCeremony, now.Add(ceremonyTTL)); ok {
		t.Error("expired ceremony accepted")
	}

	// One address keeps its newest ones; others are not touched.
	cs.add("other", ceremony{kind: loginCeremony, addr: "2"}, now)
	for i := range maxCeremoniesPerAddr + 5 {
		cs.add("x"+strconv.Itoa(i), ceremony{kind: loginCeremony, addr: "1"}, now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(cs.open) != maxCeremoniesPerAddr+1 {
		t.Errorf("%d open", len(cs.open))
	}
	for _, id := range []string{"x0", "x4"} {
		if _, ok := cs.open[id]; ok {
			t.Errorf("%s should have been dropped", id)
		}
	}
	if _, ok := cs.open["other"]; !ok {
		t.Error("ceremony of another address dropped")
	}

	// The overall limit.
	for i := range maxLoginCeremonies + 10 {
		c := ceremony{kind: loginCeremony, addr: "a" + strconv.Itoa(i)}
		if i%1000 == 0 || i > maxLoginCeremonies-50 {
			cs.add("y"+strconv.Itoa(i), c, now.Add(time.Second))
		} else {
			c.expires = now.Add(ceremonyTTL + time.Second)
			cs.open["y"+strconv.Itoa(i)] = c
		}
	}
	if len(cs.open) != maxLoginCeremonies {
		t.Errorf("%d open, want %d", len(cs.open), maxLoginCeremonies)
	}
}

// Registrations have their own count: logins, which anybody can start, never
// push them out.
func TestCeremoniesKeptApart(t *testing.T) {
	now := time.Now()
	cs := newCeremonies()
	cs.add("mine", ceremony{kind: registerCeremony, addr: "1"}, now)
	for i := range maxCeremoniesPerAddr + 5 {
		cs.add("same"+strconv.Itoa(i), ceremony{kind: loginCeremony, addr: "1"}, now.Add(time.Second))
	}
	for i := range maxLoginCeremonies {
		c := ceremony{kind: loginCeremony, addr: "a" + strconv.Itoa(i), expires: now.Add(ceremonyTTL + time.Second)}
		cs.open["flood"+strconv.Itoa(i)] = c
	}
	cs.add("one more", ceremony{kind: loginCeremony, addr: "2"}, now.Add(time.Second))
	if _, ok := cs.take("mine", registerCeremony, now); !ok {
		t.Error("logins pushed a registration out")
	}
}

func TestOriginsForHost(t *testing.T) {
	for host, want := range map[string]string{
		"Music.example.com":      "https://music.example.com",
		"music.example.com:443":  "https://music.example.com",
		"music.example.com:8443": "https://music.example.com:8443",
		"localhost":              "https://localhost http://localhost",
		"localhost:80":           "https://localhost:80 http://localhost",
		"localhost:8090":         "https://localhost:8090 http://localhost:8090",
		"":                       "",
	} {
		if got := strings.Join(originsForHost(host), " "); got != want {
			t.Errorf("%q: %q, want %q", host, got, want)
		}
	}
}
