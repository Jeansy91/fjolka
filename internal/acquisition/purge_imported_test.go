package acquisition

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/downloadclient"
)

// importedJob puts the finished job abc123 into SABnzbd's history, next to one
// of somebody else there and in the archive, and imports it.
func importedJob(t *testing.T, remove bool) (*importEnv, int64, string) {
	t.Helper()
	e := newImportEnv(t)
	if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{RemoveFromClient: ptr(remove), ModeUsenet: ptr("copy")}); err != nil {
		t.Fatal(err)
	}
	okc := e.rip(t, "release", okcFiles)
	e.sab.mu.Lock()
	e.sab.history = []map[string]string{{"nzo_id": "abc123", "status": "Completed"}, {"nzo_id": "foreign", "status": "Completed"}}
	e.sab.archived = []map[string]string{{"nzo_id": "old-foreign", "status": "Completed"}}
	e.sab.mu.Unlock()
	id := e.completed(t, "usenet", okc)
	return e, id, okc
}

func (e *importEnv) pending(t *testing.T, id int64) (pending bool) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT purge_pending FROM downloads WHERE id = $1`, id).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	return
}

func sabIDs(jobs []map[string]string) string {
	var ids []string
	for _, j := range jobs {
		ids = append(ids, j["nzo_id"])
	}
	return strings.Join(ids, ",")
}

func (e *importEnv) sabHolds(t *testing.T, history, archived string) {
	t.Helper()
	e.sab.mu.Lock()
	defer e.sab.mu.Unlock()
	if h, a := sabIDs(e.sab.history), sabIDs(e.sab.archived); h != history || a != archived {
		t.Errorf("SABnzbd history %q archive %q, want %q and %q", h, a, history, archived)
	}
}

func TestFailedRemovalOfImportIsRetriedWithoutFolder(t *testing.T) {
	e, id, dir := importedJob(t, true)
	ctx := context.Background()
	e.sab.mu.Lock()
	e.sab.failDelete = true
	e.sab.mu.Unlock()
	e.importOne(t)
	if st, _ := e.status(t, id); st != "imported" || !e.pending(t, id) {
		t.Fatalf("%s, pending %v", st, e.pending(t, id))
	}
	// A folder the job's path and name would allow deleting.
	folder := jobDir(t, *e.now, e.dl, jobTitle+".1")
	e.exec(t, `UPDATE downloads SET client_path = $2 WHERE id = $1`, id, folder)
	e.sab.mu.Lock()
	e.sab.failDelete, e.sab.deleted = false, nil
	e.sab.mu.Unlock()
	if _, err := e.svc.purgePending(ctx); err != nil {
		t.Fatal(err)
	}
	if e.pending(t, id) || !exists(folder) || !exists(dir) {
		t.Errorf("pending %v, folders %v %v", e.pending(t, id), exists(folder), exists(dir))
	}
	if got := strings.Join(e.sab.deleted, ","); got != "queue:abc123:0,history:abc123:0:archive=0" {
		t.Errorf("SABnzbd was asked: %s", got)
	}
	e.sabHolds(t, "foreign", "old-foreign")
}

func TestSwitchingRemovalOnPurgesEarlierImports(t *testing.T) {
	for name, in := range map[string]ImportInput{"remove": {RemoveFromClient: ptr(true)}, "clear history": {ClearHistory: ptr(true)}} {
		t.Run(name, func(t *testing.T) {
			e, id, _ := importedJob(t, false)
			ctx := context.Background()
			e.importOne(t)
			if e.pending(t, id) {
				t.Fatal("pending with both settings off")
			}
			// It was only archived.
			e.sab.mu.Lock()
			e.sab.archived = append(e.sab.archived, e.sab.history[0])
			e.sab.history = e.sab.history[1:]
			e.sab.mu.Unlock()
			if _, err := e.svc.SetImportSettings(ctx, in); err != nil {
				t.Fatal(err)
			}
			if !e.pending(t, id) {
				t.Fatal("not marked")
			}
			if _, err := e.svc.purgePending(ctx); err != nil {
				t.Fatal(err)
			}
			e.sabHolds(t, "foreign", "old-foreign")
			// Saving it again marks nothing.
			if _, err := e.svc.SetImportSettings(ctx, in); err != nil {
				t.Fatal(err)
			}
			if e.pending(t, id) {
				t.Error("marked again")
			}
		})
	}
}

func TestPurgeWaitsForPostProcessing(t *testing.T) {
	e, id, _ := importedJob(t, false)
	ctx := context.Background()
	e.importOne(t)
	// A later row that is failed.
	add := func(status, ref string) (n int64) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, client_id, client_ref, purge_pending)
			VALUES ($1, 'x', $2, 'usenet', $3, $4, $2, true) RETURNING id`, okcMBID, ref, status, e.sabClient(t)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	busy := add("failed", "busy")
	e.exec(t, `UPDATE downloads SET purge_pending = true`)
	e.sab.mu.Lock()
	e.sab.history = append(e.sab.history, map[string]string{"nzo_id": "busy", "status": "Extracting"})
	e.sab.deleted = nil
	e.sab.mu.Unlock()

	// One row per round: the failed one goes first.
	defer func(d time.Duration) { purgeBudget = d }(purgeBudget)
	purgeBudget = 0
	if left, err := e.svc.purgePending(ctx); err != nil || !left {
		t.Fatalf("left %v %v", left, err)
	}
	if got := strings.Join(e.sab.deleted, ","); got != "queue:busy:1,history:busy:1:archive=0" {
		t.Errorf("first round: %s", got)
	}
	// Still there doesn't hold up the client's other rows.
	purgeBudget = time.Minute
	if left, err := e.svc.purgePending(ctx); err != nil || !left {
		t.Fatalf("left %v %v", left, err)
	}
	if !e.pending(t, busy) || e.pending(t, id) {
		t.Errorf("busy %v, imported %v", e.pending(t, busy), e.pending(t, id))
	}
	e.sabHolds(t, "foreign,busy", "old-foreign")
	e.sab.mu.Lock()
	e.sab.history[1]["status"] = "Completed"
	e.sab.mu.Unlock()
	if left, err := e.svc.purgePending(ctx); err != nil || left {
		t.Fatalf("left %v %v", left, err)
	}
	if e.pending(t, busy) {
		t.Error("still pending")
	}
	e.sabHolds(t, "foreign", "old-foreign")
}

