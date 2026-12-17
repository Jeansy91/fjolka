package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestAuth(t *testing.T) {
	srv, _ := setup(t)
	anon := newClient(t)

	// Before setup: status says so, the library is closed.
	var st authStatus
	if err := json.NewDecoder(send(t, anon, "GET", srv.URL+"/api/auth/status", nil).Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if !st.SetupRequired || st.User != nil {
		t.Fatalf("status = %+v", st)
	}
	for _, path := range []string{"/api/albums", "/api/tracks/1/stream", "/api/albums/1/cover", "/api/me"} {
		if res := send(t, anon, "GET", srv.URL+path, nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without login: %d", path, res.StatusCode)
		}
	}
	if res := send(t, anon, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "jens", "password": "short", "setupToken": testSetupToken}); res.StatusCode != 400 {
		t.Errorf("weak password: %d", res.StatusCode)
	}

	// Setup needs the token: missing, wrong and mistyped ones are refused.
	for name, tok := range map[string]string{"missing": "", "wrong": "WRONG-TOKEN-0000-1111"} {
		res := send(t, anon, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "jens", "password": "correct horse", "setupToken": tok})
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s token: %d", name, res.StatusCode)
		}
	}
	if st := authStatusOf(t, anon, srv.URL); !st.SetupRequired {
		t.Fatal("setup finished with a wrong token")
	}

	// Now the right token.
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "GET", srv.URL+"/api/albums", nil); res.StatusCode != 200 {
		t.Fatalf("albums as admin: %d", res.StatusCode)
	}
	// Setup only works once.
	if res := send(t, anon, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "mallory", "password": "password123", "setupToken": testSetupToken}); res.StatusCode != http.StatusConflict {
		t.Errorf("second setup: %d", res.StatusCode)
	}

	// Cross-site POSTs are rejected (CSRF).
	req, _ := http.NewRequest("POST", srv.URL+"/api/scan", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, err := admin.Do(req); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site post: %v %v", res.StatusCode, err)
	}

	// Admin creates a normal user; usernames are case-insensitive.
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "Anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != http.StatusConflict {
		t.Errorf("duplicate user: %d", res.StatusCode)
	}

	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "ANNA", "password": "wrong-password"}); res.StatusCode != 401 {
		t.Errorf("wrong password: %d", res.StatusCode)
	}
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login anna: %d", res.StatusCode)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/albums", nil); res.StatusCode != 200 {
		t.Errorf("albums as user: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, path string }{{"POST", "/api/scan"}, {"POST", "/api/metadata/match"}, {"GET", "/api/users"}, {"POST", "/api/users"}} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]string{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
	}

	// A second session for anna; changing the password ends it but keeps the current one.
	other := newClient(t)
	send(t, other, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	if res := send(t, anna, "POST", srv.URL+"/api/me/password", map[string]string{"current": "nope-nope", "new": "new-password"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("change with wrong current: %d", res.StatusCode)
	}
	if res := send(t, anna, "POST", srv.URL+"/api/me/password", map[string]string{"current": "anna-password", "new": "new-password"}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("change password: %d", res.StatusCode)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/me", nil); res.StatusCode != 200 {
		t.Errorf("current session after password change: %d", res.StatusCode)
	}
	if res := send(t, other, "GET", srv.URL+"/api/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("other session after password change: %d", res.StatusCode)
	}

	// The last admin can't be demoted or deleted.
	var me struct{ ID int64 }
	if err := json.NewDecoder(send(t, admin, "GET", srv.URL+"/api/me", nil).Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if res := send(t, admin, "PATCH", fmt.Sprintf("%s/api/users/%d", srv.URL, me.ID), map[string]string{"role": "user"}); res.StatusCode != http.StatusConflict {
		t.Errorf("demote last admin: %d", res.StatusCode)
	}
	if res := send(t, admin, "DELETE", fmt.Sprintf("%s/api/users/%d", srv.URL, me.ID), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("delete last admin: %d", res.StatusCode)
	}

	// Logout ends the session.
	if res := send(t, anna, "POST", srv.URL+"/api/auth/logout", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("logout: %d", res.StatusCode)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("after logout: %d", res.StatusCode)
	}
}

func TestLoginRateLimit(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	c := newClient(t)
	var last int
	for range 11 {
		last = send(t, c, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "jens", "password": "guess-guess"}).StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after 11 failures: %d", last)
	}
	// Even the right password is refused while locked.
	if res := send(t, c, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "jens", "password": "correct horse"}); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("locked login: %d", res.StatusCode)
	}
}

func authStatusOf(t *testing.T, c *http.Client, base string) authStatus {
	t.Helper()
	var st authStatus
	if err := json.NewDecoder(send(t, c, "GET", base+"/api/auth/status", nil).Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSetupTokenNormalizedAndSingleUse(t *testing.T) {
	srv, _ := setup(t)
	anon := newClient(t)
	body := func(user, tok string) map[string]string {
		return map[string]string{"username": user, "password": "correct horse", "setupToken": tok}
	}
	// The same token typed with other grouping and case.
	res := send(t, anon, "POST", srv.URL+"/api/auth/setup", body("jens", "  test setup token 1234 "))
	if res.StatusCode != 200 {
		t.Fatalf("setup with regrouped token: %d", res.StatusCode)
	}
	// The token is spent, even if the table were empty again it is invalid.
	if res := send(t, newClient(t), "POST", srv.URL+"/api/auth/setup", body("mallory", testSetupToken)); res.StatusCode != http.StatusConflict {
		t.Errorf("second setup: %d", res.StatusCode)
	}
}

func TestSetupTokenRateLimit(t *testing.T) {
	srv, _ := setup(t)
	anon := newClient(t)
	var last int
	for i := 0; i < 12; i++ {
		last = send(t, anon, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "jens", "password": "correct horse", "setupToken": fmt.Sprintf("guess-%d-aaaaaaaaaaaa", i)}).StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after many wrong tokens: %d", last)
	}
	// Even the right token is refused while locked.
	if res := send(t, anon, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "jens", "password": "correct horse", "setupToken": testSetupToken}); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("right token while locked: %d", res.StatusCode)
	}
}
