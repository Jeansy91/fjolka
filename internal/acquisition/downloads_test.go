package acquisition

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/prowlarr"
)

const testKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=" // 32 bytes, gitleaks:allow (fixed test key)

const (
	okcMBID  = "b1392450-e666-3926-a536-22c65f834433"
	kidAMBID = "c1392450-e666-3926-a536-22c65f834433"
)

// fakeProwlarr answers searches from a table and serves .torrent and .nzb files.
type fakeProwlarr struct {
	*httptest.Server
	mu       sync.Mutex
	results  map[string][]map[string]any // query -> releases
	queries  []string
	down     bool
	badFiles map[string]bool
	// onSearch, if set, runs before a search is answered; several can be in it at once.
	onSearch func(ctx context.Context, query string)
}

func newFakeProwlarr(t *testing.T) *fakeProwlarr {
	f := &fakeProwlarr{results: map[string][]map[string]any{}, badFiles: map[string]bool{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		hook := f.onSearch
		f.mu.Unlock()
		if hook != nil && r.URL.Path == "/api/v1/search" {
			hook(r.Context(), r.URL.Query().Get("query"))
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			name := strings.TrimPrefix(r.URL.Path, "/dl/")
			switch {
			case f.badFiles[name]:
				_, _ = w.Write([]byte("<html>captcha</html>"))
			case strings.HasPrefix(name, "nzb"):
				_, _ = w.Write([]byte(`<?xml version="1.0"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"></nzb>`))
			default:
				_, _ = w.Write(torrentFile(name))
			}
			return
		}
		if r.Header.Get("X-Api-Key") != "prowlarr-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/api/v1/search":
			q := r.URL.Query().Get("query")
			f.queries = append(f.queries, q)
			_ = json.NewEncoder(w).Encode(f.results[q])
		case "/api/v1/indexer":
			_, _ = w.Write([]byte(`[{"id":1,"name":"A","enable":true,"protocol":"torrent"},{"id":2,"name":"B","enable":false,"protocol":"usenet"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func torrentFile(name string) []byte {
	return []byte(fmt.Sprintf("d8:announce3:foo4:infod6:lengthi1e4:name%d:%s12:piece lengthi16384e6:pieces20:01234567890123456789ee", len(name), name))
}

func torrentHash(name string) string {
	h, _ := downloadclient.TorrentHash(torrentFile(name))
	return h
}

// rel makes a Prowlarr result. file is the name under /dl/.
func (f *fakeProwlarr) rel(id int, title, protocol, file string, size int64, seeders int) map[string]any {
	r := map[string]any{
		"guid": fmt.Sprintf("guid-%d", id), "title": title, "size": size, "indexerId": 1, "indexer": "Fictional Tracker",
		"protocol": protocol, "publishDate": "2026-12-01T10:00:00Z",
		"downloadUrl": f.URL + "/dl/" + file + "?apikey=prowlarr-key",
		"categories":  []map[string]any{{"id": 3040, "name": "Audio/Lossless"}},
	}
	if protocol == "torrent" {
		r["seeders"], r["leechers"] = seeders, 1
	}
	return r
}

func (f *fakeProwlarr) set(query string, rels ...map[string]any) {
	f.mu.Lock()
	f.results[query] = rels
	f.mu.Unlock()
}

func (f *fakeProwlarr) queryLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.queries, "|")
}

// fakeQB is a qBittorrent that accepts any login.
type fakeQB struct {
	*httptest.Server
	mu       sync.Mutex
	torrents map[string]map[string]any // hash -> fields
	added    []map[string]string
	deleted  []string
	down     bool
}

func newFakeQB(t *testing.T) *fakeQB {
	f := &fakeQB{torrents: map[string]map[string]any{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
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
				h, _ := downloadclient.TorrentHash(b)
				rec["hash"] = h
				f.torrents[h] = map[string]any{"hash": h, "name": "t", "state": "downloading", "progress": 0.0, "size": 100, "category": rec["category"], "tags": rec["tags"], "eta": 8640000}
			}
			f.added = append(f.added, rec)
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			out := []map[string]any{}
			for _, tr := range f.torrents {
				out = append(out, tr)
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/api/v2/torrents/delete":
			_ = r.ParseForm()
			f.deleted = append(f.deleted, r.Form.Get("hashes")+":"+r.Form.Get("deleteFiles"))
			delete(f.torrents, r.Form.Get("hashes"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeQB) update(hash string, fields map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, v := range fields {
		f.torrents[hash][k] = v
	}
}

func (f *fakeQB) addedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.added)
}

// fakeSAB is a SABnzbd.
type fakeSAB struct {
	*httptest.Server
	mu      sync.Mutex
	queue   []map[string]any
	history []map[string]string
	// archived is the history archive.
	archived []map[string]string
	added    []string
	// resumed lists the jobs that were told to go on.
	resumed []string
	// failDelete makes every deletion fail.
	failDelete bool
	// failArchive makes listing the archive fail.
	failArchive bool
	modes       []string
	// deleted lists deletions as mode:id:del_files, with :archive=x when that was sent.
	deleted []string
}

const sabNZBKey = "sab-nzb-key" // gitleaks:allow

func newFakeSAB(t *testing.T) *fakeSAB {
	f := &fakeSAB{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		if q.Get("mode") == "version" {
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
			return
		}
		if q.Get("mode") == "auth" {
			switch q.Get("key") {
			case "sab-key":
				_, _ = w.Write([]byte(`{"auth":"apikey"}`))
			case sabNZBKey:
				_, _ = w.Write([]byte(`{"auth":"nzbkey"}`))
			default:
				_, _ = w.Write([]byte(`{"auth":"badkey"}`))
			}
			return
		}
		// The NZB key may only add downloads.
		if k := q.Get("apikey"); k != "sab-key" && (k != sabNZBKey || q.Get("mode") != "addfile") {
			_, _ = w.Write([]byte(`{"status":false,"error":"API Key Incorrect"}`))
			return
		}
		f.modes = append(f.modes, q.Get("mode"))
		if q.Get("name") == "resume" {
			f.resumed = append(f.resumed, q.Get("value"))
			_, _ = w.Write([]byte(`{"status":true}`))
			return
		}
		if q.Get("name") == "delete" {
			if f.failDelete {
				_, _ = w.Write([]byte(`{"status":false,"error":"disk trouble"}`))
				return
			}
			d := q.Get("mode") + ":" + q.Get("value") + ":" + q.Get("del_files")
			if q.Has("archive") {
				d += ":archive=" + q.Get("archive")
			}
			f.deleted = append(f.deleted, d)
			f.delete(q.Get("mode"), q.Get("value"), q.Get("archive") == "0")
			_, _ = w.Write([]byte(`{"status":true}`))
			return
		}
		switch q.Get("mode") {
		case "get_cats":
			_, _ = w.Write([]byte(`{"categories":["*","fjolka"]}`))
		case "addfile":
			f.added = append(f.added, q.Get("cat"))
			_, _ = fmt.Fprintf(w, `{"status":true,"nzo_ids":["SABnzbd_nzo_%d"]}`, len(f.added))
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"slots": f.queue}})
		case "history":
			slots := f.history
			if q.Get("archive") == "1" {
				if f.failArchive {
					_, _ = w.Write([]byte(`{"status":false,"error":"database is locked"}`))
					return
				}
				slots = f.archived
			}
			if ids := q.Get("nzo_ids"); ids != "" {
				slots = slices.DeleteFunc(slices.Clone(slots), func(s map[string]string) bool {
					return !slices.Contains(strings.Split(ids, ","), s["nzo_id"])
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": slots}})
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// delete does what SABnzbd does: a job in post-processing stays, and a history
// entry deleted without archive=0 moves to the archive.
func (f *fakeSAB) delete(mode, ref string, purge bool) {
	if mode == "queue" {
		f.queue = slices.DeleteFunc(f.queue, func(s map[string]any) bool { return s["nzo_id"] == ref })
		return
	}
	is := func(s map[string]string) bool { return s["nzo_id"] == ref }
	i := slices.IndexFunc(f.history, is)
	if i >= 0 {
		if st := f.history[i]["status"]; st != "Completed" && st != "Failed" {
			return
		}
		if !purge {
			f.archived = append(f.archived, f.history[i])
		}
		f.history = slices.Delete(f.history, i, i+1)
	}
	if purge {
		f.archived = slices.DeleteFunc(f.archived, is)
	}
}

// dlEnv is an environment with Prowlarr, qBittorrent and SABnzbd fakes.
type dlEnv struct {
	*env
	prowlarr *fakeProwlarr
	qb       *fakeQB
	sab      *fakeSAB
}

func newDLEnv(t *testing.T) *dlEnv {
	t.Helper()
	e := newEnv(t, true)
	keys, err := auth.NewKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.keys = keys
	e.svc.searchInterval = -1
	d := &dlEnv{env: e, prowlarr: newFakeProwlarr(t), qb: newFakeQB(t), sab: newFakeSAB(t)}
	return d
}

func (d *dlEnv) configure(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	key := "prowlarr-key"
	if _, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: &d.prowlarr.URL, APIKey: &key}); err != nil {
		t.Fatal(err)
	}
	d.addClients(t)
}

func (d *dlEnv) addClients(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, in := range []ClientInput{
		{Kind: ptr("qbittorrent"), Name: ptr("qBittorrent"), URL: &d.qb.URL, Username: ptr("admin"), Secret: ptr("pw"), Category: ptr("fjolka"), SavePath: ptr("/downloads/music")},
		{Kind: ptr("sabnzbd"), Name: ptr("SABnzbd"), URL: &d.sab.URL, Secret: ptr("sab-key"), Category: ptr("fjolka"), Priority: ptr(2)},
	} {
		if _, err := d.svc.CreateDownloadClient(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func (d *dlEnv) want(t *testing.T, mbid, artist, title, date string) {
	t.Helper()
	d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, primary_type, first_release_date, requested_by)
		VALUES ($1, $2, $3, 'Album', $4, $5)`, mbid, title, artist, date, d.anna.ID)
}

func (d *dlEnv) wanted(t *testing.T, mbid string) Wanted {
	t.Helper()
	list, err := d.svc.WantedAlbums(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range list {
		if w.MBID == mbid {
			return w
		}
	}
	t.Fatalf("%s is not wanted", mbid)
	return Wanted{}
}

func (d *dlEnv) run(t *testing.T) time.Duration {
	t.Helper()
	return d.svc.RunOnce(context.Background())
}

func (d *dlEnv) advance(dur time.Duration) { *d.now = d.now.Add(dur) }

const mb = 1 << 20

func TestSecretsAreEncryptedAndHidden(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	key := "prowlarr-key"
	cfg, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: ptr(d.prowlarr.URL + "/"), APIKey: &key})
	if err != nil || !cfg.APIKeySet || cfg.URL != d.prowlarr.URL || !cfg.Enabled {
		t.Fatalf("config: %+v %v", cfg, err)
	}
	if b, _ := json.Marshal(cfg); strings.Contains(string(b), key) {
		t.Errorf("config JSON leaks the key: %s", b)
	}
	var enc []byte
	var keyID string
	if err := d.pool.QueryRow(ctx, `SELECT api_key_enc, key_id FROM prowlarr_config`).Scan(&enc, &keyID); err != nil {
		t.Fatal(err)
	}
	if len(enc) == 0 || strings.Contains(string(enc), key) || keyID == "" {
		t.Errorf("stored key: %q id %q", enc, keyID)
	}

	// An update without a key keeps it; clearing removes it.
	cfg, err = d.svc.SetProwlarrConfig(ctx, ProwlarrInput{Enabled: ptr(false)})
	if err != nil || !cfg.APIKeySet || cfg.Enabled {
		t.Errorf("keep key: %+v %v", cfg, err)
	}
	if _, err := d.svc.prowlarrClient(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("disabled prowlarr: %v", err)
	}
	cfg, _ = d.svc.SetProwlarrConfig(ctx, ProwlarrInput{ClearAPIKey: true})
	if cfg.APIKeySet {
		t.Error("key not cleared")
	}
	if _, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: ptr("ftp://x")}); err == nil {
		t.Error("bad url accepted")
	}

	// Download clients.
	c, err := d.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("qbittorrent"), Name: ptr("qb"), URL: &d.qb.URL, Username: ptr("admin"), Secret: ptr("hunter2")})
	if err != nil || !c.SecretSet || c.Category != "fjolka" || !c.Enabled || c.Priority != 1 {
		t.Fatalf("client: %+v %v", c, err)
	}
	if b, _ := json.Marshal(c); strings.Contains(string(b), "hunter2") {
		t.Errorf("client JSON leaks the secret: %s", b)
	}
	if err := d.pool.QueryRow(ctx, `SELECT secret_enc FROM download_clients WHERE id = $1`, c.ID).Scan(&enc); err != nil || strings.Contains(string(enc), "hunter2") || len(enc) == 0 {
		t.Errorf("stored secret %q %v", enc, err)
	}
	c, err = d.svc.UpdateDownloadClient(ctx, c.ID, ClientInput{Name: ptr("qb 2"), Priority: ptr(3)})
	if err != nil || !c.SecretSet || c.Name != "qb 2" || c.Priority != 3 {
		t.Fatalf("update: %+v %v", c, err)
	}
	if res, err := d.svc.TestDownloadClient(ctx, c.ID, ClientInput{}); err != nil || !res.OK || res.Version != "4.6.5" {
		t.Errorf("test with the stored secret: %+v %v", res, err)
	}
	if _, err := d.svc.UpdateDownloadClient(ctx, c.ID, ClientInput{Kind: ptr("sabnzbd")}); err == nil {
		t.Error("kind changed")
	}
	c, _ = d.svc.UpdateDownloadClient(ctx, c.ID, ClientInput{ClearSecret: true})
	if c.SecretSet {
		t.Error("secret not cleared")
	}
	if _, err := d.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("qbittorrent"), Name: ptr("QB 2"), URL: &d.qb.URL}); !errors.Is(err, ErrDuplicateName) {
		t.Errorf("duplicate name: %v", err)
	}
	for name, in := range map[string]ClientInput{
		"no name": {Kind: ptr("sabnzbd"), URL: &d.sab.URL}, "bad kind": {Kind: ptr("deluge"), Name: ptr("x"), URL: &d.sab.URL},
		"bad url": {Kind: ptr("sabnzbd"), Name: ptr("x"), URL: ptr("sab:8080")}, "bad priority": {Kind: ptr("sabnzbd"), Name: ptr("x"), URL: &d.sab.URL, Priority: ptr(0)},
	} {
		if _, err := d.svc.CreateDownloadClient(ctx, in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	noKey := New(Options{Pool: d.pool, Settings: d.svc.settings})
	if _, err := noKey.CreateDownloadClient(ctx, ClientInput{Kind: ptr("sabnzbd"), Name: ptr("y"), URL: &d.sab.URL, Secret: ptr("k")}); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a secret key: %v", err)
	}
	if err := d.svc.DeleteDownloadClient(ctx, c.ID); err != nil {
		t.Error(err)
	}
	if err := d.svc.DeleteDownloadClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestReencryptSecrets(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The server starts without FJOLKA_SECRET_KEY: a key is generated and kept in the database.
	dbKeys, err := auth.LoadKeys(ctx, d.pool, "", log)
	if err != nil {
		t.Fatal(err)
	}
	d.svc.keys = dbKeys
	d.configure(t)
	idOf := func() string {
		var id string
		if err := d.pool.QueryRow(ctx, `SELECT key_id FROM prowlarr_config`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if idOf() != dbKeys.ID() {
		t.Fatalf("sealed with %q, not %q", idOf(), dbKeys.ID())
	}
	// Later FJOLKA_SECRET_KEY is set: the secrets move to the new key and still work.
	envKeys, err := auth.LoadKeys(ctx, d.pool, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)), log)
	if err != nil {
		t.Fatal(err)
	}
	d.svc.keys = envKeys
	if err := d.svc.ReencryptSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	if idOf() != envKeys.ID() || idOf() == dbKeys.ID() {
		t.Errorf("after re-encryption: %q", idOf())
	}
	var stale int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM download_clients WHERE key_id <> $1 AND secret_enc IS NOT NULL`, envKeys.ID()).Scan(&stale); err != nil || stale != 0 {
		t.Errorf("%d clients still on the old key (%v)", stale, err)
	}
	if res, err := d.svc.TestProwlarr(ctx, "", ""); err != nil || !res.OK {
		t.Errorf("prowlarr with the new key: %+v %v", res, err)
	}
	if res, err := d.svc.TestDownloadClient(ctx, 0, ClientInput{}); err != nil || res.OK {
		_ = res // no kind given: invalid
	}
	// A secret sealed with a key the server doesn't have can't be read, nothing else breaks.
	lonely, _ := auth.NewKeys(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	d.svc.keys = lonely
	if err := d.svc.ReencryptSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.prowlarrClient(ctx); err == nil {
		t.Error("a secret sealed with an unknown key should not decrypt")
	}
}

func TestTestProwlarr(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	res, err := d.svc.TestProwlarr(ctx, d.prowlarr.URL, "prowlarr-key")
	if err != nil || !res.OK || res.Indexers != 2 || res.Enabled != 1 {
		t.Errorf("good: %+v %v", res, err)
	}
	if res, _ = d.svc.TestProwlarr(ctx, d.prowlarr.URL, "wrong"); res.OK || res.Code != "unauthorized" {
		t.Errorf("wrong key: %+v", res)
	}
	if res, _ = d.svc.TestProwlarr(ctx, "", ""); res.OK || res.Code != "invalid" {
		t.Errorf("nothing: %+v", res)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	if res, _ = d.svc.TestProwlarr(ctx, url, "prowlarr-key"); res.OK || res.Code != "unreachable" || strings.Contains(res.Message, "prowlarr-key") {
		t.Errorf("unreachable: %+v", res)
	}
	// Empty fields use what is stored.
	d.configure(t)
	if res, _ = d.svc.TestProwlarr(ctx, "", ""); !res.OK {
		t.Errorf("stored: %+v", res)
	}
	if res, err := d.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &d.sab.URL, Secret: ptr("sab-key"), Category: ptr("music")}); err != nil || !res.OK || len(res.Notes) != 1 {
		t.Errorf("sab test: %+v %v", res, err)
	}
	if res, _ := d.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &d.sab.URL, Secret: ptr("bad")}); res.OK || res.Code != "unauthorized" {
		t.Errorf("sab wrong key: %+v", res)
	}
	if _, err := d.svc.TestDownloadClient(ctx, 999, ClientInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown client: %v", err)
	}
}

func TestProfiles(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	list, err := d.svc.Profiles(ctx)
	if err != nil || len(list) != 2 || !list[0].Default || list[0].Name != "Verlustfrei bevorzugt" || list[0].Formats[0] != "flac24" || list[0].Cutoff != "flac" ||
		list[1].Name != "Nur verlustfrei" || list[1].Default {
		t.Fatalf("seeded profiles: %+v %v", list, err)
	}

	p, err := d.svc.CreateProfile(ctx, ProfileInput{Name: ptr(" Unterwegs "), Formats: &[]string{"mp3_v0", "mp3_320"}, Cutoff: ptr("mp3_v0"), MinSeeders: ptr(3),
		PreferredWords: &[]string{" Remastered ", "remastered", "WEB"}, IgnoredWords: &[]string{"MQA"}})
	if err != nil || p.Name != "Unterwegs" || p.Default || p.MinSeeders != 3 || len(p.PreferredWords) != 2 || p.PreferredWords[0] != "remastered" || p.IgnoredWords[0] != "mqa" {
		t.Fatalf("create: %+v %v", p, err)
	}
	bad := map[string]ProfileInput{
		"no name":        {Formats: &[]string{"flac"}},
		"no formats":     {Name: ptr("x"), Formats: &[]string{}},
		"unknown format": {Name: ptr("x"), Formats: &[]string{"wav"}},
		"duplicate":      {Name: ptr("x"), Formats: &[]string{"flac", "flac"}},
		"cutoff outside": {Name: ptr("x"), Formats: &[]string{"flac"}, Cutoff: ptr("mp3_320")},
		"seeders":        {Name: ptr("x"), Formats: &[]string{"flac"}, MinSeeders: ptr(-1)},
		"size too low":   {Name: ptr("x"), Formats: &[]string{"flac"}, MaxSizePercent: ptr(49)},
		"size too high":  {Name: ptr("x"), Formats: &[]string{"flac"}, MaxSizePercent: ptr(1001)},
		"size negative":  {Name: ptr("x"), Formats: &[]string{"flac"}, MaxSizePercent: ptr(-1)},
		"long word":      {Name: ptr("x"), Formats: &[]string{"flac"}, IgnoredWords: &[]string{strings.Repeat("a", 61)}},
	}
	for name, in := range bad {
		var bp ErrBadProfile
		if _, err := d.svc.CreateProfile(ctx, in); !errors.As(err, &bp) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := d.svc.CreateProfile(ctx, ProfileInput{Name: ptr("unterwegs"), Formats: &[]string{"flac"}}); !errors.Is(err, ErrDuplicateName) {
		t.Errorf("duplicate name: %v", err)
	}
	p, err = d.svc.UpdateProfile(ctx, p.ID, ProfileInput{Formats: &[]string{"mp3_320", "mp3_v0", "aac_256"}, Cutoff: ptr("")})
	if err != nil || len(p.Formats) != 3 || p.Formats[0] != "mp3_320" || p.Cutoff != "" || p.Name != "Unterwegs" {
		t.Errorf("update: %+v %v", p, err)
	}
	// The size limit: 100 for existing and new profiles, kept by partial updates.
	if list[0].MaxSizePercent != 100 || list[1].MaxSizePercent != 100 || p.MaxSizePercent != 100 {
		t.Errorf("default size limit: %d %d %d", list[0].MaxSizePercent, list[1].MaxSizePercent, p.MaxSizePercent)
	}
	for _, n := range []int{50, 1000, 0} {
		if _, err := d.svc.UpdateProfile(ctx, p.ID, ProfileInput{MaxSizePercent: ptr(n)}); err != nil {
			t.Fatalf("size limit %d: %v", n, err)
		}
		u, err := d.svc.UpdateProfile(ctx, p.ID, ProfileInput{MinSeeders: ptr(3)})
		if err != nil || u.MaxSizePercent != n {
			t.Errorf("size limit %d after another update: %d %v", n, u.MaxSizePercent, err)
		}
	}
	var bp ErrBadProfile
	if _, err := d.svc.UpdateProfile(ctx, p.ID, ProfileInput{MaxSizePercent: ptr(49)}); !errors.As(err, &bp) {
		t.Errorf("update to 49: %v", err)
	}
	if _, err := d.svc.UpdateProfile(ctx, 9999, ProfileInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update unknown: %v", err)
	}

	// The default can't be deleted; switch it first.
	if err := d.svc.DeleteProfile(ctx, list[0].ID); !errors.Is(err, ErrDefaultProfile) {
		t.Errorf("delete default: %v", err)
	}
	if err := d.svc.SetDefaultProfile(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.svc.SetDefaultProfile(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("default unknown: %v", err)
	}
	list, _ = d.svc.Profiles(ctx)
	defaults := 0
	for _, x := range list {
		if x.Default {
			defaults++
			if x.ID != p.ID {
				t.Errorf("default is %s", x.Name)
			}
		}
	}
	if defaults != 1 || !list[0].Default {
		t.Errorf("defaults: %+v", list)
	}

	// An album's own profile; deleting the profile makes it use the default.
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	other := list[1].ID
	if err := d.svc.SetWantedProfile(ctx, okcMBID, &other); err != nil {
		t.Fatal(err)
	}
	if w := d.wanted(t, okcMBID); w.ProfileID == nil || *w.ProfileID != other {
		t.Errorf("profile of album: %+v", w.ProfileID)
	}
	if err := d.svc.SetWantedProfile(ctx, okcMBID, ptr(int64(9999))); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown profile: %v", err)
	}
	if err := d.svc.SetWantedProfile(ctx, kidAMBID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown album: %v", err)
	}
	if err := d.svc.DeleteProfile(ctx, other); err != nil {
		t.Fatal(err)
	}
	if w := d.wanted(t, okcMBID); w.ProfileID != nil {
		t.Error("profile reference stays after delete")
	}
}

// okcReleases is a typical result list for OK Computer.
func (d *dlEnv) okcReleases() []map[string]any {
	p := d.prowlarr
	return []map[string]any{
		p.rel(1, "Radiohead - OK Computer (1997) [MP3 320]", "torrent", "mp3", 110*mb, 200),
		p.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25),
		p.rel(3, "Radiohead - Discography (1993-2016) [FLAC]", "torrent", "disco", 9000*mb, 80),
		p.rel(4, "Radiohead - Kid A (2000) [FLAC]", "torrent", "kida", 300*mb, 90),
		p.rel(5, "Radiohead - OK Computer (1997) [FLAC 24bit 96kHz]", "torrent", "flac24", 1100*mb, 4),
	}
}

func TestAutomaticSearchAndDownload(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.okcReleases()...)

	if wait := d.run(t); wait > searchPause {
		t.Errorf("after a search the next round comes soon, got %v", wait)
	}
	w := d.wanted(t, okcMBID)
	if w.Status != "downloading" || w.Download == nil || w.Download.Status != "queued" || w.Download.Format != "flac" || w.Download.FormatLabel != "FLAC" {
		t.Fatalf("album after search: %+v %+v", w, w.Download)
	}
	// Default profile: cutoff FLAC, so FLAC wins over MP3 320 and over the 24 bit one with few seeders.
	hash := torrentHash("flac")
	d.qb.mu.Lock()
	rec := d.qb.added[0]
	_, known := d.qb.torrents[hash]
	d.qb.mu.Unlock()
	if rec["category"] != "fjolka" || rec["savepath"] != "/downloads/music" || !strings.HasPrefix(rec["tags"], "fjolka-") || !known {
		t.Errorf("sent to qBittorrent: %v known %v", rec, known)
	}
	if got := d.prowlarr.queryLog(); got != "radiohead ok computer" {
		t.Errorf("queries: %q (the second one is only for when nothing is found)", got)
	}
	list, err := d.svc.Downloads(ctx, 0)
	if err != nil || len(list) != 1 || list[0].Title != "Radiohead - OK Computer (1997) [FLAC]" || list[0].Client != "qBittorrent" || list[0].Album != "OK Computer" || list[0].Indexer != "Fictional Tracker" {
		t.Fatalf("downloads: %+v %v", list, err)
	}
	if r := list[0].Redact(); r.Title != "" || r.Client != "" || r.Indexer != "" || r.Error != "" || r.Album != "OK Computer" {
		t.Errorf("redacted: %+v", r)
	}
	if mine, _ := d.svc.Downloads(ctx, d.anna.ID); len(mine) != 1 {
		t.Errorf("own downloads: %d", len(mine))
	}
	if other, _ := d.svc.Downloads(ctx, d.admin.ID); len(other) != 0 {
		t.Errorf("somebody else's downloads: %d", len(other))
	}

	// Progress.
	d.qb.update(hash, map[string]any{"state": "downloading", "progress": 0.42, "dlspeed": 1000, "eta": 90})
	if wait := d.run(t); wait != activeInterval {
		t.Errorf("while downloading the job checks every %v, got %v", activeInterval, wait)
	}
	w = d.wanted(t, okcMBID)
	if w.Download.Status != "downloading" || w.Download.Progress < 0.419 || w.Download.Progress > 0.421 || w.Download.ETA != 90 || w.Download.Speed != 1000 {
		t.Errorf("progress: %+v", w.Download)
	}
	// Finished.
	d.qb.update(hash, map[string]any{"state": "stalledUP", "progress": 1.0, "content_path": "/downloads/music/Radiohead - OK Computer"})
	if wait := d.run(t); wait != idleInterval {
		t.Errorf("with nothing to do the job waits %v, got %v", idleInterval, wait)
	}
	w = d.wanted(t, okcMBID)
	if w.Status != "downloading" || w.Download.Status != "completed" || w.Download.Progress != 1 {
		t.Errorf("completed: %+v %+v", w, w.Download)
	}
	dl, _ := d.svc.Downloads(ctx, 0)
	if dl[0].Path != "/downloads/music/Radiohead - OK Computer" || dl[0].CompletedAt == nil {
		t.Errorf("path: %+v", dl[0])
	}
	// A finished download isn't searched or polled again.
	before := d.qb.addedCount()
	d.run(t)
	if d.qb.addedCount() != before {
		t.Error("added again")
	}
}

func TestNoResultsBacksOff(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	// Nothing at all: the second query (title only) is tried too.
	d.run(t)
	if got := d.prowlarr.queryLog(); got != "radiohead ok computer|ok computer" {
		t.Errorf("queries: %q", got)
	}
	w := d.wanted(t, okcMBID)
	if w.Status != "wanted" || w.Detail != "no_results" || w.Attempts != 1 || w.NextSearchAt == nil || w.NextSearchAt.Sub(*d.now) != 30*time.Minute {
		t.Fatalf("after first search: %+v", w)
	}
	// Not due yet: no new search.
	d.run(t)
	if n := len(strings.Split(d.prowlarr.queryLog(), "|")); n != 2 {
		t.Errorf("searched again too early (%d queries)", n)
	}
	d.advance(31 * time.Minute)
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(4, "Radiohead - Kid A (2000) [FLAC]", "torrent", "kida", 300*mb, 90))
	d.run(t)
	w = d.wanted(t, okcMBID)
	if w.Detail != "only_rejected" || w.Attempts != 2 || w.NextSearchAt.Sub(*d.now) != 2*time.Hour {
		t.Errorf("after second search: %+v", w)
	}
	d.advance(3 * time.Hour)
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Attempts != 3 || w.NextSearchAt.Sub(*d.now) != 6*time.Hour {
		t.Errorf("after third search: %+v", w)
	}
	// An admin's retry searches at once and resets the counter.
	if err := d.svc.Retry(context.Background(), okcMBID, false); err != nil {
		t.Fatal(err)
	}
	if w = d.wanted(t, okcMBID); w.Attempts != 0 || w.NextSearchAt != nil || w.Detail != "" {
		t.Errorf("after retry: %+v", w)
	}
	if err := d.svc.Retry(context.Background(), kidAMBID, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("retry unknown: %v", err)
	}
}

func TestBackoffSchedule(t *testing.T) {
	for attempts, want := range map[int]time.Duration{1: 30 * time.Minute, 2: 2 * time.Hour, 3: 6 * time.Hour, 9: 6 * time.Hour, 10: 24 * time.Hour, 50: 24 * time.Hour} {
		if got := backoff(attempts); got != want {
			t.Errorf("backoff(%d) = %v, want %v", attempts, got, want)
		}
	}
}

func TestNotConfiguredAndErrors(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Status != "wanted" || w.Detail != "not_configured" || w.Attempts != 0 {
		t.Errorf("not configured: %+v", w)
	}
	if ok, _ := d.svc.Configured(ctx); ok {
		t.Error("configured without anything set up")
	}
	d.configure(t)
	if ok, _ := d.svc.Configured(ctx); !ok {
		t.Error("not configured")
	}
	in, _ := d.svc.Info(ctx, d.admin)
	if !in.DownloadsConfigured {
		t.Error("info does not say downloads are configured")
	}
	// Prowlarr down: the album waits and the attempt isn't counted.
	d.advance(time.Hour)
	d.prowlarr.mu.Lock()
	d.prowlarr.down = true
	d.prowlarr.mu.Unlock()
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Status != "wanted" || w.Detail != "search_error" || w.Attempts != 0 {
		t.Errorf("prowlarr down: %+v", w)
	}
	// qBittorrent down while a release was found: the album keeps waiting.
	d.advance(time.Hour)
	d.prowlarr.mu.Lock()
	d.prowlarr.down = false
	d.prowlarr.mu.Unlock()
	d.prowlarr.set("radiohead ok computer", d.okcReleases()...)
	d.qb.mu.Lock()
	d.qb.down = true
	d.qb.mu.Unlock()
	d.run(t)
	w := d.wanted(t, okcMBID)
	if w.Status != "wanted" || w.Detail != "send_failed" {
		t.Errorf("client down: %+v", w)
	}
	if dl, _ := d.svc.Downloads(ctx, 0); len(dl) != 0 {
		t.Errorf("a download was recorded: %+v", dl)
	}
	d.qb.mu.Lock()
	d.qb.down = false
	d.qb.mu.Unlock()
	d.advance(time.Hour)
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Status != "downloading" {
		t.Errorf("after the client is back: %+v", w)
	}
}

func TestFailedDownloadTriesNextBest(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.okcReleases()...)
	d.run(t)
	flac := torrentHash("flac")
	// The torrent errors out: it is blocklisted, removed from the client, and the next best one (24 bit) is sent.
	d.qb.update(flac, map[string]any{"state": "missingFiles", "progress": 0.3})
	d.run(t)
	w := d.wanted(t, okcMBID)
	dl, _ := d.svc.Downloads(ctx, 0)
	if w.Status != "downloading" || w.Download == nil || w.Download.Format != "flac24" {
		t.Fatalf("after the first failure: %+v %+v", w, w.Download)
	}
	failed := 0
	for _, x := range dl {
		if x.Status == "failed" {
			failed++
			if x.Error != "missingFiles" || x.Title != "Radiohead - OK Computer (1997) [FLAC]" {
				t.Errorf("failed download: %+v", x)
			}
		}
	}
	if failed != 1 {
		t.Errorf("%d failed downloads in %+v", failed, dl)
	}
	var broken int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE broken OR purge_pending`).Scan(&broken); err != nil || broken != 0 {
		t.Errorf("a torrent error says nothing about the release: %d %v", broken, err)
	}
	d.qb.mu.Lock()
	removed := strings.Join(d.qb.deleted, ",")
	d.qb.mu.Unlock()
	if removed != flac+":true" {
		t.Errorf("removed from the client: %q", removed)
	}
	// The interactive search shows the blocklisted release as rejected.
	res, err := d.svc.SearchAlbum(ctx, okcMBID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Results {
		if c.Title == "Radiohead - OK Computer (1997) [FLAC]" && (c.Accepted || !hasRejection(c, "blocklisted")) {
			t.Errorf("failed release is not blocklisted: %+v", c)
		}
	}
	// Two more failures: the album stops being searched and shows as failed.
	d.qb.update(torrentHash("flac24"), map[string]any{"state": "error"})
	d.run(t) // 24 bit fails; the next best (MP3 320) is sent
	if w = d.wanted(t, okcMBID); w.Status != "downloading" || w.Download.Format != "mp3_320" {
		t.Fatalf("after the second failure: %+v %+v", w, w.Download)
	}
	d.qb.update(torrentHash("mp3"), map[string]any{"state": "error"})
	d.run(t)
	w = d.wanted(t, okcMBID)
	if w.Status != "failed" || w.Detail != "download_failed" {
		t.Errorf("after the third failure: %+v", w)
	}
	// Retry clears the blocklist on request and searches again.
	if err := d.svc.Retry(ctx, okcMBID, true); err != nil {
		t.Fatal(err)
	}
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Status != "downloading" || w.Download.Format != "flac" {
		t.Errorf("after retry: %+v %+v", w, w.Download)
	}
	if err := d.svc.Retry(ctx, okcMBID, false); !errors.Is(err, ErrActiveDownload) {
		t.Errorf("retry while downloading: %v", err)
	}
}

func hasRejection(c Candidate, code string) bool {
	for _, r := range c.Rejections {
		if r.Code == code {
			return true
		}
	}
	return false
}

func TestMissingFromClient(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25))
	d.run(t)
	d.qb.mu.Lock()
	d.qb.torrents = map[string]map[string]any{} // somebody removed it
	d.qb.mu.Unlock()
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Status != "downloading" {
		t.Errorf("a fresh download gets time to appear: %+v", w)
	}
	d.advance(4 * time.Minute)
	d.run(t)
	dl, _ := d.svc.Downloads(context.Background(), 0)
	if len(dl) == 0 || dl[0].Status != "failed" || !strings.Contains(dl[0].Error, "gone") {
		t.Errorf("vanished download: %+v", dl)
	}
	// The album went back to the search in the same round; the only release is blocklisted now.
	if w := d.wanted(t, okcMBID); w.Status != "wanted" || w.Detail != "only_rejected" || w.Attempts != 1 {
		t.Errorf("album after vanished download: %+v", w)
	}
}

