package acquisition

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/downloadclient"
)

const jobTitle = "Radiohead - OK Computer [FLAC]"

// jobDir writes a finished job folder below parent, with the file times at at.
func jobDir(t *testing.T, at time.Time, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	putFile(t, filepath.Join(dir, "01.flac"), "audio")
	for _, p := range []string{filepath.Join(dir, "01.flac"), dir} {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func (e *importEnv) sabClient(t *testing.T) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM download_clients WHERE kind = 'sabnzbd'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// importOne runs the importer once, without the search that would follow.
func (e *importEnv) importOne(t *testing.T) {
	t.Helper()
	if done, err := e.svc.importNext(context.Background()); err != nil || !done {
		t.Fatalf("import: %v %v", done, err)
	}
}

func TestDeleteJobFolderGuards(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	sab := e.sabClient(t)
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	old := e.now.Add(-time.Hour)
	// live adds another download of the wish.
	live := func(t *testing.T, status, title, path string) {
		t.Helper()
		e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, client_id, client_path, error, created_at)
			VALUES ($1, $2, 'live', 'usenet', $3, $4, $5, $6, $7)`, okcMBID, title, status, sab, path,
			map[string]string{"failed": "cancelled"}[status], *e.now)
	}
	leftover := func(t *testing.T, status, dir, file string) {
		t.Helper()
		e.exec(t, `INSERT INTO leftover_items (item_key, root, dir, files, status) VALUES ('k', $1, $2, jsonb_build_array(jsonb_build_object('path', $3::text)), $4)`,
			e.dl, dir, file, status)
	}
	type setup struct {
		path string // client_path of the given up download
		keep string // what must still exist; "" when the folder is to be deleted
		gone string // the folder to be deleted, when path isn't it
	}
	cases := []struct {
		name string
		make func(t *testing.T, sub string) setup
	}{
		{"job folder", func(t *testing.T, sub string) setup {
			return setup{path: jobDir(t, old, sub, jobTitle)}
		}},
		{"numbered job folder", func(t *testing.T, sub string) setup {
			return setup{path: jobDir(t, old, sub, jobTitle+".1")}
		}},
		{"shared category folder", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, "music")
			return setup{path: p, keep: p}
		}},
		{"downloads folder", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			e.svc.downloadsDirs = []string{p}
			return setup{path: p, keep: p}
		}},
		{"save path of a client", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			e.exec(t, `UPDATE download_clients SET save_path = $2 WHERE id = $1`, sab, p)
			return setup{path: p, keep: p}
		}},
		{"holds the library", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			e.svc.libraryDir = filepath.Join(p, "library")
			return setup{path: p, keep: p}
		}},
		{"outside", func(t *testing.T, _ string) setup {
			p := jobDir(t, old, t.TempDir(), jobTitle)
			return setup{path: p, keep: p}
		}},
		{"link", func(t *testing.T, sub string) setup {
			target := jobDir(t, old, filepath.Join(sub, "other"), jobTitle)
			link := filepath.Join(sub, jobTitle)
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			return setup{path: link, keep: target}
		}},
		{"single file", func(t *testing.T, sub string) setup {
			p := filepath.Join(sub, jobTitle)
			putFile(t, p, "audio")
			return setup{path: p, keep: p}
		}},
		{"same path imported", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			live(t, "imported", "x", p)
			return setup{path: p, keep: p}
		}},
		{"download inside", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			live(t, "import_blocked", "x", filepath.Join(p, "01.flac"))
			return setup{path: p, keep: p}
		}},
		{"download above", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			live(t, "completed", "x", sub)
			return setup{path: p, keep: p}
		}},
		{"later cancel with files kept", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			live(t, "failed", "x", p)
			return setup{path: p, keep: p}
		}},
		{"running job of the same name", func(t *testing.T, sub string) setup {
			p := jobDir(t, *e.now, sub, jobTitle)
			live(t, "downloading", jobTitle, "")
			return setup{path: p, keep: p}
		}},
		{"running job newer than the folder", func(t *testing.T, sub string) setup {
			live(t, "queued", jobTitle, "")
			return setup{path: jobDir(t, old, sub, jobTitle)}
		}},
		{"queued leftovers", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			rel, _ := filepath.Rel(e.dl, filepath.Join(p, "01.flac"))
			leftover(t, "queued", p, filepath.ToSlash(rel))
			return setup{path: p, keep: p}
		}},
		{"leftovers being imported from above", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			rel, _ := filepath.Rel(e.dl, filepath.Join(p, "01.flac"))
			leftover(t, "importing", sub, filepath.ToSlash(rel))
			return setup{path: p, keep: p}
		}},
		{"leftovers only listed", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			leftover(t, "open", p, "x")
			return setup{path: p}
		}},
		{"path mapping", func(t *testing.T, sub string) setup {
			p := jobDir(t, old, sub, jobTitle)
			e.exec(t, `UPDATE download_clients SET remote_path = '/remote', local_path = $2 WHERE id = $1`, sab, sub)
			return setup{path: "/remote/" + jobTitle, gone: p}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.exec(t, `DELETE FROM downloads`)
			e.exec(t, `DELETE FROM leftover_items`)
			e.exec(t, `UPDATE download_clients SET save_path = '', remote_path = '', local_path = ''`)
			e.svc.downloadsDirs, e.svc.libraryDir = []string{e.dl}, e.lib
			sub := filepath.Join(e.dl, c.name)
			sibling := jobDir(t, old, sub, "sibling")
			s := c.make(t, sub)
			e.svc.removeDropped(ctx, []clientItem{{protocol: "usenet", client: &sab, ref: "abc", path: s.path, title: jobTitle}})
			if s.keep != "" && !exists(s.keep) {
				t.Errorf("deleted: %s", s.keep)
			}
			if s.gone == "" {
				s.gone = s.path
			}
			if s.keep == "" && exists(s.gone) {
				t.Errorf("still there: %s", s.gone)
			}
			if !exists(filepath.Join(sibling, "01.flac")) {
				t.Error("the sibling folder is gone")
			}
		})
	}
}

func TestIncompleteUsenetFolderIsDeleted(t *testing.T) {
	e := newImportEnv(t, mbRelease(stdMBID, "", sixTracks))
	sibling := jobDir(t, *e.now, e.dl, "sibling")
	dir := e.rip(t, jobTitle, fiveOfSix)
	id := e.completed(t, "usenet", dir)
	e.importOne(t)
	if st, code := e.status(t, id); st != "failed" || code != errIncomplete {
		t.Fatalf("download: %s %q", st, code)
	}
	if exists(dir) || !exists(filepath.Join(sibling, "01.flac")) {
		t.Errorf("downloads: %v", listing(e.dl))
	}
}

func TestTorrentFolderIsLeftToTheClient(t *testing.T) {
	e := newImportEnv(t, mbRelease(stdMBID, "", sixTracks))
	dir := e.rip(t, jobTitle, fiveOfSix)
	id := e.completed(t, "torrent", dir)
	e.importOne(t)
	if st, code := e.status(t, id); st != "failed" || code != errIncomplete {
		t.Fatalf("download: %s %q", st, code)
	}
	if len(listing(dir)) != 5 || len(e.deleted()) != 1 {
		t.Errorf("folder %v, client %v", listing(dir), e.deleted())
	}
}

func TestSetAsideFolderGoesAfterTheImport(t *testing.T) {
	e := newImportEnv(t, mbRelease(stdMBID, "", sixTracks))
	e.keepIncomplete(t)
	aside := e.rip(t, jobTitle, fiveOfSix)
	first := e.completed(t, "usenet", aside)
	e.importOne(t)
	if st, _ := e.status(t, first); st != "set_aside" || len(listing(aside)) != 5 {
		t.Fatalf("set aside: %s %v", st, listing(aside))
	}
	all := map[string]string{"06 electioneering.flac": "Electioneering"}
	for f, title := range fiveOfSix {
		all[f] = title
	}
	next := e.rip(t, "next", all)
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, client_id, client_ref, status, client_path)
		VALUES ($1, 'next', 'n', 'usenet', $2, 'def', 'completed', $3)`, okcMBID, e.sabClient(t), next)
	e.exec(t, `UPDATE wanted_albums SET status = 'downloading'`)
	e.importOne(t)
	e.rows(t, map[string]string{"g": "failed misfit", "n": "imported"})
	if exists(aside) || len(listing(e.album())) < 6 {
		t.Errorf("downloads %v, library %v", listing(e.dl), listing(e.lib))
	}
}

func TestDiscardImportDeletesTheFolder(t *testing.T) {
	e := newImportEnv(t, mbRelease(stdMBID, "", sixTracks))
	dir := e.rip(t, jobTitle, fiveOfSix)
	id := e.completed(t, "usenet", dir)
	e.exec(t, `UPDATE downloads SET manual = true`)
	e.importOne(t)
	// Waiting for a decision, nothing is touched.
	e.svc.removeActiveAtClients(context.Background(), okcMBID)
	if st, _ := e.status(t, id); st != "import_blocked" || len(listing(dir)) != 5 {
		t.Fatalf("blocked: %s %v", st, listing(dir))
	}
	if err := e.svc.DiscardImport(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if exists(dir) {
		t.Errorf("still there: %v", listing(dir))
	}
}

func TestCancelDeletesTheFolderOnlyWithFiles(t *testing.T) {
	for _, c := range []struct {
		name, status string
		files        bool
	}{
		{"with files", "import_blocked", true},
		{"without files", "import_blocked", false},
		{"set aside with files", "set_aside", true},
		{"set aside without files", "set_aside", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newImportEnv(t)
			dir := jobDir(t, *e.now, e.dl, jobTitle)
			id := e.completed(t, "usenet", dir)
			e.exec(t, `UPDATE downloads SET status = $1`, c.status)
			e.sab.mu.Lock()
			e.sab.failDelete = !c.files
			e.sab.mu.Unlock()
			if err := e.svc.CancelDownload(context.Background(), id, c.files); err != nil {
				t.Fatal(err)
			}
			// A removal that failed is retried; kept files stay even then.
			e.sab.mu.Lock()
			e.sab.failDelete = false
			e.sab.mu.Unlock()
			if _, err := e.svc.purgePending(context.Background()); err != nil {
				t.Fatal(err)
			}
			if exists(dir) == c.files {
				t.Errorf("folder exists: %v", exists(dir))
			}
		})
	}
}

func TestFailedRemovalKeepsTheFolderForTheRetry(t *testing.T) {
	for _, key := range []string{"sab-key", sabNZBKey} {
		t.Run(key, func(t *testing.T) {
			e := newImportEnv(t)
			ctx := context.Background()
			sab := e.sabClient(t)
			dir := jobDir(t, *e.now, e.dl, jobTitle)
			id := e.completed(t, "usenet", dir)
			e.exec(t, `UPDATE downloads SET status = 'failed', error = 'single'`)
			if key == sabNZBKey {
				// Removing is a no-op with this key; the folder goes anyway.
				if _, err := e.svc.UpdateDownloadClient(ctx, sab, ClientInput{Secret: ptr(key), SavePath: &e.dl}); err != nil {
					t.Fatal(err)
				}
			}
			item := clientItem{id: id, protocol: "usenet", client: &sab, ref: "abc123", path: dir, title: jobTitle}
			e.sab.mu.Lock()
			e.sab.failDelete = true
			e.sab.mu.Unlock()
			e.svc.removeItem(ctx, item, downloadclient.RemoveOptions{DeleteFiles: true, PurgeHistory: true})
			if key == sabNZBKey {
				if exists(dir) {
					t.Error("still there")
				}
				return
			}
			if !exists(dir) {
				t.Fatal("deleted although the client still has the job")
			}
			e.sab.mu.Lock()
			e.sab.failDelete = false
			e.sab.mu.Unlock()
			if _, err := e.svc.purgePending(ctx); err != nil {
				t.Fatal(err)
			}
			if exists(dir) {
				t.Error("still there after the retry")
			}
		})
	}
}
