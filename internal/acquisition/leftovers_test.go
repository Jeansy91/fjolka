package acquisition

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// album is a release of its own release group for the leftover tests.
type album struct{ release, group, title string }

var (
	lOKC    = album{"11111111-1111-4111-8111-111111111111", okcMBID, "OK Computer"}
	lKidA   = album{"22222222-2222-4222-8222-222222222222", kidAMBID, "Kid A"}
	lBends  = album{"33333333-3333-4333-8333-333333333333", "d1392450-e666-3926-a536-22c65f834433", "The Bends"}
	lHail   = album{"44444444-4444-4444-8444-444444444444", "e1392450-e666-3926-a536-22c65f834433", "Hail to the Thief"}
	lPablo  = album{"55555555-5555-4555-8555-555555555555", "f1392450-e666-3926-a536-22c65f834433", "Pablo Honey"}
	lAlbums = []album{lOKC, lKidA, lBends, lHail, lPablo}
)

func (a album) mb() *musicbrainz.Release {
	r := mbRelease(a.release, "", []mbTrack{{a.title + " One", 1000}, {a.title + " Two", 1000}, {a.title + " Three", 1000}})
	r.Title, r.ReleaseGroup.ID, r.ReleaseGroup.Title = a.title, a.group, a.title
	return r
}

func newLeftoverEnv(t *testing.T) *importEnv {
	t.Helper()
	var rels []*musicbrainz.Release
	for _, a := range lAlbums {
		rels = append(rels, a.mb())
	}
	e := newImportEnv(t, rels...)
	e.svc.leftovers.quiet, e.svc.leftovers.retry = -1, -1
	t.Cleanup(e.svc.StopLeftoverScan)
	return e
}

var trackNames = []string{"One", "Two", "Three"}

// old writes n tracks of an album below dir, with the extension ext.
func old(t *testing.T, dir string, a album, ext string, n int) {
	t.Helper()
	for i, name := range trackNames[:n] {
		testaudio.Write(t, filepath.Join(dir, fmt.Sprintf("%02d %s%s", i+1, name, ext)),
			map[string]string{"title": a.title + " " + name, "artist": "Radiohead", "album": a.title})
	}
}