func TestClientUnreachableKeepsDownloads(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25))
	d.run(t)
	d.qb.mu.Lock()
	d.qb.down = true
	d.qb.mu.Unlock()
	d.advance(time.Hour)
	for i := 0; i < 3; i++ {
		if wait := d.run(t); wait != activeInterval {
			t.Errorf("round %d waits %v", i, wait)
		}
	}
	if w := d.wanted(t, okcMBID); w.Status != "downloading" || w.Download.Status == "failed" {
		t.Errorf("an unreachable client must not fail downloads: %+v %+v", w, w.Download)
	}
}

func TestUsenetAndFallbackClient(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(7, "Radiohead-OK_Computer-CD-FLAC-1997-GRP", "usenet", "nzb1", 330*mb, 0))
	d.run(t)
	w := d.wanted(t, okcMBID)
	if w.Status != "downloading" || w.Download.Format != "flac" || len(d.sab.added) != 1 || d.sab.added[0] != "fjolka" {
		t.Fatalf("usenet: %+v sab %v", w, d.sab.added)
	}
	d.sab.mu.Lock()
	d.sab.queue = []map[string]any{{"nzo_id": "SABnzbd_nzo_1", "filename": "x", "status": "Downloading", "percentage": "60", "mb": "330", "mbleft": "132", "timeleft": "0:01:00"}}
	d.sab.mu.Unlock()
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Download.Status != "downloading" || w.Download.Progress < 0.59 || w.Download.Progress > 0.61 {
		t.Errorf("sab progress: %+v", w.Download)
	}
	d.sab.mu.Lock()
	d.sab.queue = nil
	d.sab.history = []map[string]string{{"nzo_id": "SABnzbd_nzo_1", "name": "x", "status": "Completed", "storage": "/complete/OK Computer"}}
	d.sab.mu.Unlock()
	d.run(t)
	dl, _ := d.svc.Downloads(ctx, 0)
	if dl[0].Status != "completed" || dl[0].Path != "/complete/OK Computer" || dl[0].Client != "SABnzbd" {
		t.Errorf("sab completed: %+v", dl[0])
	}

	// A usenet release without an enabled SABnzbd can't be sent.
	d.want(t, kidAMBID, "Radiohead", "Kid A", "2000-10-02")
	d.prowlarr.set("radiohead kid a", d.prowlarr.rel(8, "Radiohead-Kid_A-CD-FLAC-2000-GRP", "usenet", "nzb2", 330*mb, 0))
	d.exec(t, `UPDATE download_clients SET enabled = false WHERE kind = 'sabnzbd'`)
	d.run(t)
	if w = d.wanted(t, kidAMBID); w.Status != "wanted" || w.Detail != "send_failed" {
		t.Errorf("no usenet client: %+v", w)
	}
}

