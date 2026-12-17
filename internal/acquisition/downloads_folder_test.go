package acquisition

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nzbEnv is an environment whose SABnzbd client has only the NZB key and
// looks for finished downloads in a completed folder.
type nzbEnv struct {
	*dlEnv
	dl       string
	complete string
}

const nzbRelease = "Radiohead-OK_Computer-CD-FLAC-1997-GRP"

func newNZBEnv(t *testing.T) *nzbEnv {
	t.Helper()
	d := newDLEnv(t)
	d.configure(t)
	e := &nzbEnv{dlEnv: d, dl: t.TempDir()}
	e.complete = filepath.Join(e.dl, "complete", "fjolka")
	if err := os.MkdirAll(e.complete, 0o750); err != nil {
		t.Fatal(err)
	}
	d.svc.downloadsDirs = []string{e.dl}
	d.svc.folderSettle = 2 * time.Minute
	d.exec(t, `UPDATE download_clients SET enabled = false WHERE kind = 'qbittorrent'`)
	var id int64
	if err := d.pool.QueryRow(context.Background(), `SELECT id FROM download_clients WHERE kind = 'sabnzbd'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.UpdateDownloadClient(context.Background(), id, ClientInput{Secret: ptr(sabNZBKey), SavePath: &e.complete}); err != nil {
		t.Fatal(err)
	}
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.prowlarr.rel(7, nzbRelease, "usenet", "nzb1", 330*mb, 0))
	return e
}

// job writes a finished job into the completed folder, with the file times at the test clock.
func (e *nzbEnv) job(t *testing.T, name string, files ...string) string {
	t.Helper()
	dir := filepath.Join(e.complete, name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, f), *e.now, *e.now); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(dir, *e.now, *e.now); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (e *nzbEnv) download(t *testing.T) Download {
	t.Helper()
	dl, err := e.svc.Downloads(context.Background(), 0)
	if err != nil || len(dl) == 0 {
		t.Fatalf("downloads: %v %v", dl, err)
	}
	return dl[0]
}

func (e *nzbEnv) clientPath(t *testing.T) string {
	t.Helper()
	var p string
	if err := e.pool.QueryRow(context.Background(), `SELECT client_path FROM downloads ORDER BY id DESC LIMIT 1`).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNZBKeyFolderCompletion(t *testing.T) {
	e := newNZBEnv(t)
	e.run(t)
	if d := e.download(t); d.Client != "SABnzbd" || d.Status != "queued" {
		t.Fatalf("sent: %+v", d)
	}
	e.run(t)
	if d := e.download(t); d.Status != "downloading" || d.Progress >= 0 {
		t.Fatalf("progress is unknown: %+v", d)
	}
	e.sab.mu.Lock()
	modes := strings.Join(e.sab.modes, ",")
	e.sab.mu.Unlock()
	if modes != "addfile" {
		t.Errorf("an NZB key may only add, calls: %s", modes)
	}

	// Nothing there yet: the progress stays unknown.
	e.advance(time.Minute)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" || d.Progress >= 0 {
		t.Fatalf("waiting: %+v", d)
	}

	// The job shows up, SABnzbd added a numeric suffix and replaced a character.
	job := e.job(t, strings.ToLower(nzbRelease)+".1", "01.flac", "02.flac")
	e.advance(30 * time.Second)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" {
		t.Fatalf("it must settle first: %+v", d)
	}
	e.advance(time.Minute)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" {
		t.Fatalf("still settling: %+v", d)
	}
	// A change restarts the settle time.
	e.job(t, strings.ToLower(nzbRelease)+".1", "03.flac")
	e.advance(90 * time.Second)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" {
		t.Fatalf("a changed folder is not settled: %+v", d)
	}
	e.advance(2 * time.Minute)
	e.run(t)
	if got := e.clientPath(t); got != job {
		t.Fatalf("client path %q, want %q", got, job)
	}
	if d := e.download(t); d.Status == "downloading" || d.Status == "queued" || d.Status == "failed" {
		t.Errorf("finished: %+v", d)
	}
	e.sab.mu.Lock()
	defer e.sab.mu.Unlock()
	for _, m := range e.sab.modes {
		if m != "addfile" {
			t.Errorf("an NZB key may only add, calls: %v", e.sab.modes)
		}
	}
}

func TestNZBKeyFolderIgnoresOldAndOtherJobs(t *testing.T) {
	e := newNZBEnv(t)
	e.job(t, "Muse-Origin_of_Symmetry", "01.flac")
	old := e.job(t, nzbRelease, "01.flac")
	past := e.now.Add(-24 * time.Hour)
	for _, p := range []string{old, filepath.Join(old, "01.flac")} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	e.run(t)
	for i := 0; i < 3; i++ {
		e.advance(5 * time.Minute)
		e.run(t)
	}
	if d := e.download(t); d.Status != "downloading" || d.Progress >= 0 {
		t.Fatalf("an older job of the same name, or another one, is not ours: %+v", d)
	}
	// The new job with the same name gets a suffix.
	job := e.job(t, nzbRelease+".1", "01.flac")
	e.run(t)
	e.advance(3 * time.Minute)
	e.run(t)
	if got := e.clientPath(t); got != job {
		t.Errorf("client path %q, want %q", got, job)
	}
}

func TestNZBKeyFolderTimeout(t *testing.T) {
	e := newNZBEnv(t)
	e.run(t)
	e.advance(folderTimeout - time.Hour)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" {
		t.Fatalf("not yet: %+v", d)
	}
	e.advance(2 * time.Hour)
	e.run(t)
	if d := e.download(t); d.Status != "failed" || d.Error != errNotInCompleteFolder {
		t.Fatalf("timeout: %+v", d)
	}
}

func TestNZBKeyFolderStaysInsideDownloads(t *testing.T) {
	e := newNZBEnv(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM download_clients WHERE kind = 'sabnzbd'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateDownloadClient(context.Background(), id, ClientInput{SavePath: &outside}); err == nil {
		t.Fatal("a completed folder outside the downloads folder must be refused")
	}
	// A folder that was valid once but isn't now (the downloads folder moved) is not read either.
	e.exec(t, `UPDATE download_clients SET save_path = $1 WHERE kind = 'sabnzbd'`, outside)
	if err := os.MkdirAll(filepath.Join(outside, strings.ToLower(nzbRelease)), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, strings.ToLower(nzbRelease), "01.flac"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	e.advance(5 * time.Minute)
	e.run(t)
	e.advance(5 * time.Minute)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" || d.Progress >= 0 {
		t.Fatalf("nothing outside the downloads folder may be used: %+v", d)
	}
	// A link inside the completed folder that leads out isn't followed.
	e.exec(t, `UPDATE download_clients SET save_path = $1 WHERE kind = 'sabnzbd'`, e.complete)
	if err := os.Symlink(filepath.Join(outside, strings.ToLower(nzbRelease)), filepath.Join(e.complete, nzbRelease)); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	e.advance(5 * time.Minute)
	e.run(t)
	if d := e.download(t); d.Status != "downloading" {
		t.Fatalf("a link out of the downloads folder is no job: %+v", d)
	}
}

func TestNZBKeyClientTestNotes(t *testing.T) {
	e := newNZBEnv(t)
	ctx := context.Background()
	res, err := e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &e.sab.URL, Secret: ptr(sabNZBKey), SavePath: &e.complete})
	if err != nil || !res.OK || len(res.Notes) != 1 || res.Notes[0] != "nzb_key_only" {
		t.Errorf("nzb key: %+v %v", res, err)
	}
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &e.sab.URL, Secret: ptr(sabNZBKey)})
	if !res.OK || len(res.Notes) != 2 || res.Notes[1] != NoteCompleteFolderMissing {
		t.Errorf("no completed folder: %+v", res)
	}
	missing := filepath.Join(e.dl, "nope")
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &e.sab.URL, Secret: ptr(sabNZBKey), SavePath: &missing})
	if !res.OK || len(res.Notes) != 2 || res.Notes[1] != NoteCompleteFolderMissing {
		t.Errorf("missing completed folder: %+v", res)
	}
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("sabnzbd"), URL: &e.sab.URL, Secret: ptr("other")})
	if res.OK || res.Code != "unauthorized" {
		t.Errorf("bad key: %+v", res)
	}
}