// inLibrary puts the album into the library the way the scanner sees it.
func (e *importEnv) inLib(t *testing.T, a album, ext string) string {
	t.Helper()
	dir := filepath.Join(e.lib, "Radiohead", a.title)
	for i, name := range trackNames {
		testaudio.Write(t, filepath.Join(dir, fmt.Sprintf("%02d %s%s", i+1, name, ext)), map[string]string{
			"title": a.title + " " + name, "artist": "Radiohead", "album": a.title, "track": fmt.Sprint(i + 1),
			"MUSICBRAINZ_RELEASEGROUPID": a.group,
		})
	}
	if err := e.sc.RunPath(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM albums WHERE release_group_mbid = $1`, a.group).Scan(&n); err != nil || n == 0 {
		t.Fatalf("%s is not in the library: %v", a.title, err)
	}
	return dir
}

func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// snapshot is every file below dir with its content and time.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[rel] = fmt.Sprintf("%x %d", sha256.Sum256(b), info.ModTime().UnixNano())
		} else {
			out[rel] = "other"
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *importEnv) scanLeft(t *testing.T) LeftoverOverview {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.StartLeftoverScan(ctx, ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.svc.leftovers.done:
	case <-time.After(time.Minute):
		t.Fatal("scan does not end")
	}
	o, err := e.svc.Leftovers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// itemsOf lists a view as "dir" names.
func (e *importEnv) itemsOf(t *testing.T, view string) []LeftoverItem {
	t.Helper()
	items, total, err := e.svc.LeftoverItems(context.Background(), view, 0, 100)
	if err != nil || total != len(items) {
		t.Fatalf("%s: %d %v", view, total, err)
	}
	return items
}

func (e *importEnv) one(t *testing.T, view string) LeftoverItem {
	t.Helper()
	items := e.itemsOf(t, view)
	if len(items) != 1 {
		t.Fatalf("%s: %+v", view, items)
	}
	return items[0]
}

func (e *importEnv) item(t *testing.T, id int64) LeftoverDetail {
	t.Helper()
	d, err := e.svc.LeftoverDetailOf(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLeftoverScanVerdicts(t *testing.T) {
	e := newLeftoverEnv(t)
	old(t, filepath.Join(e.dl, "fits"), lOKC, ".flac", 3)
	old(t, filepath.Join(e.dl, "unsure"), lKidA, ".flac", 2)
	old(t, filepath.Join(e.dl, "duplicate"), lBends, ".flac", 3)
	old(t, filepath.Join(e.dl, "better"), lHail, ".flac", 3)
	old(t, filepath.Join(e.dl, "seeding"), lPablo, ".flac", 3)
	old(t, filepath.Join(e.dl, "unknown"), album{title: "Nobody Knows"}, ".flac", 3)
	e.inLib(t, lBends, ".flac")
	e.inLib(t, lHail, ".mp3")
	e.qb.torrents["abc"] = map[string]any{"hash": "abc", "name": "seeding", "state": "stalledUP", "content_path": filepath.Join(e.dl, "seeding")}
	before, libBefore := snapshot(t, e.dl), snapshot(t, e.lib)

	o := e.scanLeft(t)
	if o.State != "ok" || o.Scan == nil || o.Scan.Status != "done" || o.Scan.Phase != "match" || o.Scan.Error != "" || len(o.ClientsDown) != 0 {
		t.Fatalf("overview: %+v %+v", o, o.Scan)
	}
	for view, dir := range map[string]string{"fits": "fits", "unsure": "unsure", "duplicate": "duplicate", "better": "better", "in_use": "seeding", "unknown": "unknown"} {
		items := e.itemsOf(t, view)
		if len(items) != 1 || items[0].Dir != dir || o.Counts[view].N != 1 || o.Counts[view].Bytes == 0 {
			t.Errorf("%s: %+v (count %+v)", view, items, o.Counts[view])
		}
	}
	fits := e.one(t, "fits")
	if fits.Match == nil || fits.Match.Release != lOKC.release || fits.Match.ReleaseGroup != lOKC.group || fits.Match.Tracks != 3 ||
		fits.Library != nil || fits.Files != 3 || fits.Format != "flac" || fits.DurationMS == 0 || fits.Artist != "Radiohead" || fits.Album != "OK Computer" {
		t.Errorf("fits: %+v %+v", fits, fits.Match)
	}
	if better := e.one(t, "better"); better.Library == nil || better.Library.Tracks != 3 || better.Library.Format != "mp3" {
		t.Errorf("better: %+v", better.Library)
	}
	d := e.item(t, e.one(t, "unsure").ID)
	if !slices.ContainsFunc(d.Reasons, func(r Reason) bool { return r.Code == ReasonMissingTracks && r.N == 1 }) ||
		len(d.Report.Candidates) != 1 || !slices.Equal(d.FileNames, []string{"01 One.flac", "02 Two.flac"}) {
		t.Errorf("unsure: %+v", d)
	}
	if !maps.Equal(before, snapshot(t, e.dl)) || !maps.Equal(libBefore, snapshot(t, e.lib)) {
		t.Error("the scan changed a file")
	}

	// A second scan keeps the matches without asking MusicBrainz again, and keeps what is ignored.
	ctx := context.Background()
	if err := e.svc.IgnoreLeftovers(ctx, []int64{fits.ID}, true); err != nil {
		t.Fatal(err)
	}
	asked := e.fake.requests
	o = e.scanLeft(t)
	if e.fake.requests != asked {
		t.Errorf("MusicBrainz asked again: %d new requests", e.fake.requests-asked)
	}
	if got := e.one(t, "ignored"); got.ID != fits.ID || o.Counts["fits"].N != 0 || o.Counts["better"].N != 1 || o.Counts["duplicate"].N != 1 {
		t.Errorf("after a rescan: %+v %+v", got, o.Counts)
	}
	if err := e.svc.IgnoreLeftovers(ctx, []int64{fits.ID}, false); err != nil {
		t.Fatal(err)
	}
	if got := e.one(t, "fits"); got.ID != fits.ID {
		t.Errorf("shown again: %+v", got)
	}
}

func TestLeftoverMixedFormatsAreNoDuplicate(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	e.inLib(t, lBends, ".mp3")
	dir := filepath.Join(e.dl, "bends")
	old(t, dir, lBends, ".flac", 3)
	// Two of the three are no better than the library's.
	for _, name := range []string{"02 Two", "03 Three"} {
		if err := os.Remove(filepath.Join(dir, name+".flac")); err != nil {
			t.Fatal(err)
		}
		testaudio.Write(t, filepath.Join(dir, name+".mp3"), map[string]string{"title": "The Bends " + name[3:], "artist": "Radiohead", "album": "The Bends"})
	}
	// A folder that can't be listed is counted.
	putFile(t, filepath.Join(e.dl, "latin", "caf\xe9.flac"), "x")
	o := e.scanLeft(t)
	if o.Scan.BadNames != 1 || o.Scan.Busy != 0 {
		t.Errorf("scan: %+v", o.Scan)
	}
	it := e.one(t, "unsure")
	if it.Format != "mp3" || o.Counts["duplicate"].N != 0 {
		t.Errorf("item: %+v", it)
	}
	if _, _, err := e.svc.TrashLeftovers(ctx, nil, "duplicate"); !errors.Is(err, ErrLeftoverNothing) {
		t.Errorf("bulk trash: %v", err)
	}
}

// inLibUnresolved puts an album into the library that is tagged with another
// release the matcher hasn't resolved: no release group, album_key "mb:...".
func (e *importEnv) inLibUnresolved(t *testing.T, a album, title, ext string) string {
	t.Helper()
	dir := filepath.Join(e.lib, "Radiohead", title)
	for i, name := range trackNames {
		testaudio.Write(t, filepath.Join(dir, fmt.Sprintf("%02d %s%s", i+1, name, ext)), map[string]string{
			"title": a.title + " " + name, "artist": "Radiohead", "album": title, "track": fmt.Sprint(i + 1),
			"MUSICBRAINZ_ALBUMID": "99999999-9999-4999-8999-999999999999",
		})
	}
	if err := e.sc.RunPath(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM albums WHERE title = $1 AND release_group_mbid IS NULL
		AND album_key = 'mb:99999999-9999-4999-8999-999999999999'`, title).Scan(&n); err != nil || n != 1 {
		t.Fatalf("unresolved album: %d %v", n, err)
	}
	return dir
}