func TestInteractiveSearchAndGrab(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.okcReleases()...)
	d.prowlarr.set("ok computer", d.prowlarr.rel(9, "Muse - OK Computer (2001) [FLAC]", "torrent", "muse", 300*mb, 10), d.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25))

	res, err := d.svc.SearchAlbum(ctx, okcMBID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 2 || res.Profile.Name != "Verlustfrei bevorzugt" || len(res.Results) != 6 {
		t.Fatalf("search: %+v", res)
	}
	// Accepted first, best first; the rest with reasons.
	var order []string
	for _, c := range res.Results {
		order = append(order, fmt.Sprintf("%v", c.Accepted))
	}
	if strings.Join(order, ",") != "true,true,true,false,false,false" {
		t.Errorf("accepted flags %v", order)
	}
	if top := res.Results[0]; top.Title != "Radiohead - OK Computer (1997) [FLAC]" || top.Format != "flac" || top.FormatLabel != "FLAC" || top.Indexer != "Fictional Tracker" || top.PublishedAt == nil {
		t.Errorf("top result: %+v", top)
	}
	reasons := map[string]string{}
	for _, c := range res.Results[3:] {
		var codes []string
		for _, r := range c.Rejections {
			codes = append(codes, r.Code)
		}
		reasons[c.Title] = strings.Join(codes, ",")
	}
	if reasons["Radiohead - Kid A (2000) [FLAC]"] != "wrong_album" || reasons["Muse - OK Computer (2001) [FLAC]"] != "wrong_artist" ||
		!strings.HasPrefix(reasons["Radiohead - Discography (1993-2016) [FLAC]"], "wrong_album,discography") {
		t.Errorf("reasons: %v", reasons)
	}
	if b, _ := json.Marshal(res); strings.Contains(string(b), "apikey") || strings.Contains(string(b), "prowlarr-key") || strings.Contains(string(b), "downloadUrl") {
		t.Errorf("results leak the download link: %s", b)
	}

	// Grab a lower ranked one (the MP3), like an admin would.
	var mp3 Candidate
	for _, c := range res.Results {
		if c.Format == "mp3_320" {
			mp3 = c
		}
	}
	dl, err := d.svc.Grab(ctx, okcMBID, mp3.IndexerID, mp3.GUID)
	if err != nil || dl.Format != "mp3_320" || !dl.Manual || dl.Status != "queued" || dl.Client != "qBittorrent" {
		t.Fatalf("grab: %+v %v", dl, err)
	}
	if w := d.wanted(t, okcMBID); w.Status != "downloading" {
		t.Errorf("album: %+v", w)
	}
	if _, err := d.svc.Grab(ctx, okcMBID, mp3.IndexerID, mp3.GUID); !errors.Is(err, ErrActiveDownload) {
		t.Errorf("second grab: %v", err)
	}
	if _, err := d.svc.Grab(ctx, okcMBID, 1, "unknown-guid"); !errors.Is(err, ErrExpired) {
		t.Errorf("unknown result: %v", err)
	}
	if _, err := d.svc.Grab(ctx, kidAMBID, 1, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown album: %v", err)
	}

	// Cancel removes it from the client, blocklists it and parks the album.
	if err := d.svc.CancelDownload(ctx, dl.ID, true); err != nil {
		t.Fatal(err)
	}
	w := d.wanted(t, okcMBID)
	if w.Status != "failed" || w.Detail != "cancelled" || w.Download != nil {
		t.Errorf("after cancel: %+v", w)
	}
	d.qb.mu.Lock()
	deleted := d.qb.deleted
	d.qb.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != torrentHash("mp3")+":true" {
		t.Errorf("deleted at client: %v", deleted)
	}
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Status != "failed" {
		t.Errorf("a cancelled album is not searched on its own: %+v", w)
	}
	if err := d.svc.CancelDownload(ctx, dl.ID, false); err != nil {
		t.Errorf("cancel twice: %v", err)
	}
	if err := d.svc.CancelDownload(ctx, 9999, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel unknown: %v", err)
	}
	// Retry picks the best remaining release; the cancelled one stays blocked.
	if err := d.svc.Retry(ctx, okcMBID, false); err != nil {
		t.Fatal(err)
	}
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Status != "downloading" || w.Download.Format != "flac" {
		t.Errorf("after retry: %+v %+v", w, w.Download)
	}
}

