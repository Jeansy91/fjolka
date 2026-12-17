package prowlarr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSearch(t *testing.T) {
	var gotQuery, gotType, gotKey string
	var gotCats []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			http.NotFound(w, r)
			return
		}
		gotQuery, gotType, gotKey = r.URL.Query().Get("query"), r.URL.Query().Get("type"), r.Header.Get("X-Api-Key")
		gotCats = r.URL.Query()["categories"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "search.json"))
	}))
	defer srv.Close()

	c := New(Options{BaseURL: srv.URL + "/", APIKey: "k3y", Interval: -1})
	rel, err := c.Search(context.Background(), "radiohead ok computer")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "radiohead ok computer" || gotType != "search" || gotKey != "k3y" || len(gotCats) != 1 || gotCats[0] != "3000" {
		t.Errorf("request: query %q type %q key %q categories %v", gotQuery, gotType, gotKey, gotCats)
	}
	if len(rel) != 3 {
		t.Fatalf("%d releases", len(rel))
	}
	a := rel[0]
	if a.GUID != "https://tracker.example/details/48213" || a.Title != "Radiohead - OK Computer (1997) [FLAC]" || a.Size != 412345678 ||
		a.Indexer != "Fictional Tracker" || a.IndexerID != 3 || a.Protocol != "torrent" || !a.Torrent() ||
		a.InfoHash != "8c212779b4abde7c6bc608063a0d008b7e40ce32" || a.Seeders == nil || *a.Seeders != 42 || *a.Leechers != 3 ||
		a.PublishDate.Year() != 2026 || len(a.CategoryIDs()) != 1 || a.CategoryIDs()[0] != 3040 || !strings.Contains(a.DownloadURL, "apikey=") {
		t.Errorf("first release: %+v", a)
	}
	b := rel[1]
	if b.DownloadURL != "" || !strings.HasPrefix(b.MagnetURL, "magnet:?xt=urn:btih:") || b.Seeders != nil || b.InfoHash != "" {
		t.Errorf("magnet release: %+v", b)
	}
	if u := rel[2]; u.Protocol != "usenet" || u.Torrent() || len(u.CategoryIDs()) != 2 {
		t.Errorf("usenet release: %+v", u)
	}
}

func TestSearchCategories(t *testing.T) {
	var cats []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cats = r.URL.Query()["categories"]
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()
	if _, err := New(Options{BaseURL: srv.URL, Interval: -1}).Search(context.Background(), "x", 3010, 3040); err != nil {
		t.Fatal(err)
	}
	if strings.Join(cats, ",") != "3010,3040" {
		t.Errorf("categories %v", cats)
	}
}

func TestIndexers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(fixture(t, "indexers.json"))
	}))
	defer srv.Close()
	ix, err := New(Options{BaseURL: srv.URL, APIKey: "good"}).Indexers(context.Background())
	if err != nil || len(ix) != 3 || ix[0].Name != "Fictional Tracker" || !ix[0].Enable || ix[1].Enable || ix[2].Protocol != "usenet" {
		t.Fatalf("%+v, %v", ix, err)
	}
	if _, err := New(Options{BaseURL: srv.URL, APIKey: "bad"}).Indexers(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("bad key: %v", err)
	}
}

func TestErrors(t *testing.T) {
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>login</html>"))
	}))
	defer html.Close()
	if _, err := New(Options{BaseURL: html.URL}).Indexers(context.Background()); !errors.Is(err, ErrNotProwlarr) {
		t.Errorf("html answer: %v", err)
	}
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer broken.Close()
	if _, err := New(Options{BaseURL: broken.URL}).Indexers(context.Background()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: %v", err)
	}
	// Transport errors must not leak the URL (the download link has the key).
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()
	c := New(Options{BaseURL: addr, APIKey: "SECRETKEY"})
	_, err := c.Fetch(context.Background(), Release{DownloadURL: addr + "/1/download?apikey=SECRETKEY&link=x"})
	if err == nil || strings.Contains(err.Error(), "SECRETKEY") || strings.Contains(err.Error(), "apikey") {
		t.Errorf("fetch error leaks the key: %v", err)
	}
	if _, err := New(Options{}).Indexers(context.Background()); err == nil {
		t.Error("no address should fail")
	}
}