func TestLeftoverUnresolvedLibraryAlbum(t *testing.T) {
	alreadyThere := func(d LeftoverDetail) bool {
		return slices.ContainsFunc(d.Reasons, func(r Reason) bool { return r.Code == ReasonInLibrary })
	}
	t.Run("duplicate", func(t *testing.T) {
		e := newLeftoverEnv(t)
		e.inLibUnresolved(t, lBends, "The Bends (Remastered)", ".flac")
		old(t, filepath.Join(e.dl, "bends"), lBends, ".flac", 3)
		e.scanLeft(t)
		it := e.one(t, "duplicate")
		if it.Library == nil || it.Library.Tracks != 3 {
			t.Errorf("library: %+v", it.Library)
		}
		if _, err := e.svc.ImportLeftovers(context.Background(), []int64{it.ID}, "", lBends.release); !errors.Is(err, ErrLeftoverNothing) {
			t.Errorf("import: %v", err)
		}
		if d := e.item(t, it.ID); d.Status != "open" || !alreadyThere(d) {
			t.Errorf("item: %+v", d.LeftoverItem)
		}
		if moved, failed, err := e.svc.TrashLeftovers(context.Background(), nil, "duplicate"); err != nil || moved != 1 || failed != 0 {
			t.Errorf("trash: %d %d %v", moved, failed, err)
		}
	})
	t.Run("better is unsure", func(t *testing.T) {
		e := newLeftoverEnv(t)
		ctx := context.Background()
		e.inLibUnresolved(t, lHail, lHail.title, ".mp3")
		old(t, filepath.Join(e.dl, "hail"), lHail, ".flac", 3)
		libBefore, before := snapshot(t, e.lib), snapshot(t, e.dl)
		o := e.scanLeft(t)
		it := e.one(t, "unsure")
		if o.Counts["fits"].N != 0 || o.Counts["better"].N != 0 || !alreadyThere(e.item(t, it.ID)) {
			t.Errorf("item: %+v %+v", it, o.Counts)
		}
		for _, release := range []string{"", lHail.release} {
			if _, err := e.svc.ImportLeftovers(ctx, []int64{it.ID}, "", release); !errors.Is(err, ErrLeftoverNothing) {
				t.Errorf("import %q: %v", release, err)
			}
		}
		e.run(t)
		if !maps.Equal(libBefore, snapshot(t, e.lib)) || !maps.Equal(before, snapshot(t, e.dl)) {
			t.Error("files changed")
		}
	})
	t.Run("appears while queued", func(t *testing.T) {
		e := newLeftoverEnv(t)
		old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
		e.scanLeft(t)
		it := e.one(t, "fits")
		if _, err := e.svc.ImportLeftovers(context.Background(), []int64{it.ID}, "", ""); err != nil {
			t.Fatal(err)
		}
		e.inLibUnresolved(t, lOKC, lOKC.title, ".flac")
		libBefore := snapshot(t, e.lib)
		e.run(t)
		if d := e.item(t, it.ID); d.Status != "open" || !alreadyThere(d) || !maps.Equal(libBefore, snapshot(t, e.lib)) {
			t.Errorf("item: %+v", d.LeftoverItem)
		}
	})
}

