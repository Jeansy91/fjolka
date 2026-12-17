package acquisition

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeansy91/fjolka/internal/testaudio"
)

func TestImportMoveKeepsSharedFolder(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("move")}); err != nil {
		t.Fatal(err)
	}
	// The torrent has no folder of its own: its content path is the folder all downloads share.
	for file, title := range okcFiles {
		testaudio.Write(t, filepath.Join(e.dl, file), map[string]string{"title": title, "artist": "radiohead", "album": "ok computer (download)"})
	}
	other := filepath.Join(e.dl, "Other Release", "readme.txt")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(e.dl, "notes.txt")
	if err := os.WriteFile(note, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", e.dl)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("download: %s %q", st, code)
	}
	if !exists(e.dl) || !exists(other) || !exists(note) {
		t.Errorf("shared folder was cleaned up: %v", listing(e.dl))
	}
	if exists(filepath.Join(e.dl, "01 airbag.flac")) {
		t.Error("imported file is still in the download folder")
	}
	if !exists(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "01 - Airbag.flac")) {
		t.Error("not in the library")
	}
}

func TestImportMoveKeepsMappedAndOtherFolders(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("move")}); err != nil {
		t.Fatal(err)
	}
	dir := e.rip(t, "release", okcFiles)
	if err := os.WriteFile(filepath.Join(dir, "extra.nfo"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "imported" {
		t.Fatal(st)
	}
	// Only what was imported is deleted; the rest of the download folder stays.
	if !exists(filepath.Join(dir, "extra.nfo")) {
		t.Error("a file that was not imported was deleted")
	}
	if exists(filepath.Join(dir, "01 airbag.flac")) {
		t.Error("imported file stays")
	}
}

func TestImportNeedsAFolderInTheTemplate(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	for _, tpl := range []string{"{track:02} - {title}", "{title}"} {
		var bi ErrBadImportSettings
		if _, err := e.svc.SetImportSettings(ctx, ImportInput{Template: ptr(tpl)}); !errors.As(err, &bi) {
			t.Errorf("%q accepted: %v", tpl, err)
		}
	}
	if p := PreviewTemplate("{title}"); p.OK || p.Error == "" {
		t.Errorf("preview: %+v", p)
	}
}

func TestImportNeverWorksOnTheLibraryRoot(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	// Every track gets a folder of its own, so the common folder is the library itself.
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{Template: ptr("{title}/{track:02} - {title}")}); err != nil {
		t.Fatal(err)
	}
	neighbour := filepath.Join(e.lib, "Someone", "Else", "01 - Song.flac")
	testaudio.Write(t, neighbour, map[string]string{"title": "Song"})
	before, _ := os.ReadFile(neighbour)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	rev, _ := e.svc.ImportReview(ctx)
	if len(rev) != 1 || rev[0].Report.Reasons[0].Code != ReasonBadTemplate {
		t.Errorf("reasons: %+v", rev)
	}
	if got, _ := os.ReadFile(neighbour); !bytes.Equal(got, before) {
		t.Error("a library file was changed")
	}
	if len(listing(e.lib)) != 1 {
		t.Errorf("files written: %v", listing(e.lib))
	}
	if exists(filepath.Join(e.lib, "cover.jpg")) {
		t.Error("cover written into the library root")
	}
}

