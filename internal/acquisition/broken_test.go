package acquisition

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/prowlarr"
)

// usenet is an OK Computer posting; postings of one size with titles that only
// differ in punctuation are the same one.
func (d *dlEnv) usenet(id int, title string) map[string]any {
	return d.prowlarr.rel(id, title, "usenet", fmt.Sprintf("nzb%d", id), 330*mb, 0)
}

// sabFail lets SABnzbd report a job as failed.
func (d *dlEnv) sabFail(ref, message string) {
	d.sab.mu.Lock()
	defer d.sab.mu.Unlock()
	d.sab.queue = nil
	d.sab.history = []map[string]string{{"nzo_id": ref, "name": "x", "status": "Failed", "fail_message": message}}
}

func (d *dlEnv) sabDeleted() string {
	d.sab.mu.Lock()
	defer d.sab.mu.Unlock()
	return strings.Join(d.sab.deleted, ",")
}

// latest is the newest download row.
func (d *dlEnv) latest(t *testing.T) (id int64, guid, ref, status string) {
	t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT id, guid, client_ref, status FROM downloads ORDER BY id DESC LIMIT 1`).Scan(&id, &guid, &ref, &status); err != nil {
		t.Fatal(err)
	}
	return
}

func (d *dlEnv) flags(t *testing.T, guid string) (broken, pending bool) {
	t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT broken, purge_pending FROM downloads WHERE guid = $1`, guid).Scan(&broken, &pending); err != nil {
		t.Fatal(err)
	}
	return
}

func newBrokenEnv(t *testing.T) *dlEnv {
	t.Helper()
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	d.prowlarr.set("radiohead ok computer", d.usenet(1, "Radiohead-OK_Computer-CD-FLAC-1997-GRP"))
	d.run(t)
	return d
}