func TestLeftoverImportFits(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "Radiohead", "OK Computer")
	old(t, dir, lOKC, ".flac", 3)
	writeImage(t, filepath.Join(dir, "cover.jpg"), "500x500")
	side := []string{"album.nfo", "album.cue", "01 One.lrc", "Scans/back.jpg"}
	for _, f := range side {
		putFile(t, filepath.Join(dir, f), "[00:01.00]"+f+"\n")
	}
	putFile(t, filepath.Join(dir, "extras", "film.mkv"), "film")
	putFile(t, filepath.Join(dir, "extras", "film.nfo"), "about the film")
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	before := snapshot(t, dir)
	e.scanLeft(t)
	it := e.one(t, "fits")

	if n, err := e.svc.ImportLeftovers(ctx, nil, "fits", ""); err != nil || n != 1 {
		t.Fatalf("queue: %d %v", n, err)
	}
	if got := e.one(t, "queued"); got.Status != "queued" {
		t.Errorf("queued: %+v", got)
	}
	e.run(t)
	if d := e.item(t, it.ID); d.Status != "imported" || d.Error != "" {
		t.Fatalf("item: %+v %+v", d.LeftoverItem, d.Report)
	}
	to := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	for _, f := range []string{"01 OK Computer One.flac", "02 OK Computer Two.flac", "03 OK Computer Three.flac"} {
		if !exists(filepath.Join(to, f)) {
			t.Fatalf("%s is missing: %v", f, listing(e.lib))
		}
	}
	if got := listing(dir); !slices.Equal(got, []string{"extras/film.mkv", "extras/film.nfo"}) {
		t.Errorf("left in the folder: %v", got)
	}
	trash := filepath.Join(e.dl, LeftoverTrashDir, fmt.Sprint(it.ID), "Radiohead", "OK Computer")
	after := snapshot(t, trash)
	for _, f := range append([]string{"cover.jpg"}, side...) {
		if after[f] != before[f] {
			t.Errorf("%s is not in the trash as it was", f)
		}
	}
	// Only side files are in the trash: no item, but something to empty.
	o, err := e.svc.Leftovers(ctx)
	if err != nil || o.Trash.Items != 0 || o.Trash.Files != len(side)+1 || o.Trash.Bytes == 0 {
		t.Errorf("trash after the import: %+v %v", o.Trash, err)
	}
	if err := e.svc.EmptyLeftoverTrash(ctx); err != nil {
		t.Fatal(err)
	}
	if o, err = e.svc.Leftovers(ctx); err != nil || o.Trash.Files != 0 || o.Trash.Bytes != 0 || exists(trash) {
		t.Errorf("trash after emptying: %+v %v", o.Trash, err)
	}
	if w := e.wanted(t, okcMBID); w.Status != "imported" {
		t.Errorf("wanted: %+v", w)
	}
	var downloads int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM downloads`).Scan(&downloads); err != nil || downloads != 0 {
		t.Errorf("downloads: %d %v", downloads, err)
	}
	if left := hidden(e.lib); len(left) != 0 {
		t.Errorf("temporary files: %v", left)
	}
}

func TestLeftoverImportsOnlyItsAlbum(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	// Loose files of two albums and a folder with two albums.
	old(t, e.dl, lOKC, ".flac", 3)
	putFile(t, filepath.Join(e.dl, "cover.jpg"), "not an album's")
	dir := filepath.Join(e.dl, "both")
	old(t, filepath.Join(dir, "a"), lHail, ".flac", 3)
	for _, f := range listing(filepath.Join(dir, "a")) {
		if err := os.Rename(filepath.Join(dir, "a", f), filepath.Join(dir, "hail "+f)); err != nil {
			t.Fatal(err)
		}
	}
	old(t, dir, lKidA, ".flac", 3)
	putFile(t, filepath.Join(dir, "cover.jpg"), "whose?")
	e.scanLeft(t)
	items := e.itemsOf(t, "fits")
	if len(items) != 3 {
		t.Fatalf("items: %+v", items)
	}
	var ids []int64
	for _, it := range items {
		if it.Album != "Hail to the Thief" {
			ids = append(ids, it.ID)
		}
	}
	if n, err := e.svc.ImportLeftovers(ctx, ids, "", ""); err != nil || n != 2 {
		t.Fatalf("queue: %d %v", n, err)
	}
	e.run(t)
	e.run(t)
	if got := e.itemsOf(t, "imported"); len(got) != 2 {
		t.Fatalf("imported: %+v", got)
	}
	want := []string{"both/cover.jpg", "both/hail 01 One.flac", "both/hail 02 Two.flac", "both/hail 03 Three.flac", "cover.jpg"}
	if got := listing(e.dl); !slices.Equal(got, want) {
		t.Errorf("downloads: %v", got)
	}
	if !exists(e.dl) {
		t.Error("the downloads folder is gone")
	}
}

func TestLeftoverImportReplacesWithBetter(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	libDir := e.inLib(t, lHail, ".mp3")
	old(t, filepath.Join(e.dl, "hail"), lHail, ".flac", 3)
	e.scanLeft(t)
	it := e.one(t, "better")
	if n, err := e.svc.ImportLeftovers(ctx, nil, "better", ""); err != nil || n != 1 {
		t.Fatalf("queue: %d %v", n, err)
	}
	e.run(t)
	if d := e.item(t, it.ID); d.Status != "imported" {
		t.Fatalf("item: %+v %+v", d.LeftoverItem, d.Report)
	}
	if exists(filepath.Join(libDir, "01 One.mp3")) || exists(filepath.Join(e.dl, "hail")) {
		t.Errorf("library %v, downloads %v", listing(e.lib), listing(e.dl))
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE format = 'flac'`).Scan(&n); err != nil || n != 3 {
		t.Errorf("flac tracks: %d %v", n, err)
	}
}