func TestSearchRateLimit(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Interval: 120 * time.Millisecond})
	start := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := c.Search(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 220*time.Millisecond {
		t.Errorf("three searches took %v, want at least two intervals", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Search(ctx, "x"); err == nil {
		t.Error("cancelled search should fail")
	}
}

const torrentBytes = "d8:announce3:foo4:infod6:lengthi3e4:name1:xee"

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/3/download":
			if r.URL.Query().Get("apikey") != "SECRETKEY" {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(torrentBytes))
		case "/5/download": // Prowlarr redirects to a magnet link
			http.Redirect(w, r, "magnet:?xt=urn:btih:abcdef0123456789abcdef0123456789abcdef01&dn=x", http.StatusFound)
		case "/9/download":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file/></nzb>`))
		case "/html/download":
			_, _ = w.Write([]byte("<html>Rate limit exceeded</html>"))
		case "/gone/download":
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, APIKey: "k", Interval: -1})
	ctx := context.Background()

	// The host of the link is replaced by the configured address.
	f, err := c.Fetch(ctx, Release{Protocol: "torrent", DownloadURL: "http://other-name:9696/3/download?apikey=SECRETKEY&link=x"})
	if err != nil || string(f.Data) != torrentBytes || f.Magnet != "" {
		t.Errorf("torrent: %q %q %v", f.Data, f.Magnet, err)
	}
	f, err = c.Fetch(ctx, Release{Protocol: "torrent", DownloadURL: srv.URL + "/5/download?apikey=SECRETKEY"})
	if err != nil || !strings.HasPrefix(f.Magnet, "magnet:?xt=urn:btih:abcdef") || f.Data != nil {
		t.Errorf("magnet redirect: %+v %v", f, err)
	}
	f, err = c.Fetch(ctx, Release{Protocol: "usenet", DownloadURL: srv.URL + "/9/download"})
	if err != nil || !strings.Contains(string(f.Data), "<nzb") {
		t.Errorf("nzb: %+v %v", f, err)
	}
	f, err = c.Fetch(ctx, Release{Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:8c212779b4abde7c6bc608063a0d008b7e40ce32"})
	if err != nil || f.Magnet != "magnet:?xt=urn:btih:8c212779b4abde7c6bc608063a0d008b7e40ce32" {
		t.Errorf("magnet only: %+v %v", f, err)
	}
	if _, err = c.Fetch(ctx, Release{Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:00"}); err == nil {
		t.Error("invalid magnet accepted")
	}
	if _, err = c.Fetch(ctx, Release{Protocol: "torrent", DownloadURL: srv.URL + "/html/download"}); !errors.Is(err, ErrBadRelease) {
		t.Errorf("html instead of torrent: %v", err)
	}
	if _, err = c.Fetch(ctx, Release{Protocol: "usenet", DownloadURL: srv.URL + "/3/download?apikey=SECRETKEY"}); !errors.Is(err, ErrBadRelease) {
		t.Errorf("torrent as nzb: %v", err)
	}
	if _, err = c.Fetch(ctx, Release{Protocol: "torrent", DownloadURL: srv.URL + "/gone/download"}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404: %v", err)
	}
	if _, err = c.Fetch(ctx, Release{Protocol: "torrent"}); err == nil {
		t.Error("no link should fail")
	}
}

func TestFetchRedirectDoesNotLeakKey(t *testing.T) {
	safehttp.AllowLoopback = true
	defer func() { safehttp.AllowLoopback = false }()
	var leaked atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("X-Api-Key"))
		_, _ = w.Write([]byte("d4:infod4:name1:aee"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/own" {
			if r.Header.Get("X-Api-Key") != "k3y" {
				t.Errorf("key missing on same-host hop")
			}
			_, _ = w.Write([]byte("d4:infod4:name1:aee"))
			return
		}
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/own", http.StatusFound)
			return
		}
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, APIKey: "k3y", Interval: -1})
	if _, err := c.Fetch(context.Background(), Release{DownloadURL: srv.URL + "/same", Protocol: "torrent"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Fetch(context.Background(), Release{DownloadURL: srv.URL + "/dl", Protocol: "torrent"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Errorf("key leaked to another host: %q", v)
	}
}

func TestFetchRedirectToInternalBlocked(t *testing.T) {
	var hit atomic.Bool
	internal := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { hit.Store(true) }))
	defer internal.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusFound)
	}))
	defer srv.Close()
	// srv is the configured Prowlarr (loopback, works); internal is another host.
	c := New(Options{BaseURL: srv.URL, APIKey: "k3y", Interval: -1})
	_, err := c.Fetch(context.Background(), Release{DownloadURL: srv.URL + "/dl", Protocol: "torrent"})
	if err == nil || hit.Load() {
		t.Fatalf("redirect to an internal host must fail, err %v hit %v", err, hit.Load())
	}
}

func TestFetchMagnetRedirect(t *testing.T) {
	good := "magnet:?xt=urn:btih:8c212779b4abde7c6bc608063a0d008b7e40ce32&dn=x"
	loc := good
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, APIKey: "k", Interval: -1})
	f, err := c.Fetch(context.Background(), Release{DownloadURL: srv.URL + "/dl"})
	if err != nil || f.Magnet != good {
		t.Fatalf("magnet %q err %v", f.Magnet, err)
	}
	loc = "magnet:?xt=urn:btih:zz\nurls=http://evil"
	if _, err := c.Fetch(context.Background(), Release{DownloadURL: srv.URL + "/dl"}); err == nil {
		t.Fatal("bad magnet accepted")
	}
}

func TestValidMagnet(t *testing.T) {
	h40 := "8c212779b4abde7c6bc608063a0d008b7e40ce32"
	h32 := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	ok := []string{"magnet:?xt=urn:btih:" + h40, "magnet:?dn=a&xt=urn:btih:" + h32 + "&tr=udp%3A%2F%2Fx", "magnet:?xt=urn:btmh:1220" + strings.Repeat("ab", 32)}
	bad := []string{"", "http://x", "magnet:xt=urn:btih:" + h40, "magnet:?xt=urn:btih:abc", "magnet:?xt=urn:btih:" + h40 + "\nhttp://evil",
		"magnet:?xt=urn:btih:" + h40 + " x", "magnet:?xt=urn:btih:" + h40 + "\x00", "magnet:?dn=x", "magnet:?xt=urn:btih:" + strings.Repeat("g", 40)}
	for _, m := range ok {
		if !ValidMagnet(m) {
			t.Errorf("should be valid: %q", m)
		}
	}
	for _, m := range bad {
		if ValidMagnet(m) {
			t.Errorf("should be invalid: %q", m)
		}
	}
}

func TestBadBaseURLRefusesRequests(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit.Store(true)
		_, _ = w.Write([]byte(torrentBytes))
	}))
	defer srv.Close()
	for _, base := range []string{"", "ftp://host", "file:///etc/passwd", "http://", "//host", "http://user:pw@" + strings.TrimPrefix(srv.URL, "http://"), "host:9696"} {
		c := New(Options{BaseURL: base, APIKey: "k", Interval: -1})
		if _, err := c.Indexers(context.Background()); err == nil {
			t.Errorf("base %q: Indexers should fail", base)
		}
		if _, err := c.Fetch(context.Background(), Release{Protocol: "torrent", DownloadURL: srv.URL + "/x"}); err == nil {
			t.Errorf("base %q: Fetch should fail", base)
		}
	}
	if hit.Load() {
		t.Error("a client without a valid address must not send requests")
	}
}

func TestFetchStaysOnConfiguredHost(t *testing.T) {
	var other atomic.Bool
	o := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { other.Store(true) }))
	defer o.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(torrentBytes)) }))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, APIKey: "k", Interval: -1})
	for _, link := range []string{o.URL + "/dl", "http://evil:x@" + strings.TrimPrefix(o.URL, "http://") + "/dl", "https://169.254.169.254/latest"} {
		if _, err := c.Fetch(context.Background(), Release{Protocol: "torrent", DownloadURL: link}); err != nil {
			t.Errorf("%s: %v", link, err)
		}
	}
	if other.Load() {
		t.Error("a link naming another host must be sent to the configured one")
	}
}
