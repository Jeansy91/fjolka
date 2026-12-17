package subsonic

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestEnvelope(t *testing.T) {
	e := newEnv(t)

	// XML is the default, with the namespace and the server information.
	res, body := e.raw("ping")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/xml") {
		t.Fatalf("ping: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	var r Response
	if err := xml.Unmarshal(body, &r); err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	if r.XMLName.Space != "http://subsonic.org/restapi" || r.Status != "ok" || r.Version != "1.16.1" ||
		r.Type != "fjolka" || r.ServerVersion != "test-1.2.3" || !r.OpenSubsonic {
		t.Errorf("envelope = %+v", r)
	}

	// The same with .view and f=json.
	j := e.json("ping.view")
	if j.str("status") != "ok" || j.str("version") != "1.16.1" || j.str("type") != "fjolka" || j.str("serverVersion") != "test-1.2.3" || j["openSubsonic"] != true {
		t.Errorf("json envelope = %v", j)
	}
	res, body = e.raw("ping", "f", "json")
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") || !strings.HasPrefix(string(body), `{"subsonic-response":{`) {
		t.Errorf("json: %s %s", res.Header.Get("Content-Type"), body)
	}

	// JSONP wraps the JSON in the callback; the callback is checked.
	res, body = e.raw("ping", "f", "jsonp", "callback", "handle_1")
	if !strings.HasPrefix(string(body), `handle_1({"subsonic-response":{`) || !strings.HasSuffix(string(body), "});") ||
		!strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("jsonp: %s %s", res.Header.Get("Content-Type"), body)
	}
	_, body = e.raw("ping", "f", "jsonp", "callback", "alert(1);//")
	if !strings.Contains(string(body), `"code":10`) || strings.Contains(string(body), "alert") {
		t.Errorf("bad callback: %s", body)
	}
	_, body = e.raw("ping", "f", "jsonp")
	if !strings.Contains(string(body), `"code":10`) {
		t.Errorf("missing callback: %s", body)
	}

	// POST with a form body (OpenSubsonic formPost).
	form := e.authParams()
	form.Set("f", "json")
	post, err := http.PostForm(e.srv.URL+"/rest/getLicense", form)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Body.Close()
	pb, _ := io.ReadAll(post.Body)
	if !strings.Contains(string(pb), `"license":{"valid":true}`) {
		t.Errorf("POST getLicense: %s", pb)
	}

	// Larger answers are gzip-compressed for clients that accept it. (The
	// default Go client asks for it by itself, so ask explicitly.)
	req, _ := http.NewRequest("GET", e.url("getRandomSongs", merge(e.authParams(), "size", "50")), nil)
	req.Header.Set("Accept-Encoding", "gzip")
	tr := &http.Transport{DisableCompression: true}
	gres, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer gres.Body.Close()
	zr, err := gzip.NewReader(gres.Body)
	if gres.Header.Get("Content-Encoding") != "gzip" || err != nil {
		t.Fatalf("gzip: %q %v", gres.Header.Get("Content-Encoding"), err)
	}
	plain, _ := io.ReadAll(zr)
	if !bytes.Contains(plain, []byte("<randomSongs")) {
		t.Errorf("gunzipped: %s", plain)
	}

	// CORS for web clients, including the preflight.
	if res.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Error("no CORS header")
	}
	opt, _ := http.NewRequest("OPTIONS", e.srv.URL+"/rest/ping", nil)
	ores, err := http.DefaultClient.Do(opt)
	if err != nil || ores.StatusCode != 204 || ores.Header.Get("Access-Control-Allow-Methods") == "" {
		t.Errorf("preflight: %v %v", ores, err)
	}
	put, _ := http.NewRequest("PUT", e.srv.URL+"/rest/ping", nil)
	if pres, err := http.DefaultClient.Do(put); err != nil || pres.StatusCode != 405 {
		t.Errorf("PUT: %v %v", pres, err)
	}

	// Errors keep HTTP 200 and use the same envelope, in XML too.
	res, body = e.rawAs(url.Values{"v": {"1.16.1"}, "c": {"x"}, "u": {"jens"}, "p": {"wrong"}}, "ping")
	if res.StatusCode != 200 || !strings.Contains(string(body), `status="failed"`) || !strings.Contains(string(body), `<error code="40"`) {
		t.Errorf("xml error: %d %s", res.StatusCode, body)
	}
	e.fail(0, "noSuchMethod")
}