func TestBrokenReleaseIsPurgedAndBlockedEverywhere(t *testing.T) {
	d := newBrokenEnv(t)
	ctx := context.Background()
	// The same posting on another indexer, written with dots, and another one.
	d.prowlarr.set("radiohead ok computer", d.usenet(2, "Radiohead-OK.Computer-CD-FLAC-1997-GRP"), d.usenet(3, "Radiohead-OK_Computer-WEB-FLAC-1997-OTHER"))
	d.sabFail("SABnzbd_nzo_1", "Aborted, cannot be completed")
	// Somebody else's jobs in SABnzbd.
	d.sab.mu.Lock()
	d.sab.queue = []map[string]any{{"nzo_id": "SABnzbd_nzo_other", "status": "Paused", "labels": []string{"DUPLICATE"}}}
	d.sab.history = append(d.sab.history, map[string]string{"nzo_id": "SABnzbd_nzo_foreign", "status": "Failed", "fail_message": "boom"})
	d.sab.mu.Unlock()
	d.run(t)

	if got := d.sabDeleted(); got != "queue:SABnzbd_nzo_1:1,history:SABnzbd_nzo_1:1:archive=0" {
		t.Errorf("removed from SABnzbd: %s", got)
	}
	if len(d.sab.resumed) != 0 {
		t.Errorf("a foreign job was resumed: %v", d.sab.resumed)
	}
	if broken, pending := d.flags(t, "guid-1"); !broken || pending {
		t.Errorf("failed release: broken %v, purge pending %v", broken, pending)
	}
	// The next release is tried right away.
	id, guid, ref, status := d.latest(t)
	if guid != "guid-3" || status != DownloadQueued {
		t.Fatalf("next release: %s %s", guid, status)
	}
	bl, err := d.svc.blocklist(ctx, okcMBID)
	if err != nil || !bl.has(prowlarr.Release{IndexerID: 9, GUID: "elsewhere", Title: "Radiohead - OK Computer CD FLAC 1997 GRP", Size: 331 * mb}) {
		t.Errorf("the posting is not blocked elsewhere: %v", err)
	}

	// A cancel keeps the files but deletes the job for good.
	d.sab.mu.Lock()
	d.sab.deleted = nil
	d.sab.mu.Unlock()
	if err := d.svc.CancelDownload(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if got, want := d.sabDeleted(), "queue:"+ref+":0,history:"+ref+":0:archive=0"; got != want {
		t.Errorf("after cancel: %s, want %s", got, want)
	}
	// Clearing the blocklist keeps the broken release out.
	if err := d.svc.Retry(ctx, okcMBID, true); err != nil {
		t.Fatal(err)
	}
	d.run(t)
	if _, guid, _, _ := d.latest(t); guid != "guid-3" {
		t.Errorf("after retry: %s", guid)
	}
	if broken, _ := d.flags(t, "guid-1"); !broken {
		t.Error("the broken release was forgotten")
	}
}

func TestBrokenReleasesPauseTheSearch(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	d.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	var rels []map[string]any
	for i := 1; i <= maxDropped+1; i++ {
		rels = append(rels, d.usenet(i, fmt.Sprintf("Radiohead-OK_Computer-CD-FLAC-1997-GRP%d", i)))
	}
	d.prowlarr.set("radiohead ok computer", rels...)
	d.run(t)
	var tried []string
	for range maxDropped {
		_, guid, ref, status := d.latest(t)
		if status != DownloadQueued || slices.Contains(tried, guid) {
			t.Fatalf("after %v: %s %s", tried, guid, status)
		}
		tried = append(tried, guid)
		d.sabFail(ref, "Aborted, cannot be completed")
		d.run(t)
	}
	w := d.wanted(t, okcMBID)
	if w.Status != "wanted" || w.Detail != "download_failed" || w.Download != nil || w.NextSearchAt == nil || w.NextSearchAt.Sub(*d.now) != 30*time.Minute {
		t.Fatalf("after %d broken releases: %+v", maxDropped, w)
	}
	d.advance(31 * time.Minute)
	d.run(t)
	if w = d.wanted(t, okcMBID); w.Status != "downloading" {
		t.Errorf("after the pause: %+v", w)
	}
}

func TestFailedRemovalIsRetried(t *testing.T) {
	d := newBrokenEnv(t)
	ctx := context.Background()
	d.sab.mu.Lock()
	d.sab.failDelete = true
	d.sab.mu.Unlock()
	d.sabFail("SABnzbd_nzo_1", "Aborted, cannot be completed")
	d.run(t)
	if _, pending := d.flags(t, "guid-1"); !pending {
		t.Fatal("the failed removal is not noted")
	}
	if wait, _ := d.svc.follow(ctx); wait != activeInterval {
		t.Errorf("with a job to remove the job waits %v", wait)
	}
	d.sab.mu.Lock()
	d.sab.failDelete = false
	d.sab.mu.Unlock()
	d.run(t)
	if got := d.sabDeleted(); got != "queue:SABnzbd_nzo_1:1,history:SABnzbd_nzo_1:1:archive=0" {
		t.Errorf("removed from SABnzbd: %s", got)
	}
	if _, pending := d.flags(t, "guid-1"); pending {
		t.Error("still pending")
	}
	// A cancelled download may have kept its files on purpose.
	d.exec(t, `UPDATE downloads SET error = 'cancelled', purge_pending = true`)
	d.sab.mu.Lock()
	d.sab.deleted = nil
	d.sab.mu.Unlock()
	d.run(t)
	if got := d.sabDeleted(); got != "queue:SABnzbd_nzo_1:0,history:SABnzbd_nzo_1:0:archive=0" {
		t.Errorf("cancelled: %s", got)
	}
	// Without its client there is nothing left to do.
	d.exec(t, `UPDATE downloads SET purge_pending = true, client_id = NULL`)
	d.run(t)
	if _, pending := d.flags(t, "guid-1"); pending {
		t.Error("pending without a client")
	}
}

func TestPausedDuplicateIsResumed(t *testing.T) {
	d := newBrokenEnv(t)
	queue := func(labels ...string) {
		d.sab.mu.Lock()
		defer d.sab.mu.Unlock()
		d.sab.queue = []map[string]any{{"nzo_id": "SABnzbd_nzo_1", "status": "Paused", "percentage": "0", "labels": labels}}
	}
	queue()
	d.run(t)
	if len(d.sab.resumed) != 0 {
		t.Errorf("a job paused by hand was resumed: %v", d.sab.resumed)
	}
	queue("DUPLICATE")
	d.run(t)
	if got := strings.Join(d.sab.resumed, ","); got != "SABnzbd_nzo_1" {
		t.Errorf("resumed: %q", got)
	}
	if _, _, _, status := d.latest(t); status != DownloadQueued {
		t.Errorf("status: %s", status)
	}
	// Failed as a duplicate: not the release's fault.
	d.sabFail("SABnzbd_nzo_1", "Duplicate NZB")
	d.run(t)
	if broken, _ := d.flags(t, "guid-1"); broken {
		t.Error("a duplicate is not broken")
	}
}