func TestRemovalDuringPostProcessingIsNoted(t *testing.T) {
	d := newBrokenEnv(t)
	d.sab.mu.Lock()
	d.sab.queue = nil
	d.sab.history = []map[string]string{{"nzo_id": "SABnzbd_nzo_1", "status": "Verifying"}}
	d.sab.mu.Unlock()
	d.run(t)
	id, guid, ref, _ := d.latest(t)
	if err := d.svc.CancelDownload(context.Background(), id, true); err != nil {
		t.Fatal(err)
	}
	if _, pending := d.flags(t, guid); !pending {
		t.Fatal("not noted")
	}
	cl := int64(0)
	if err := d.pool.QueryRow(context.Background(), `SELECT client_id FROM downloads WHERE id = $1`, id).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if err := d.svc.removeAtClient(context.Background(), &cl, ref, downloadclient.RemoveOptions{PurgeHistory: true}); err == nil {
		t.Error("no error")
	}
}

func TestArchivedDownloadIsNotGone(t *testing.T) {
	d := newBrokenEnv(t)
	d.sab.mu.Lock()
	d.sab.queue = nil
	d.sab.archived = []map[string]string{{"nzo_id": "SABnzbd_nzo_1", "status": "Completed", "storage": "/complete/x"}}
	d.sab.failArchive = true
	d.sab.mu.Unlock()
	d.advance(5 * time.Minute)
	d.run(t)
	if _, _, _, status := d.latest(t); status != DownloadQueued {
		t.Fatalf("after a half answer: %s", status)
	}
	d.sab.mu.Lock()
	d.sab.failArchive = false
	d.sab.mu.Unlock()
	d.run(t)
	if _, _, _, status := d.latest(t); status != DownloadCompleted {
		t.Errorf("archived: %s", status)
	}
}