func TestLeftoverImportNotWhenTheLibraryGotBetter(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "hail"), lHail, ".mp3", 3)
	e.scanLeft(t)
	it := e.one(t, "fits")
	if _, err := e.svc.ImportLeftovers(ctx, []int64{it.ID}, "", ""); err != nil {
		t.Fatal(err)
	}
	libDir := e.inLib(t, lHail, ".flac") // arrives while the item waits
	before := snapshot(t, libDir)
	e.run(t)
	if d := e.item(t, it.ID); d.Status != "open" || d.Verdict != "duplicate" {
		t.Errorf("item: %+v", d.LeftoverItem)
	}
	if !maps.Equal(before, snapshot(t, libDir)) || len(listing(filepath.Join(e.dl, "hail"))) != 3 {
		t.Error("files changed")
	}
}

func TestLeftoverDuplicateTrashAndRestore(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	libDir := e.inLib(t, lBends, ".flac")
	dir := filepath.Join(e.dl, "old", "bends")
	old(t, dir, lBends, ".flac", 3)
	putFile(t, filepath.Join(dir, "rip.log"), "log")
	before, libBefore := snapshot(t, e.dl), snapshot(t, libDir)
	e.scanLeft(t)
	it := e.one(t, "duplicate")

	moved, failed, err := e.svc.TrashLeftovers(ctx, nil, "duplicate")
	if err != nil || moved != 1 || failed != 0 {
		t.Fatalf("trash: %d %d %v %+v", moved, failed, err, e.item(t, it.ID))
	}
	if exists(filepath.Join(e.dl, "old")) || !exists(e.dl) {
		t.Errorf("empty folders: %v", listing(e.dl))
	}
	o, err := e.svc.Leftovers(ctx)
	if err != nil || o.Trash.Items != 1 || o.Trash.Bytes == 0 || e.one(t, "trash").ID != it.ID {
		t.Errorf("trash: %+v %v", o.Trash, err)
	}
	// A scan meanwhile doesn't touch the trash.
	e.scanLeft(t)
	if e.one(t, "trash").ID != it.ID {
		t.Error("the trashed item is gone")
	}

	restored, failed, err := e.svc.RestoreLeftovers(ctx, []int64{it.ID})
	if err != nil || restored != 1 || failed != 0 {
		t.Fatalf("restore: %d %d %v %+v", restored, failed, err, e.item(t, it.ID))
	}
	if after := snapshot(t, e.dl); !maps.Equal(before, after) {
		t.Errorf("not as before: %v", after)
	}
	if !maps.Equal(libBefore, snapshot(t, libDir)) {
		t.Error("the library changed")
	}
	if got := e.one(t, "duplicate"); got.ID != it.ID {
		t.Errorf("restored item: %+v", got)
	}

	// Restoring never overwrites.
	if _, _, err := e.svc.TrashLeftovers(ctx, []int64{it.ID}, ""); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(dir, "rip.log"), "somebody else's")
	restored, failed, err = e.svc.RestoreLeftovers(ctx, []int64{it.ID})
	if err != nil || restored != 0 || failed != 1 || e.item(t, it.ID).Error != "exists" {
		t.Errorf("restore over a file: %d %d %v %+v", restored, failed, err, e.item(t, it.ID))
	}
	if got := listing(dir); !slices.Equal(got, []string{"rip.log"}) {
		t.Errorf("partly restored: %v", got)
	}

	if err := e.svc.EmptyLeftoverTrash(ctx); err != nil {
		t.Fatal(err)
	}
	if got := listing(e.dl); !slices.Equal(got, []string{"old/bends/rip.log"}) || len(e.itemsOf(t, "trash")) != 0 {
		t.Errorf("emptied: %v", got)
	}
}