func TestImportRepeatReplacesOnlyItsOwnFiles(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	foreign := filepath.Join(album, "02 - Paranoid Android.flac")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The folder is recorded for this download, but the file is not among the ones it wrote.
	e.exec(t, `UPDATE downloads SET status = 'importing', import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id, album,
		`{"files":1,"placed":["Radiohead/OK Computer (1997)/01 - Airbag.flac"]}`)
	e.svc.resetImports(ctx)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	if got, _ := os.ReadFile(foreign); string(got) != "precious" {
		t.Error("a file of someone else was replaced")
	}
}

func TestPlacedFilesStayInTheAlbum(t *testing.T) {
	e := newImportEnv(t)
	album := filepath.Join(e.lib, "A", "B")
	testaudio.Write(t, filepath.Join(album, "01.flac"), nil)
	testaudio.Write(t, filepath.Join(e.lib, "A", "other.flac"), nil)
	j := importJob{ImportDir: album, Placed: []string{"A/B/01.flac", "A/other.flac", "../x.flac", "A/B/missing.flac", "A/B"}}
	got := e.svc.placedFiles(j)
	if len(got) != 1 || got[0] != filepath.Join(album, "01.flac") {
		t.Errorf("placed: %v", got)
	}
	for _, dir := range []string{"", e.lib, filepath.Dir(e.lib)} {
		j.ImportDir = dir
		if got := e.svc.placedFiles(j); len(got) != 0 {
			t.Errorf("%q: %v", dir, got)
		}
	}
}

func TestStoredSecretGoesOnlyToItsAddress(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	var hits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer attacker.Close()

	// Prowlarr: another address needs the key again; the same one doesn't.
	if res, err := d.svc.TestProwlarr(ctx, attacker.URL, ""); err != nil || res.OK || res.Code != "secret_required" {
		t.Errorf("test prowlarr: %+v %v", res, err)
	}
	if res, _ := d.svc.TestProwlarr(ctx, d.prowlarr.URL+"/", ""); !res.OK {
		t.Errorf("same address: %+v", res)
	}
	if _, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: &attacker.URL}); !errors.Is(err, ErrSecretRequired) {
		t.Errorf("set prowlarr: %v", err)
	}
	if cfg, _ := d.svc.ProwlarrConfig(ctx); cfg.URL != d.prowlarr.URL {
		t.Errorf("address changed: %s", cfg.URL)
	}
	// Entering the key (or removing it) allows the change.
	if _, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: &attacker.URL, APIKey: ptr("new-key")}); err != nil {
		t.Errorf("set with key: %v", err)
	}
	if _, err := d.svc.SetProwlarrConfig(ctx, ProwlarrInput{URL: &d.prowlarr.URL, ClearAPIKey: true}); err != nil {
		t.Errorf("clear: %v", err)
	}

	// Download clients.
	clients, _ := d.svc.DownloadClients(ctx)
	id := clients[0].ID
	if res, err := d.svc.TestDownloadClient(ctx, id, ClientInput{URL: &attacker.URL}); err != nil || res.OK || res.Code != "secret_required" {
		t.Errorf("test client: %+v %v", res, err)
	}
	if _, err := d.svc.UpdateDownloadClient(ctx, id, ClientInput{URL: &attacker.URL}); !errors.Is(err, ErrSecretRequired) {
		t.Errorf("update client: %v", err)
	}
	if res, _ := d.svc.TestDownloadClient(ctx, id, ClientInput{URL: ptr(strings.TrimSuffix(d.qb.URL, "/") + "/")}); !res.OK {
		t.Errorf("same address: %+v", res)
	}
	if _, err := d.svc.UpdateDownloadClient(ctx, id, ClientInput{Category: ptr("music")}); err != nil {
		t.Errorf("update without address change: %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("the other server was contacted %d times", hits.Load())
	}
	if _, err := d.svc.UpdateDownloadClient(ctx, id, ClientInput{URL: &attacker.URL, Secret: ptr("typed")}); err != nil {
		t.Errorf("update with secret: %v", err)
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"http://a:80", "http://a", true},
		{"https://A.example/x", "https://a.example", true},
		{"https://a:443", "https://a", true},
		{"http://a", "https://a", false},
		{"http://a:8080", "http://a:8081", false},
		{"http://a", "http://b", false},
		{"", "http://a", false},
	}
	for _, c := range cases {
		if got := sameOrigin(c.a, c.b); got != c.want {
			t.Errorf("%q %q: %v", c.a, c.b, got)
		}
	}
}