func TestAuthentication(t *testing.T) {
	e := newEnv(t)
	base := func(kv ...string) url.Values {
		return merge(url.Values{"v": {"1.16.1"}, "c": {"test"}}, kv...)
	}
	pw := e.secret
	cases := []struct {
		name string
		q    url.Values
		code int // 0 = ok
	}{
		{"plain password", base("u", "jens", "p", pw), 0},
		{"enc: password", base("u", "jens", "p", "enc:"+hex.EncodeToString([]byte(pw))), 0},
		{"token", e.authParams(), 0},
		{"api key", base("apiKey", pw), 0},
		{"missing v", url.Values{"c": {"x"}, "u": {"jens"}, "p": {pw}}, CodeMissingParam},
		{"missing c", url.Values{"v": {"1"}, "u": {"jens"}, "p": {pw}}, CodeMissingParam},
		{"no credentials", base(), CodeMissingParam},
		{"u without p or t", base("u", "jens"), CodeMissingParam},
		{"p without u", base("p", pw), CodeMissingParam},
		{"t without s", base("u", "jens", "t", "abc"), CodeMissingParam},
		{"wrong password", base("u", "jens", "p", "nope"), CodeWrongCreds},
		{"account password", base("u", "jens", "p", "correct horse"), CodeWrongCreds},
		{"bad enc:", base("u", "jens", "p", "enc:zz"), CodeWrongCreds},
		{"wrong user", base("u", "nobody", "p", pw), CodeWrongCreds},
		{"wrong token", base("u", "jens", "t", "00000000000000000000000000000000", "s", "x"), CodeWrongCreds},
		{"p and t", base("u", "jens", "p", pw, "t", "abc", "s", "def"), CodeConflictingAuth},
		{"apiKey and u", base("apiKey", pw, "u", "jens"), CodeConflictingAuth},
		{"apiKey and p", base("apiKey", pw, "p", pw), CodeConflictingAuth},
		{"apiKey and t", base("apiKey", pw, "t", "a", "s", "b"), CodeConflictingAuth},
		{"wrong api key", base("apiKey", "abcdefghijklmnopqrst"), CodeInvalidAPIKey},
		{"empty api key", base("apiKey", ""), CodeMissingParam},
		{"other user's secret", base("u", "jens", "p", e.annaPW), CodeWrongCreds},
	}
	for _, c := range cases {
		c.q.Set("f", "json")
		res, body := e.rawAs(c.q, "ping")
		if res.StatusCode != 200 {
			t.Errorf("%s: HTTP %d", c.name, res.StatusCode)
		}
		got := 0
		if strings.Contains(string(body), `"status":"failed"`) {
			got = -1
			for _, code := range []int{10, 40, 43, 44, 50, 70} {
				if strings.Contains(string(body), `"code":`+strconv.Itoa(code)+`,`) {
					got = code
				}
			}
		}
		if got != c.code {
			t.Errorf("%s: code %d, want %d (%s)", c.name, got, c.code, body)
		}
	}

	// getOpenSubsonicExtensions works before login, everything else does not.
	r := e.jsonAs(url.Values{}, "getOpenSubsonicExtensions")
	if r.str("status") != "ok" {
		t.Errorf("extensions without login: %v", r)
	}
	names := map[string]bool{}
	for _, x := range r.list("openSubsonicExtensions") {
		names[x.str("name")] = true
	}
	if !names["formPost"] || !names["apiKeyAuthentication"] || !names["transcodeOffset"] || !names["songLyrics"] || !names["indexBasedQueue"] {
		t.Errorf("extensions = %v", names)
	}
	if r := e.jsonAs(url.Values{}, "getLicense"); r.str("status") != "failed" {
		t.Errorf("getLicense without login: %v", r)
	}
	// The same credentials work from the cache on later requests; a revoked app password stops at once.
	if err := e.apps.Revoke(t.Context(), e.user.ID, mustAppID(t, e)); err != nil {
		t.Fatal(err)
	}
	e.fail(CodeWrongCreds, "ping")
	if r := e.jsonAs(base("apiKey", pw), "ping"); r.obj("error").num("code") != CodeInvalidAPIKey {
		t.Errorf("revoked api key: %v", r)
	}
}