func TestLeftoverEmptyTrashRefusesLink(t *testing.T) {
	e := newLeftoverEnv(t)
	outside := t.TempDir()
	putFile(t, filepath.Join(outside, "precious"), "x")
	if err := os.Symlink(outside, filepath.Join(e.dl, LeftoverTrashDir)); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.EmptyLeftoverTrash(context.Background()); !errors.Is(err, ErrLeftoverTrashLink) {
		t.Errorf("err: %v", err)
	}
	if !exists(filepath.Join(outside, "precious")) {
		t.Error("deleted outside")
	}
}

func TestLeftoverDuplicateNeedsTheLibraryFiles(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	libDir := e.inLib(t, lBends, ".flac")
	old(t, filepath.Join(e.dl, "bends"), lBends, ".flac", 3)
	e.scanLeft(t)
	it := e.one(t, "duplicate")
	before := snapshot(t, e.dl)
	if err := os.RemoveAll(libDir); err != nil { // the database doesn't know yet
		t.Fatal(err)
	}
	moved, failed, err := e.svc.TrashLeftovers(ctx, nil, "duplicate")
	if err != nil || moved != 0 || failed != 1 {
		t.Fatalf("trash: %d %d %v", moved, failed, err)
	}
	if d := e.item(t, it.ID); d.Error != "not_covered" || d.Status != "open" || d.Verdict == "duplicate" {
		t.Errorf("item: %+v", d.LeftoverItem)
	}
	if !maps.Equal(before, snapshot(t, e.dl)) {
		t.Error("files moved")
	}
}

