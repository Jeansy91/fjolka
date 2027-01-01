package downloadclient

import (
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const infoDict = "d6:lengthi3e4:name1:x12:piece lengthi16384e6:pieces20:01234567890123456789e"

func torrent(extra string) []byte {
	return []byte("d8:announce18:http://tracker/ann" + extra + "4:info" + infoDict + "e")
}

func TestTorrentHash(t *testing.T) {
	sum := sha1.Sum([]byte(infoDict))
	want := hex.EncodeToString(sum[:])
	for name, data := range map[string][]byte{
		"info last":      torrent(""),
		"info in middle": []byte("d8:announce3:foo4:info" + infoDict + "7:comment2:hie"),
		"list before":    []byte("d13:announce-listll3:fooee4:info" + infoDict + "e"),
		"negative int":   []byte("d3:fooi-5e4:info" + infoDict + "e"),
	} {
		got, err := TorrentHash(data)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v (want %s)", name, got, err, want)
		}
	}
	for name, data := range map[string][]byte{
		"empty": nil, "not bencode": []byte("<html>"), "no info": []byte("d3:foo3:bare"), "truncated": []byte("d4:info"), "bad length": []byte("d99:x"),
	} {
		if _, err := TorrentHash(data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestMagnetHash(t *testing.T) {
	hexHash := "8c212779b4abde7c6bc608063a0d008b7e40ce32"
	raw, _ := hex.DecodeString(hexHash)
	b32 := base32.StdEncoding.EncodeToString(raw)
	tests := map[string]string{
		"magnet:?xt=urn:btih:" + hexHash + "&dn=x":             hexHash,
		"magnet:?dn=x&xt=urn:btih:" + strings.ToUpper(hexHash): hexHash,
		"magnet:?xt=urn:btih:" + b32 + "&dn=Some+Name":         hexHash,
		"magnet:?xt=urn:btih:short":                            "",
		"magnet:?dn=x":                                         "",
		"not a magnet":                                         "",
	}
	for in, want := range tests {
		if got := MagnetHash(in); got != want {
			t.Errorf("MagnetHash(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNew(t *testing.T) {
	if _, err := New(Config{Kind: "deluge", URL: "http://x"}); err == nil {
		t.Error("unknown kind")
	}
	for _, u := range []string{"", "ftp://x", "x:8080", "http://"} {
		if _, err := New(Config{Kind: KindQBittorrent, URL: u}); err == nil {
			t.Errorf("url %q accepted", u)
		}
	}
	if !ValidKind("sabnzbd") || ValidKind("x") || Protocol(KindSABnzbd) != "usenet" || Protocol(KindQBittorrent) != "torrent" {
		t.Error("ValidKind or Protocol")
	}
}

// fakeQB behaves like qBittorrent's WebUI: login hands out a cookie, everything else needs it.
type fakeQB struct {
	*httptest.Server
	mu       sync.Mutex
	logins   int
	sid      string
	banned   bool
	added    []map[string]string
	torrents []map[string]any
	deleted  []string
	failAdd  bool
}

func newFakeQB(t *testing.T) *fakeQB {
	f := &fakeQB{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/api/v2/auth/login" {
			_ = r.ParseForm()
			switch {
			case f.banned:
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("Your IP address has been banned after too many failed authentication attempts."))
			case r.Form.Get("username") == "admin" && r.Form.Get("password") == "adminadmin" && r.Header.Get("Referer") != "":
				f.logins++
				f.sid = fmt.Sprintf("sid%d", f.logins)
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: f.sid, Path: "/"})
				_, _ = w.Write([]byte("Ok."))
			default:
				_, _ = w.Write([]byte("Fails."))
			}
			return
		}
		if c, err := r.Cookie("SID"); err != nil || c.Value != f.sid || f.sid == "" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("Forbidden"))
			return
		}
		switch r.URL.Path {
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v4.6.5"))
		case "/api/v2/torrents/add":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				w.WriteHeader(400)
				return
			}
			rec := map[string]string{}
			for k, v := range r.MultipartForm.Value {
				rec[k] = v[0]
			}
			if files := r.MultipartForm.File["torrents"]; len(files) > 0 {
				fh, _ := files[0].Open()
				b, _ := io.ReadAll(fh)
				rec["torrents"] = string(b)
			}
			f.added = append(f.added, rec)
			if f.failAdd {
				_, _ = w.Write([]byte("Fails."))
				return
			}
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			var out []map[string]any
			for _, tr := range f.torrents {
				if c := r.URL.Query().Get("category"); c != "" && tr["category"] != c {
					continue
				}
				if h := r.URL.Query().Get("hashes"); h != "" && !strings.Contains(h, tr["hash"].(string)) {
					continue
				}
				out = append(out, tr)
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/api/v2/torrents/delete":
			_ = r.ParseForm()
			f.deleted = append(f.deleted, r.Form.Get("hashes")+":"+r.Form.Get("deleteFiles"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeQB) client(t *testing.T, pass string) Client {
	c, err := New(Config{Kind: KindQBittorrent, URL: f.URL + "/", Username: "admin", Secret: pass})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestQBittorrentLoginAndRelogin(t *testing.T) {
	f := newFakeQB(t)
	ctx := context.Background()
	c := f.client(t, "adminadmin")

	info, err := c.Test(ctx)
	if err != nil || info.Version != "4.6.5" || f.logins != 1 {
		t.Fatalf("test: %+v %v logins %d", info, err, f.logins)
	}
	// The cookie is reused.
	if _, err := c.Test(ctx); err != nil || f.logins != 1 {
		t.Fatalf("second test: %v logins %d", err, f.logins)
	}
	// The session expires (qBittorrent restart, timeout): 403, then a new login.
	f.mu.Lock()
	f.sid = "expired-elsewhere"
	f.mu.Unlock()
	if _, err := c.Test(ctx); err != nil || f.logins != 2 {
		t.Fatalf("after expiry: %v logins %d", err, f.logins)
	}

	if _, err := f.client(t, "wrong").Test(ctx); !errors.Is(err, ErrAuth) {
		t.Errorf("wrong password: %v", err)
	}
	f.mu.Lock()
	f.banned = true
	f.mu.Unlock()
	if _, err := f.client(t, "adminadmin").Test(ctx); !errors.Is(err, ErrAuth) || !strings.Contains(err.Error(), "banned") {
		t.Errorf("banned: %v", err)
	}
}

func TestQBittorrentAdd(t *testing.T) {
	f := newFakeQB(t)
	ctx := context.Background()
	c := f.client(t, "adminadmin")
	file := torrent("")
	sum := sha1.Sum([]byte(infoDict))
	wantHash := hex.EncodeToString(sum[:])

	ref, err := c.Add(ctx, AddRequest{Title: "x", File: file, Category: "fjolka", SavePath: "/downloads/music", Tag: "fjolka-7"})
	if err != nil || ref != wantHash {
		t.Fatalf("add file: %q %v", ref, err)
	}
	a := f.added[0]
	if a["category"] != "fjolka" || a["savepath"] != "/downloads/music" || a["tags"] != "fjolka-7" || a["torrents"] != string(file) {
		t.Errorf("sent %v", a)
	}

	ref, err = c.Add(ctx, AddRequest{Magnet: "magnet:?xt=urn:btih:8c212779b4abde7c6bc608063a0d008b7e40ce32&dn=x", Category: "fjolka"})
	if err != nil || ref != "8c212779b4abde7c6bc608063a0d008b7e40ce32" {
		t.Fatalf("add magnet: %q %v", ref, err)
	}
	if _, has := f.added[1]["savepath"]; has || f.added[1]["urls"] == "" {
		t.Errorf("magnet request: %v", f.added[1])
	}

	// Not logged in yet is handled inside Add, a refusal is reported.
	f.failAdd = true
	if _, err := c.Add(ctx, AddRequest{File: torrent("7:comment1:x")}); !errors.Is(err, ErrRefused) {
		t.Errorf("refused: %v", err)
	}
	// "Fails." for a torrent the client has already counts as added.
	f.torrents = []map[string]any{{"hash": wantHash, "category": "fjolka", "state": "downloading", "name": "x"}}
	if ref, err := c.Add(ctx, AddRequest{File: file}); err != nil || ref != wantHash {
		t.Errorf("duplicate: %q %v", ref, err)
	}
	if _, err := c.Add(ctx, AddRequest{}); err == nil {
		t.Error("empty add")
	}
}

func TestQBittorrentList(t *testing.T) {
	f := newFakeQB(t)
	f.torrents = []map[string]any{
		{"hash": "AAA1", "name": "Kid A", "state": "downloading", "progress": 0.42, "size": 300, "amount_left": 174, "dlspeed": 2048, "eta": 120, "save_path": "/dl", "content_path": "/dl/Kid A", "tags": "fjolka-3, other", "category": "fjolka"},
		{"hash": "bbb2", "name": "Amnesiac", "state": "stalledUP", "progress": 1, "size": 300, "eta": 8640000, "save_path": "/dl", "content_path": "/dl/Amnesiac", "category": "fjolka"},
		{"hash": "ccc3", "name": "Broken", "state": "missingFiles", "progress": 0.5, "category": "fjolka"},
		{"hash": "ddd4", "name": "Waiting", "state": "queuedDL", "progress": 0, "eta": 8640000, "save_path": "/dl", "category": "fjolka"},
		{"hash": "eee5", "name": "Meta", "state": "metaDL", "category": "fjolka"},
		{"hash": "fff6", "name": "Other", "state": "downloading", "category": "movies"},
	}
	c := f.client(t, "adminadmin")
	items, err := c.List(context.Background(), Query{Category: "fjolka"})
	if err != nil || len(items) != 5 {
		t.Fatalf("%d items, %v", len(items), err)
	}
	by := map[string]Item{}
	for _, it := range items {
		by[it.Ref] = it
	}
	a := by["aaa1"]
	if a.State != Downloading || a.Progress != 0.42 || a.Speed != 2048 || a.ETA != 120 || a.Path != "/dl/Kid A" || len(a.Tags) != 2 || a.Tags[0] != "fjolka-3" {
		t.Errorf("downloading: %+v", a)
	}
	if b := by["bbb2"]; b.State != Completed || b.Progress != 1 || b.ETA != 0 || b.Path != "/dl/Amnesiac" {
		t.Errorf("completed: %+v", b)
	}
	if c3 := by["ccc3"]; c3.State != Failed || c3.Error != "missingFiles" {
		t.Errorf("failed: %+v", c3)
	}
	if d := by["ddd4"]; d.State != Queued || d.ETA != -1 || d.Path != "/dl/Waiting" {
		t.Errorf("queued: %+v", d)
	}
	if e := by["eee5"]; e.State != Downloading {
		t.Errorf("metadata: %+v", e)
	}
	one, err := c.List(context.Background(), Query{Refs: []string{"bbb2"}})
	if err != nil || len(one) != 1 || one[0].Ref != "bbb2" {
		t.Errorf("by hash: %+v %v", one, err)
	}
	for state, want := range map[string]State{"stoppedUP": Completed, "stoppedDL": Downloading, "moving": Downloading, "checkingUP": Completed, "forcedDL": Downloading, "pausedUP": Completed, "error": Failed} {
		if got := qbState(state); got != want {
			t.Errorf("state %s -> %s, want %s", state, got, want)
		}
	}
}

func TestQBittorrentRemove(t *testing.T) {
	f := newFakeQB(t)
	c := f.client(t, "adminadmin")
	if err := c.Remove(context.Background(), "abc", RemoveOptions{DeleteFiles: true, PurgeHistory: true}); err != nil || len(f.deleted) != 1 || f.deleted[0] != "abc:true" {
		t.Errorf("remove: %v %v", f.deleted, err)
	}
	if err := c.Remove(context.Background(), "def", RemoveOptions{}); err != nil || f.deleted[1] != "def:false" {
		t.Errorf("remove: %v %v", f.deleted, err)
	}
}

func TestQBittorrentNotAClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>hello</html>")) }))
	defer srv.Close()
	c, _ := New(Config{Kind: KindQBittorrent, URL: srv.URL})
	if _, err := c.Test(context.Background()); err == nil {
		t.Error("a web page is not qBittorrent")
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	c, _ = New(Config{Kind: KindQBittorrent, URL: url})
	if _, err := c.Test(context.Background()); err == nil || strings.Contains(err.Error(), url) {
		t.Errorf("unreachable: %v", err)
	}
}

// fakeSAB behaves like SABnzbd's API.
type fakeSAB struct {
	*httptest.Server
	mu      sync.Mutex
	calls   []string
	added   []string
	nzb     string
	deleted []string
	// archive holds the archive parameter of each history deletion, "-" when none was sent.
	archive []string
	queue   []map[string]any
	history []map[string]string
	cats    []string
	resumed []string
	// archived is the history archive; asked lists how it was queried.
	archived    []map[string]string
	asked       []string
	failArchive bool
}

const sabNZBKey = "sabnzbkey" // gitleaks:allow

func newFakeSAB(t *testing.T) *fakeSAB {
	f := &fakeSAB{cats: []string{"*", "audio", "fjolka"}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		f.calls = append(f.calls, q.Get("mode"))
		if r.URL.Path != "/api" {
			http.NotFound(w, r)
			return
		}
		if q.Get("output") != "json" {
			w.WriteHeader(400)
			return
		}
		if q.Get("mode") == "version" {
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
			return
		}
		if q.Get("mode") == "auth" {
			switch q.Get("key") {
			case "":
				_, _ = w.Write([]byte(`{"auth":"apikey"}`)) // SABnzbd's answer when no key is asked for
			case "sabkey":
				_, _ = w.Write([]byte(`{"auth":"apikey"}`))
			case sabNZBKey:
				_, _ = w.Write([]byte(`{"auth":"nzbkey"}`))
			default:
				_, _ = w.Write([]byte(`{"auth":"badkey"}`))
			}
			return
		}
		nzbOnly := q.Get("apikey") == sabNZBKey && q.Get("mode") == "addfile"
		if q.Get("apikey") != "sabkey" && !nzbOnly {
			_, _ = w.Write([]byte(`{"status":false,"error":"API Key Incorrect"}`))
			return
		}
		switch q.Get("mode") {
		case "get_cats":
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": f.cats})
		case "addfile":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				_, _ = w.Write([]byte(`{"status":false,"error":"no file"}`))
				return
			}
			fh, _ := r.MultipartForm.File["name"][0].Open()
			b, _ := io.ReadAll(fh)
			f.nzb = string(b)
			f.added = append(f.added, q.Get("nzbname")+"|"+q.Get("cat"))
			_, _ = w.Write([]byte(`{"status":true,"nzo_ids":["SABnzbd_nzo_abc123"]}`))
		case "queue":
			if q.Get("name") == "resume" {
				f.resumed = append(f.resumed, q.Get("value"))
				_, _ = w.Write([]byte(`{"status":true,"nzo_ids":[]}`))
				return
			}
			if q.Get("name") == "delete" {
				f.deleted = append(f.deleted, "queue:"+q.Get("value")+":"+q.Get("del_files"))
				_, _ = w.Write([]byte(`{"status":true,"nzo_ids":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"kbpersec": "512.5", "slots": f.queue}})
		case "history":
			if q.Get("name") == "delete" {
				f.deleted = append(f.deleted, "history:"+q.Get("value")+":"+q.Get("del_files"))
				archive := "-"
				if q.Has("archive") {
					archive = q.Get("archive")
				}
				f.archive = append(f.archive, archive)
				_, _ = w.Write([]byte(`{"status":true}`))
				return
			}
			slots := f.history
			if q.Get("archive") == "1" {
				f.asked = append(f.asked, q.Get("nzo_ids"))
				if f.failArchive {
					_, _ = w.Write([]byte(`{"status":false,"error":"database is locked"}`))
					return
				}
				slots = f.archived
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": slots}})
		default:
			_, _ = w.Write([]byte(`{"status":false,"error":"not implemented"}`))
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSAB) client(t *testing.T, key, cat string) Client {
	c, err := New(Config{Kind: KindSABnzbd, URL: f.URL, Secret: key, Category: cat})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSABnzbdTest(t *testing.T) {
	f := newFakeSAB(t)
	ctx := context.Background()
	info, err := f.client(t, "sabkey", "fjolka").Test(ctx)
	if err != nil || info.Version != "4.3.2" || len(info.Notes) != 0 {
		t.Errorf("test: %+v %v", info, err)
	}
	info, err = f.client(t, "sabkey", "music").Test(ctx)
	if err != nil || len(info.Notes) != 1 || info.Notes[0] != NoteCategoryMissing {
		t.Errorf("missing category: %+v %v", info, err)
	}
	if _, err := f.client(t, "nope", "").Test(ctx); !errors.Is(err, ErrAuth) {
		t.Errorf("wrong key: %v", err)
	}
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }))
	defer html.Close()
	c, _ := New(Config{Kind: KindSABnzbd, URL: html.URL})
	if _, err := c.Test(ctx); !errors.Is(err, ErrNotClient) {
		t.Errorf("html: %v", err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	c, _ = New(Config{Kind: KindSABnzbd, URL: url, Secret: "sabkey"})
	if _, err := c.Test(ctx); err == nil || strings.Contains(err.Error(), "sabkey") {
		t.Errorf("unreachable: %v", err)
	}
}

func TestSABnzbdNZBKey(t *testing.T) {
	f := newFakeSAB(t)
	ctx := context.Background()
	c := f.client(t, sabNZBKey, "music")
	info, err := c.Test(ctx)
	if err != nil || info.Version != "4.3.2" || len(info.Notes) != 1 || info.Notes[0] != NoteNZBKeyOnly {
		t.Fatalf("nzb key test: %+v %v", info, err)
	}
	for _, m := range f.calls {
		if m == "get_cats" {
			t.Errorf("the NZB key can't read categories: %v", f.calls)
		}
	}
	if _, err := c.List(ctx, Query{Category: "music"}); !errors.Is(err, ErrAddOnly) {
		t.Errorf("list with the NZB key: %v", err)
	}
	if err := c.Remove(ctx, "n1", RemoveOptions{DeleteFiles: true, PurgeHistory: true}); err != nil || len(f.deleted) != 0 {
		t.Errorf("remove with the NZB key must do nothing: %v %v", err, f.deleted)
	}
	for _, m := range f.calls {
		if m == "queue" || m == "history" {
			t.Errorf("queue and history are refused for the NZB key: %v", f.calls)
		}
	}
	id, err := c.Add(ctx, AddRequest{Title: "Radiohead-OK_Computer", File: []byte("<nzb/>"), Category: "music"})
	if err != nil || id != "SABnzbd_nzo_abc123" {
		t.Errorf("add with the NZB key: %q %v", id, err)
	}
	// A wrong key is refused, an empty one is never sent.
	if _, err := f.client(t, "wrong", "").Test(ctx); !errors.Is(err, ErrAuth) {
		t.Errorf("bad key: %v", err)
	}
	n := len(f.calls)
	if _, err := f.client(t, "", "").Test(ctx); !errors.Is(err, ErrAuth) {
		t.Errorf("empty key: %v", err)
	}
	if got := f.calls[n:]; len(got) != 1 || got[0] != "version" {
		t.Errorf("an empty key must not be asked about: %v", got)
	}
}

func TestSABnzbdRemove(t *testing.T) {
	f := newFakeSAB(t)
	c := f.client(t, "sabkey", "fjolka")
	ctx := context.Background()
	if err := c.Remove(ctx, "n1", RemoveOptions{DeleteFiles: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, "n2", RemoveOptions{PurgeHistory: true}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.deleted, ","); got != "queue:n1:1,history:n1:1,queue:n2:0,history:n2:0" {
		t.Errorf("deleted: %s", got)
	}
	if got := strings.Join(f.archive, ","); got != "-,0" {
		t.Errorf("archive parameter: %s", got)
	}
}

func TestSABnzbdAdd(t *testing.T) {
	f := newFakeSAB(t)
	c := f.client(t, "sabkey", "fjolka")
	id, err := c.Add(context.Background(), AddRequest{Title: "Radiohead-OK_Computer", File: []byte("<nzb/>"), Category: "fjolka"})
	if err != nil || id != "SABnzbd_nzo_abc123" || f.nzb != "<nzb/>" || f.added[0] != "Radiohead-OK_Computer|fjolka" {
		t.Errorf("add: %q %v %q %v", id, err, f.nzb, f.added)
	}
	if _, err := c.Add(context.Background(), AddRequest{Title: "x"}); err == nil {
		t.Error("add without file")
	}
	if _, err := f.client(t, "bad", "").Add(context.Background(), AddRequest{File: []byte("x")}); !errors.Is(err, ErrAuth) {
		t.Errorf("bad key: %v", err)
	}
}

func TestSABnzbdList(t *testing.T) {
	f := newFakeSAB(t)
	f.queue = []map[string]any{
		{"nzo_id": "n1", "filename": "Kid A", "status": "Downloading", "percentage": "45", "mb": "400.0", "mbleft": "220.0", "timeleft": "0:12:34", "cat": "fjolka"},
		{"nzo_id": "n2", "filename": "Amnesiac", "status": "Queued", "percentage": "0", "mb": "300.0", "mbleft": "300.0", "timeleft": "0:00:00", "cat": "fjolka"},
		{"nzo_id": "n3", "filename": "Hail", "status": "Paused", "percentage": "10", "mb": "300", "mbleft": "270", "timeleft": "1:02:03:04"},
	}
	f.history = []map[string]string{
		{"nzo_id": "h1", "name": "OK Computer", "status": "Completed", "storage": "/complete/OK Computer", "category": "fjolka"},
		{"nzo_id": "h2", "name": "Pablo Honey", "status": "Failed", "fail_message": "Aborted, cannot be completed", "category": "fjolka"},
		{"nzo_id": "h3", "name": "The Bends", "status": "Extracting", "category": "fjolka"},
	}
	items, err := f.client(t, "sabkey", "fjolka").List(context.Background(), Query{Category: "fjolka", Refs: []string{"n1", "h1"}})
	if err != nil || len(items) != 6 {
		t.Fatalf("%d items: %v", len(items), err)
	}
	by := map[string]Item{}
	for _, it := range items {
		by[it.Ref] = it
	}
	if n := by["n1"]; n.State != Downloading || n.Progress != 0.45 || n.ETA != 754 || n.Speed != 524800 || n.Size != 400<<20 {
		t.Errorf("downloading: %+v", n)
	}
	if n := by["n2"]; n.State != Queued || n.Speed != 0 {
		t.Errorf("queued: %+v", n)
	}
	if n := by["n3"]; n.State != Queued || n.ETA != 93784 {
		t.Errorf("paused: %+v", n)
	}
	if h := by["h1"]; h.State != Completed || h.Progress != 1 || h.Path != "/complete/OK Computer" {
		t.Errorf("completed: %+v", h)
	}
	if h := by["h2"]; h.State != Failed || h.Error != "Aborted, cannot be completed" {
		t.Errorf("failed: %+v", h)
	}
	if h := by["h3"]; h.State != Downloading || h.Progress != 0.99 {
		t.Errorf("post-processing: %+v", h)
	}
}

func TestSABnzbdListAsksTheArchive(t *testing.T) {
	f := newFakeSAB(t)
	ctx := context.Background()
	c := f.client(t, "sabkey", "fjolka")
	f.queue = []map[string]any{{"nzo_id": "q", "status": "Queued"}}
	f.history = []map[string]string{{"nzo_id": "h", "status": "Completed"}}
	// A version before 4.3 ignores the parameter and repeats the history.
	f.archived = []map[string]string{{"nzo_id": "a", "status": "Completed", "storage": "/complete/a"}, {"nzo_id": "h", "status": "Completed"}, {"nzo_id": "foreign", "status": "Completed"}}
	if _, err := c.List(ctx, Query{Refs: []string{"q", "h"}}); err != nil || len(f.asked) != 0 {
		t.Errorf("nothing missing: %v %v", f.asked, err)
	}
	items, err := c.List(ctx, Query{Refs: []string{"q", "h", "a", "gone"}})
	if err != nil || len(items) != 3 || items[2].Ref != "a" || items[2].State != Completed || items[2].Path != "/complete/a" {
		t.Errorf("items: %+v %v", items, err)
	}
	if got := strings.Join(f.asked, ";"); got != "a,gone" {
		t.Errorf("asked the archive for %q", got)
	}
	f.failArchive = true
	if _, err := c.List(ctx, Query{Refs: []string{"a"}}); err == nil {
		t.Error("a half answer")
	}
}

func TestSABnzbdRemoveStillThere(t *testing.T) {
	f := newFakeSAB(t)
	ctx := context.Background()
	c := f.client(t, "sabkey", "fjolka")
	purge, archive := RemoveOptions{PurgeHistory: true}, RemoveOptions{}
	f.history = []map[string]string{{"nzo_id": "busy", "status": "Extracting"}}
	for _, o := range []RemoveOptions{purge, archive} {
		if err := c.Remove(ctx, "busy", o); !errors.Is(err, ErrStillThere) {
			t.Errorf("in post-processing, %+v: %v", o, err)
		}
	}
	f.history, f.archived = nil, []map[string]string{{"nzo_id": "old", "status": "Completed"}}
	if err := c.Remove(ctx, "old", purge); !errors.Is(err, ErrStillThere) {
		t.Errorf("still archived: %v", err)
	}
	// Moved to the archive is what an archiving removal is meant to do.
	if err := c.Remove(ctx, "old", archive); err != nil {
		t.Errorf("archived: %v", err)
	}
	f.failArchive = true
	if err := c.Remove(ctx, "x", purge); err == nil || errors.Is(err, ErrStillThere) {
		t.Errorf("failing check: %v", err)
	}
}

func TestSABnzbdDuplicates(t *testing.T) {
	f := newFakeSAB(t)
	ctx := context.Background()
	f.queue = []map[string]any{
		{"nzo_id": "dup", "status": "Paused", "labels": []string{"ENCRYPTED", "DUPLICATE"}},
		{"nzo_id": "german", "status": "Paused", "labels": []string{"DUPLIKAT"}},
		{"nzo_id": "user", "status": "Paused", "labels": []string{}},
		{"nzo_id": "null", "status": "Paused", "labels": nil},
		{"nzo_id": "alt", "status": "Paused", "labels": []string{"ALTERNATIVE"}},
		{"nzo_id": "resumed", "status": "Downloading", "labels": []string{"DUPLICATE"}},
	}
	f.history = []map[string]string{
		{"nzo_id": "failed-dup", "status": "Failed", "fail_message": "Doppelte NZB"},
		{"nzo_id": "failed", "status": "Failed", "fail_message": "Aborted, cannot be completed"},
	}
	c := f.client(t, "sabkey", "fjolka")
	items, err := c.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	var dups []string
	for _, it := range items {
		if it.Duplicate {
			dups = append(dups, it.Ref)
		}
	}
	if got := strings.Join(dups, ","); got != "dup,german,failed-dup" {
		t.Errorf("duplicates: %s", got)
	}
	r, ok := c.(Resumer)
	if !ok {
		t.Fatal("SABnzbd can't resume")
	}
	if err := r.Resume(ctx, "dup"); err != nil || strings.Join(f.resumed, ",") != "dup" {
		t.Errorf("resume: %v %v", f.resumed, err)
	}
}

func TestParseClock(t *testing.T) {
	for in, want := range map[string]int64{"0:12:34": 754, "1:00:00": 3600, "12:34": 754, "1:02:03:04": 93784, "": -1, "abc": -1, "1:x:3": -1} {
		if got := parseClock(in); got != want {
			t.Errorf("parseClock(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var hits int
	target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hits++
		if r.Referer() != "" {
			t.Errorf("referer leaked: %q", r.Referer())
		}
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	for _, cfg := range []Config{{Kind: KindSABnzbd, URL: srv.URL, Secret: "sabkey"}, {Kind: KindQBittorrent, URL: srv.URL, Username: "a", Secret: "b"}} {
		c, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Test(context.Background())
		if err == nil || !strings.Contains(err.Error(), "redirects are not followed") {
			t.Errorf("%s: want a clear redirect error, got %v", cfg.Kind, err)
		}
	}
	if hits != 0 {
		t.Errorf("redirect target was contacted %d times", hits)
	}
}
