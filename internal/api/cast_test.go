package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCast(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)

	var trackID, albumID int64
	if err := pool.QueryRow(t.Context(), `SELECT id, album_id FROM tracks WHERE title = 'Song 3'`).Scan(&trackID, &albumID); err != nil {
		t.Fatal(err)
	}

	// The session needs a login.
	anon := &http.Client{}
	if res, err := anon.Post(srv.URL+"/api/cast/session", "application/json", strings.NewReader("{}")); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous session: %v %v", res, err)
	}
	var sess struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expiresAt"`
	}
	res := send(t, client, "POST", srv.URL+"/api/cast/session", nil)
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("session: %d %v", res.StatusCode, res.Header)
	}
	decodeBody(t, res, &sess)
	exp, err := time.Parse(time.RFC3339, sess.ExpiresAt)
	if err != nil || time.Until(exp) < 11*time.Hour || sess.Token == "" {
		t.Fatalf("session = %+v (%v)", sess, err)
	}

	// No cookie, only the token: the receiver's view.
	anonGet := func(path string, hdr map[string]string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := anon.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	base := "/api/cast/" + sess.Token
	streamPath := fmt.Sprintf("%s/tracks/%d/stream", base, trackID)

	r := anonGet(streamPath, map[string]string{"Range": "bytes=100-199"})
	body, _ := io.ReadAll(r.Body)
	if r.StatusCode != http.StatusPartialContent || len(body) != 100 || r.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("range: %d, %d bytes, %s", r.StatusCode, len(body), r.Header.Get("Content-Type"))
	}
	if r.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" || r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("headers = %v", r.Header)
	}
	if !strings.Contains(r.Header.Get("Access-Control-Expose-Headers"), "Content-Range") {
		t.Errorf("expose = %q", r.Header.Get("Access-Control-Expose-Headers"))
	}

	r = anonGet(streamPath+"?format=aac&bitrate=160", nil)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || len(b) == 0 || r.Header.Get("X-Transcode") == "" {
		t.Fatalf("transcode: %d %v", r.StatusCode, r.Header)
	}

	r = anonGet(fmt.Sprintf("%s/albums/%d/cover", base, albumID), nil)
	b, _ = io.ReadAll(r.Body)
	if r.StatusCode != 200 || !bytes.HasPrefix(b, []byte("\x89PNG")) && !strings.HasPrefix(r.Header.Get("Content-Type"), "image/") {
		t.Fatalf("cover: %d %v", r.StatusCode, r.Header)
	}
	if r.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" || r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("cover headers = %v", r.Header)
	}

	// Preflight.
	req, _ := http.NewRequest("OPTIONS", srv.URL+streamPath, nil)
	req.Header.Set("Origin", "https://receiver.example")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "range")
	pre, err := anon.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pre.Body.Close()
	if pre.StatusCode != http.StatusNoContent || pre.Header.Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(pre.Header.Get("Access-Control-Allow-Headers"), "Range") {
		t.Errorf("preflight: %d %v", pre.StatusCode, pre.Header)
	}

	// Tampered, expired, junk tokens.
	last := sess.Token[len(sess.Token)-1]
	flip := byte('A')
	if last == 'A' {
		flip = 'B'
	}
	tampered := sess.Token[:len(sess.Token)-1] + string(flip)
	expired := testKeys(t).NewCastToken(1, time.Now().Add(-time.Minute))
	for name, tok := range map[string]string{"tampered": tampered, "expired": expired, "junk": "abc"} {
		for _, p := range []string{fmt.Sprintf("/api/cast/%s/tracks/%d/stream", tok, trackID), fmt.Sprintf("/api/cast/%s/albums/%d/cover", tok, albumID)} {
			if r := anonGet(p, nil); r.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s: %d, want 401", name, p, r.StatusCode)
			}
		}
	}

	// The token opens nothing else: not as a cookie, not as a path or query on other routes.
	for _, p := range []string{
		"/api/artists",
		fmt.Sprintf("/api/tracks/%d/stream?token=%s", trackID, sess.Token),
		fmt.Sprintf("/api/cast/%s/artists", sess.Token),
		fmt.Sprintf("/api/cast/%s/tracks/%d", sess.Token, trackID),
		fmt.Sprintf("/api/cast/%s/albums/%d", sess.Token, albumID),
		fmt.Sprintf("/api/albums/%d/cover?cast=%s", albumID, sess.Token),
	} {
		if r := anonGet(p, nil); r.StatusCode == http.StatusOK || r.StatusCode == http.StatusPartialContent {
			t.Errorf("%s answered %d without a session", p, r.StatusCode)
		}
	}
	req, _ = http.NewRequest("GET", srv.URL+"/api/artists", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sess.Token})
	if r, err := anon.Do(req); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Errorf("token as session cookie: %v %v", r, err)
	}
	// Normal routes keep the strict policy.
	if r := get(t, srv.URL+fmt.Sprintf("/api/tracks/%d/stream", trackID), nil); r.Header.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Errorf("normal stream CORP = %q", r.Header.Get("Cross-Origin-Resource-Policy"))
	}

	// A deleted person's tokens stop working.
	res = send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "gast", "password": "correct horse 2"})
	var u struct{ ID int64 }
	decodeBody(t, res, &u)
	tok := testKeys(t).NewCastToken(u.ID, time.Now().Add(time.Hour))
	p := fmt.Sprintf("/api/cast/%s/tracks/%d/stream", tok, trackID)
	if r := anonGet(p, map[string]string{"Range": "bytes=0-9"}); r.StatusCode != http.StatusPartialContent {
		t.Fatalf("second user: %d", r.StatusCode)
	}
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/api/users/%d", srv.URL, u.ID), nil); res.StatusCode >= 300 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if r := anonGet(p, nil); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("deleted user: %d, want 401", r.StatusCode)
	}
}

func TestCastTokenNotLogged(t *testing.T) {
	r, _ := http.NewRequest("GET", "/api/cast/SECRET.TOKEN/tracks/5/stream", nil)
	if p := logPath(r); strings.Contains(p, "SECRET") || p != "/api/cast/-/tracks/5/stream" {
		t.Errorf("logPath = %q", p)
	}
	r, _ = http.NewRequest("GET", "/api/albums/5/cover", nil)
	if p := logPath(r); p != "/api/albums/5/cover" {
		t.Errorf("logPath = %q", p)
	}
}