func TestLeftoverLibraryLinkIntoDownloads(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "bends")
	old(t, dir, lBends, ".flac", 3)
	libDir := e.inLib(t, lBends, ".flac")
	e.scanLeft(t)
	it := e.one(t, "duplicate")
	// The library's files are links to the downloads.
	for _, f := range listing(libDir) {
		if err := os.Remove(filepath.Join(libDir, f)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, f), filepath.Join(libDir, f)); err != nil {
			t.Fatal(err)
		}
	}
	// The scanner's sizes are those of the files.
	for _, f := range listing(dir) {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		e.exec(t, `UPDATE tracks SET size = $2 WHERE path = $1`, filepath.Join(libDir, f), fi.Size())
	}
	before := snapshot(t, e.dl)
	moved, failed, err := e.svc.TrashLeftovers(ctx, []int64{it.ID}, "")
	if err != nil || moved != 0 || failed != 1 || !maps.Equal(before, snapshot(t, e.dl)) {
		t.Errorf("trash: %d %d %v %+v", moved, failed, err, e.item(t, it.ID))
	}
}

func TestLeftoverChangedFilesAreRefused(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
	old(t, filepath.Join(e.dl, "kida"), lKidA, ".flac", 3)
	e.scanLeft(t)
	items := e.itemsOf(t, "fits")
	if len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	if _, err := e.svc.ImportLeftovers(ctx, []int64{items[1].ID}, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(e.dl, it.Dir, "01 One.flac"), later, later); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, e.dl)
	moved, failed, err := e.svc.TrashLeftovers(ctx, []int64{items[0].ID}, "")
	if err != nil || moved != 0 || failed != 1 {
		t.Fatalf("trash: %d %d %v", moved, failed, err)
	}
	e.run(t)
	for _, it := range items {
		if d := e.item(t, it.ID); d.Status != "new" || d.Error != "changed" {
			t.Errorf("item: %+v", d.LeftoverItem)
		}
	}
	if !maps.Equal(before, snapshot(t, e.dl)) || len(listing(e.lib)) != 0 {
		t.Error("files moved")
	}
	if o := e.scanLeft(t); o.Counts["fits"].N != 2 {
		t.Errorf("after a new scan: %+v", o.Counts)
	}
}

func TestLeftoverSeedingAndDownloadsInUse(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
	old(t, filepath.Join(e.dl, "Radiohead - Kid A"), lKidA, ".flac", 3)
	e.scanLeft(t)
	items := e.itemsOf(t, "fits")
	if len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	// Meanwhile one is seeding (only one file of it), the other is a torrent of a client that sees another path.
	e.qb.mu.Lock()
	e.qb.torrents["a"] = map[string]any{"hash": "a", "name": "x", "state": "uploading", "content_path": filepath.Join(e.dl, "okc", "02 Two.flac")}
	e.qb.torrents["b"] = map[string]any{"hash": "b", "name": "Radiohead - Kid A", "state": "stalledUP", "content_path": "/elsewhere/Radiohead - Kid A"}
	e.qb.mu.Unlock()
	before := snapshot(t, e.dl)
	ids := []int64{items[0].ID, items[1].ID}
	moved, failed, err := e.svc.TrashLeftovers(ctx, ids, "")
	if err != nil || moved != 0 || failed != 2 {
		t.Fatalf("trash: %d %d %v", moved, failed, err)
	}
	for _, id := range ids {
		if d := e.item(t, id); d.Error != "in_use" || d.Verdict != "in_use" {
			t.Errorf("item: %+v", d.LeftoverItem)
		}
	}

	// A client that can't be reached: nothing is moved.
	e.qb.mu.Lock()
	e.qb.torrents, e.qb.down = map[string]map[string]any{}, true
	e.qb.mu.Unlock()
	if o := e.scanLeft(t); !slices.Equal(o.ClientsDown, []string{"qBittorrent"}) {
		t.Errorf("clients down: %v", o.ClientsDown)
	}
	moved, failed, err = e.svc.TrashLeftovers(ctx, ids, "")
	if err != nil || moved != 0 || failed != 2 || e.item(t, ids[0]).Error != "client_unreachable" {
		t.Errorf("trash: %d %d %v", moved, failed, err)
	}
	if _, err := e.svc.ImportLeftovers(ctx, ids[:1], "", ""); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if d := e.item(t, ids[0]); d.Status != "open" || d.Error != "client_unreachable" {
		t.Errorf("import: %+v", d.LeftoverItem)
	}
	if !maps.Equal(before, snapshot(t, e.dl)) {
		t.Error("files moved")
	}
}