func TestGrabProblems(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25),
		d.prowlarr.rel(3, "Radiohead - OK Computer (1997) [FLAC] Scene", "torrent", "captcha", 320*mb, 25))
	d.prowlarr.mu.Lock()
	d.prowlarr.badFiles["captcha"] = true
	d.prowlarr.mu.Unlock()
	if _, err := d.svc.SearchAlbum(ctx, okcMBID); err != nil {
		t.Fatal(err)
	}
	// The indexer returns a web page: the release is blocklisted and the album is not reserved.
	if _, err := d.svc.Grab(ctx, okcMBID, 1, "guid-3"); !errors.Is(err, prowlarr.ErrBadRelease) {
		t.Fatalf("bad file: %v", err)
	}
	if w := d.wanted(t, okcMBID); w.Status != "wanted" || w.Download != nil {
		t.Errorf("album after bad file: %+v", w)
	}
	if bl, _ := d.svc.blocklist(ctx, okcMBID); !bl.keys[releaseKey(1, "guid-3")] {
		t.Error("the bad release is not blocklisted")
	}
	// qBittorrent down: nothing is left behind and the release is not blocklisted.
	d.qb.mu.Lock()
	d.qb.down = true
	d.qb.mu.Unlock()
	if _, err := d.svc.Grab(ctx, okcMBID, 1, "guid-2"); err == nil {
		t.Fatal("grab with a dead client")
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE guid = 'guid-2'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d download rows left after a failed send (%v)", n, err)
	}
	d.qb.mu.Lock()
	d.qb.down = false
	d.qb.mu.Unlock()
	if dl, err := d.svc.Grab(ctx, okcMBID, 1, "guid-2"); err != nil || dl.Status != "queued" {
		t.Errorf("grab after the client is back: %+v %v", dl, err)
	}
}