func mustAppID(t *testing.T, e *env) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM subsonic_app_passwords WHERE user_id = $1`, e.user.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAuthenticationRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 10; i++ {
		e.fail(CodeWrongCreds, "ping", "u", "jens", "t", "00", "s", "x")
	}
	// Further attempts are refused, even from a client that knows the secret.
	r := e.jsonAs(merge(url.Values{"v": {"1"}, "c": {"x"}}, "u", "jens", "p", e.annaPW), "ping")
	if r.obj("error").num("code") != CodeWrongCreds || !strings.Contains(r.obj("error").str("message"), "Too many") {
		t.Errorf("after 10 failures: %v", r)
	}
}

func TestSystem(t *testing.T) {
	e := newEnv(t)
	if r := e.ok("getLicense"); r.obj("license")["valid"] != true {
		t.Errorf("license = %v", r)
	}
	folders := e.ok("getMusicFolders").obj("musicFolders").list("musicFolder")
	if len(folders) != 1 || folders[0].num("id") != 1 || folders[0].str("name") == "" {
		t.Errorf("folders = %v", folders)
	}

	u := e.ok("getUser").obj("user")
	if u.str("username") != "jens" || u["adminRole"] != true || u["streamRole"] != true || u["scrobblingEnabled"] != true {
		t.Errorf("getUser = %v", u)
	}
	if u := e.ok("getUser", "username", "ANNA").obj("user"); u.str("username") != "anna" || u["adminRole"] != false {
		t.Errorf("admin asks for anna: %v", u)
	}
	e.fail(CodeNotFound, "getUser", "username", "nobody")
	users := e.ok("getUsers").obj("users").list("user")
	if len(users) != 2 {
		t.Errorf("getUsers = %v", users)
	}

	annaAuth := e.tokenAuth("anna", e.annaPW)
	if r := e.jsonAs(annaAuth, "getUser"); r.obj("user").str("username") != "anna" || r.obj("user")["adminRole"] != false {
		t.Errorf("anna getUser = %v", r)
	}
	for _, c := range [][]string{{"getUsers"}, {"getUser", "username", "jens"}} {
		if r := e.jsonAs(annaAuth, c[0], c[1:]...); r.obj("error").num("code") != CodeNotAuthorized {
			t.Errorf("anna %v: %v", c, r)
		}
	}
}

func TestParseID(t *testing.T) {
	for in, want := range map[string]string{"al-12": "al:12", "ar-7_3": "ar:7", "tr-1": "tr:1", "al-0": "", "al-": "", "-5": "", "al12": "", "al-x": "", "al--1": ""} {
		p, id, ok := parseID(in)
		got := ""
		if ok {
			got = p + ":" + strconv.FormatInt(id, 10)
		}
		if got != want {
			t.Errorf("parseID(%q) = %q, want %q", in, got, want)
		}
	}
	if _, ok := parseKind("al-4", "ar"); ok {
		t.Error("wrong prefix accepted")
	}
}

func TestCleanClient(t *testing.T) {
	long := strings.Repeat("ä", 100)
	p := cleanClient(params(url.Values{"c": {"My\x00App\n" + long}}))
	got := p.str("c")
	if strings.ContainsAny(got, "\x00\n") || len([]rune(got)) != maxClientRunes || !strings.HasPrefix(got, "MyApp") {
		t.Errorf("client = %q", got)
	}
}

func TestCallbackRe(t *testing.T) {
	for cb, want := range map[string]bool{"cb_1$": true, "a.b": false, "a(b)": false, "": false, strings.Repeat("a", 129): false} {
		if callbackRe.MatchString(cb) != want {
			t.Errorf("callback %q: want %v", cb, want)
		}
	}
}