func TestLeftoverLinksAreNotFollowed(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	outside := t.TempDir()
	old(t, filepath.Join(outside, "album"), lOKC, ".flac", 3)
	putFile(t, filepath.Join(outside, "cover.jpg"), "x")
	if err := os.Symlink(filepath.Join(outside, "album"), filepath.Join(e.dl, "linked")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.dl, "kida")
	old(t, dir, lKidA, ".flac", 3)
	for link, to := range map[string]string{"cover.jpg": filepath.Join(outside, "cover.jpg"), "more": outside, "x.flac": filepath.Join(outside, "album", "01 One.flac")} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, outside)
	e.scanLeft(t)
	it := e.one(t, "fits")
	if it.Dir != "kida" || it.Files != 3 {
		t.Fatalf("item: %+v", it)
	}
	if moved, _, err := e.svc.TrashLeftovers(ctx, []int64{it.ID}, ""); err != nil || moved != 1 {
		t.Fatalf("trash: %d %v", moved, err)
	}
	if got := listing(dir); !slices.Equal(got, []string{"cover.jpg", "more", "x.flac"}) {
		t.Errorf("links: %v", got)
	}
	if !maps.Equal(before, snapshot(t, outside)) {
		t.Error("something outside changed")
	}
}

func TestLeftoverChooseReleaseAndSearch(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "mystery")
	old(t, dir, album{title: "Nobody Knows"}, ".flac", 3)
	e.scanLeft(t)
	it := e.one(t, "unknown")
	if _, err := e.svc.ImportLeftovers(ctx, []int64{it.ID}, "", ""); !errors.Is(err, ErrLeftoverNothing) {
		t.Errorf("import without a match: %v", err)
	}
	found, err := e.svc.SearchLeftover(ctx, it.ID, "https://musicbrainz.org/release/"+lOKC.release)
	if err != nil || len(found) != 1 || found[0].MBID != lOKC.release || found[0].Tracks != 3 {
		t.Fatalf("search: %+v %v", found, err)
	}
	d, err := e.svc.MatchLeftover(ctx, it.ID, lOKC.release)
	if err != nil || d.Match == nil || d.Match.Release != lOKC.release || d.Verdict != "unsure" {
		t.Fatalf("match: %+v %v", d, err)
	}
	if n, err := e.svc.ImportLeftovers(ctx, []int64{it.ID}, "", lOKC.release); err != nil || n != 1 {
		t.Fatalf("import: %d %v", n, err)
	}
	e.run(t)
	if d := e.item(t, it.ID); d.Status != "imported" || exists(dir) {
		t.Errorf("item: %+v %+v %v", d.LeftoverItem, d.Report, listing(e.dl))
	}
}

func TestLeftoverMusicBrainzDownAndRestart(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
	e.fake.setDown(true)
	// The pauses move the clock until the scan gives up.
	now := time.Now()
	e.svc.now = func() time.Time { return now }
	e.svc.leftovers.wait = func(context.Context, time.Duration) error { now = now.Add(time.Hour); return nil }
	o := e.scanLeft(t)
	if o.Scan.Status != "paused" || o.Scan.Error != ErrMusicBrainzDown {
		t.Fatalf("scan: %+v", o.Scan)
	}
	e.fake.setDown(false)
	if o = e.scanLeft(t); o.Scan.Status != "done" || o.Counts["fits"].N != 1 {
		t.Fatalf("resumed: %+v %+v", o.Scan, o.Counts)
	}
	it := e.one(t, "fits")
	e.exec(t, `UPDATE leftover_items SET status = 'importing'`)
	e.svc.resetLeftovers(ctx)
	if d := e.item(t, it.ID); d.Status != "open" || d.Error != "interrupted" {
		t.Errorf("item: %+v", d.LeftoverItem)
	}
	if strings.Contains(e.item(t, it.ID).ErrorDetail, e.dl) {
		t.Error("path in the error")
	}
}