func TestRemoveWantedRemovesDownload(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "flac", 320*mb, 25))
	d.run(t)
	if err := d.svc.RemoveWanted(context.Background(), okcMBID); err != nil {
		t.Fatal(err)
	}
	d.qb.mu.Lock()
	deleted := d.qb.deleted
	d.qb.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != torrentHash("flac")+":true" {
		t.Errorf("deleted at client: %v", deleted)
	}
	var n int
	if err := d.pool.QueryRow(context.Background(), `SELECT count(*) FROM downloads`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d downloads left (%v)", n, err)
	}
}

func TestRunStopsAndResetsSearches(t *testing.T) {
	d := newDLEnv(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.exec(t, `UPDATE wanted_albums SET status = 'searching', status_changed_at = $1`, d.now.Add(-time.Hour))
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Status == "searching" {
		t.Errorf("a stuck search was not reset: %+v", w)
	}
	// Run resets searches of a previous run at once, wakes on Kick and ends with the context.
	d.exec(t, `UPDATE wanted_albums SET status = 'searching', status_changed_at = $1`, *d.now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.svc.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for d.wanted(t, okcMBID).Status == "searching" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	d.svc.Kick()
	d.svc.Kick() // a second kick must not block
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if w := d.wanted(t, okcMBID); w.Status == "searching" {
		t.Errorf("after Run: %+v", w)
	}
}
