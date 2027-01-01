package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// fakeReleases is a MusicBrainz that knows the releases of one release group.
type fakeReleases struct {
	// merged maps a release group to the one MusicBrainz merged it into.
	merged map[string]string
	*httptest.Server
	mu       sync.Mutex
	releases []*musicbrainz.Release
	down     bool
	lookups  []string
	requests int
	// queries are the searches; those containing failing are answered with 500,
	// other requests whose path ends with it with 503.
	queries []string
	failing string
	// shed requests of every URL are answered with 503 before one is served;
	// served counts those that were.
	shed            int
	refused, served map[string]int
}

func (f *fakeReleases) setDown(v bool) {
	f.mu.Lock()
	f.down = v
	f.mu.Unlock()
}

func (f *fakeReleases) lookupLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.lookups, ",")
}

func newFakeReleases(t *testing.T, rels ...*musicbrainz.Release) *fakeReleases {
	f := &fakeReleases{releases: rels}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		if f.down {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if f.shed > 0 {
			u := r.URL.String()
			if f.refused == nil {
				f.refused, f.served = map[string]int{}, map[string]int{}
			}
			if f.refused[u] < f.shed {
				f.refused[u]++
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			f.served[u]++
		}
		if f.failing != "" && strings.HasSuffix(r.URL.Path, f.failing) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == "/ws/2/release" && r.URL.Query().Get("release-group") != "":
			var list []*musicbrainz.Release
			for _, rel := range f.releases {
				group := r.URL.Query().Get("release-group")
				if rel.ReleaseGroup.ID == group || rel.ReleaseGroup.ID == f.merged[group] {
					list = append(list, rel)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"release-count": len(list), "releases": list})
		case r.URL.Path == "/ws/2/release" && r.URL.Query().Get("query") != "":
			q := r.URL.Query().Get("query")
			f.queries = append(f.queries, q)
			if f.failing != "" && strings.Contains(q, f.failing) {
				http.Error(w, "busy", http.StatusInternalServerError)
				return
			}
			list := []musicbrainz.Release{}
			for _, rel := range f.releases {
				if fakeHit(r.URL.Query().Get("query"), rel) {
					hit := *rel
					hit.Score = 100
					list = append(list, hit)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"releases": list})
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/"):
			// A merged group answers with the one it was merged into.
			if group, ok := f.merged[strings.TrimPrefix(r.URL.Path, "/ws/2/release-group/")]; ok {
				_ = json.NewEncoder(w).Encode(musicbrainz.ReleaseGroup{ID: group})
				return
			}
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/ws/2/release/"):
			id := strings.TrimPrefix(r.URL.Path, "/ws/2/release/")
			f.lookups = append(f.lookups, id)
			for _, rel := range f.releases {
				if rel.ID == id {
					_ = json.NewEncoder(w).Encode(rel)
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// fakeHit is the fake's search: the title as a phrase, or, for a search by
// words ("release:(a b) ..."), any word of the title.
func fakeHit(query string, rel *musicbrainz.Release) bool {
	rest, byWords := strings.CutPrefix(query, "release:(")
	if !byWords {
		return strings.Contains(query, musicbrainz.Quote(rel.Title))
	}
	words, _, _ := strings.Cut(rest, ")")
	title := strings.Fields(strings.ToLower(rel.Title))
	return slices.ContainsFunc(strings.Fields(words), func(w string) bool { return len(w) > 1 && slices.Contains(title, w) })
}

type mbTrack struct {
	title string
	ms    int
}

func mbRelease(id, disamb string, media ...[]mbTrack) *musicbrainz.Release {
	r := &musicbrainz.Release{
		ID: id, Title: "OK Computer", Status: "Official", Date: "1997-05-21", Country: "XW", Disambiguation: disamb,
		ArtistCredit: []musicbrainz.Credit{{Name: "Radiohead", Artist: musicbrainz.Artist{ID: radiohead, Name: "Radiohead", SortName: "Radiohead"}}},
		ReleaseGroup: musicbrainz.ReleaseGroup{ID: okcMBID, Title: "OK Computer", FirstReleaseDate: "1997-05-21"},
	}
	for i, m := range media {
		med := musicbrainz.Medium{Position: i + 1, Format: "CD", TrackCount: len(m)}
		for j, t := range m {
			med.Tracks = append(med.Tracks, musicbrainz.Track{
				ID: fmt.Sprintf("%s-t%d-%d", id, i+1, j+1), Position: j + 1, Title: t.title, Length: t.ms,
				Recording: musicbrainz.Recording{ID: fmt.Sprintf("rec-%d-%d", i+1, j+1), Title: t.title},
			})
		}
		r.Media = append(r.Media, med)
	}
	return r
}

var okcTracks = []mbTrack{{"Airbag", 1000}, {"Paranoid Android", 1000}, {"Karma Police", 1000}}

type importEnv struct {
	*dlEnv
	fake *fakeReleases
	lib  string // the library folder
	dl   string // where the "download client" keeps finished downloads
	sc   *scanner.Scanner
}

func newImportEnv(t *testing.T, rels ...*musicbrainz.Release) *importEnv {
	t.Helper()
	d := newDLEnv(t)
	d.configure(t)
	if len(rels) == 0 {
		rels = []*musicbrainz.Release{mbRelease("11111111-1111-4111-8111-111111111111", "", okcTracks)}
	}
	e := &importEnv{dlEnv: d, fake: newFakeReleases(t, rels...), lib: t.TempDir(), dl: t.TempDir()}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.sc = scanner.New(d.pool, e.lib, 1, log)
	e.svc.mb = musicbrainz.New(musicbrainz.Options{BaseURL: e.fake.URL, Retries: 1, Backoff: time.Millisecond})
	e.svc.libraryDir = e.lib
	e.svc.downloadsDirs = []string{e.dl}
	e.svc.scan = func(ctx context.Context, dir string, reread bool) error {
		if reread {
			return e.sc.RescanPath(ctx, dir)
		}
		return e.sc.RunPath(ctx, dir)
	}
	e.svc.log = log
	// Most tests look at the cover file; the default of a new installation is
	// "embedded" and has a test of its own.
	if err := d.svc.settings.Set(context.Background(), SettingImportCover, importer.CoverFolder); err != nil {
		t.Fatal(err)
	}
	return e
}

// rip makes a folder of tagged audio files like a download would hold; the tags are wrong on purpose.
func (e *importEnv) rip(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(e.dl, name)
	for file, title := range files {
		testaudio.Write(t, filepath.Join(dir, file), map[string]string{"title": title, "artist": "radiohead", "album": "ok computer (download)", "genre": "Alternative"})
	}
	return dir
}

var okcFiles = map[string]string{"01 airbag.flac": "Airbag", "02 paranoid android.flac": "Paranoid Android", "03 karma police.flac": "Karma Police"}

// completed adds a finished download of the OK Computer wish. client is the id of a download client.
func (e *importEnv) completed(t *testing.T, protocol, path string) int64 {
	t.Helper()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	var clientID int64
	kind := "qbittorrent"
	if protocol == "usenet" {
		kind = "sabnzbd"
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM download_clients WHERE kind = $1`, kind).Scan(&clientID); err != nil {
		t.Fatal(err)
	}
	var id int64
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO downloads (release_group_mbid, title, guid, protocol, format, client_id, client_name, client_ref, status, progress, client_path, completed_at)
		VALUES ($1, 'Radiohead - OK Computer [FLAC]', 'g', $2, 'flac', $3, 'client', 'abc123', 'completed', 1, $4, now()) RETURNING id`,
		okcMBID, protocol, clientID, path).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE wanted_albums SET status = 'downloading' WHERE release_group_mbid = $1`, okcMBID)
	return id
}

func (e *importEnv) status(t *testing.T, id int64) (status, errCode string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT status, error FROM downloads WHERE id = $1`, id).Scan(&status, &errCode); err != nil {
		t.Fatal(err)
	}
	return
}

func tags(t *testing.T, path string) map[string][]string {
	t.Helper()
	got, err := taglib.ReadTags(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestImportCopiesTagsAndScans(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
	writeImage(t, filepath.Join(dir, "cover.jpg"), "600x600")
	if err := os.WriteFile(filepath.Join(dir, "release.nfo"), []byte("nfo"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)

	if wait := e.run(t); wait > searchPause {
		t.Errorf("after an import the next round comes soon, got %v", wait)
	}
	if st, code := e.status(t, id); st != "imported" || code != "" {
		t.Fatalf("download: %s %q", st, code)
	}
	w := e.wanted(t, okcMBID)
	if w.Status != "imported" || w.Download == nil || w.Download.Status != "imported" {
		t.Errorf("wanted: %+v %+v", w, w.Download)
	}
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	for i, name := range []string{"01 Airbag.flac", "02 Paranoid Android.flac", "03 Karma Police.flac"} {
		p := filepath.Join(album, name)
		if !exists(p) {
			t.Fatalf("%s missing; library holds %v", name, listing(e.lib))
		}
		got := tags(t, p)
		if got["TITLE"][0] != okcTracks[i].title || got["ARTIST"][0] != "Radiohead" || got["ALBUM"][0] != "OK Computer" ||
			got["MUSICBRAINZ_ALBUMID"][0] != "11111111-1111-4111-8111-111111111111" || got["MUSICBRAINZ_RELEASEGROUPID"][0] != okcMBID ||
			got["TRACKNUMBER"][0] != fmt.Sprint(i+1) || got["TRACKTOTAL"][0] != "3" || got["GENRE"][0] != "Alternative" {
			t.Errorf("%s tags: %v", name, got)
		}
		// Copy mode: the download stays where it is, with its own tags (it keeps seeding).
		if old := tags(t, filepath.Join(dir, strings.ToLower(fmt.Sprintf("0%d %s", i+1, strings.TrimSuffix(strings.SplitN(name, " ", 2)[1], ".flac")))+".flac")); old["ALBUM"][0] != "ok computer (download)" {
			t.Errorf("source changed: %v", old)
		}
	}
	if !exists(filepath.Join(album, "cover.jpg")) || exists(filepath.Join(album, "release.nfo")) {
		t.Errorf("cover is kept, nfo is not: %v", listing(album))
	}
	// The scanner read the album: it is in the library now, with the release's ID.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM tracks t JOIN albums a ON a.id = t.album_id WHERE a.release_group_mbid = $1 AND a.mbid = '11111111-1111-4111-8111-111111111111'`, okcMBID).Scan(&n); err != nil || n != 3 {
		t.Errorf("tracks in the library: %d %v", n, err)
	}
	if left := hidden(album); len(left) != 0 {
		t.Errorf("temporary files: %v", left)
	}
	// The client is left alone, and a second round has nothing to do.
	if len(e.qb.deleted) != 0 {
		t.Errorf("client was asked to delete: %v", e.qb.deleted)
	}
	if d, _ := e.svc.Downloads(ctx, 0); len(d) != 1 || d[0].Status != "imported" || d[0].Path == "" || d[0].Summary == nil || d[0].Summary.Files != 3 || d[0].Summary.Cover != "folder" {
		t.Errorf("activity: %+v", d)
	}
	if again, err := e.svc.importNext(ctx); err != nil || again {
		t.Errorf("second import: %v %v", again, err)
	}
}

func listing(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(dir, p)
			out = append(out, r)
		}
		return nil
	})
	return out
}

func hidden(dir string) []string {
	var out []string
	for _, f := range listing(dir) {
		if strings.HasPrefix(filepath.Base(f), ".") {
			out = append(out, f)
		}
	}
	return out
}

func TestImportMoveRemovesSourceAndClientEntry(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("move"), RemoveFromClient: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("download: %s %q", st, code)
	}
	if exists(dir) {
		t.Errorf("moved download is still there: %v", listing(dir))
	}
	if !exists(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "01 Airbag.flac")) {
		t.Error("not in the library")
	}
	if got := strings.Join(e.qb.deleted, ","); got != "abc123:true" {
		t.Errorf("client was asked: %q", got)
	}
}

func TestImportCopyKeepsTorrentInClientEvenWhenRemovalIsOn(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{RemoveFromClient: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	e.completed(t, "torrent", dir)
	e.run(t)
	if len(e.qb.deleted) != 0 || !exists(dir) {
		t.Errorf("a copied torrent keeps seeding: deleted %v, folder %v", e.qb.deleted, exists(dir))
	}
	// A Usenet download is copied or moved by its own setting (default: moved) and removed from the client.
}

func TestImportUsenetMovesByDefault(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "usenet", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "imported" || exists(dir) {
		t.Errorf("usenet default is move: %s, folder there %v", st, exists(dir))
	}
}

func TestImportClearsSABHistory(t *testing.T) {
	for name, c := range map[string]struct {
		remove, clearHistory bool
		want                 string
	}{
		"history only": {false, true, "queue:abc123:0,history:abc123:0:archive=0"},
		"both":         {true, true, "queue:abc123:1,history:abc123:1:archive=0"},
		"removal only": {true, false, "queue:abc123:1,history:abc123:1:archive=0"},
		"neither":      {false, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newImportEnv(t)
			if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{RemoveFromClient: ptr(c.remove), ClearHistory: ptr(c.clearHistory)}); err != nil {
				t.Fatal(err)
			}
			id := e.completed(t, "usenet", e.rip(t, "release", okcFiles))
			e.run(t)
			if st, code := e.status(t, id); st != "imported" {
				t.Fatalf("download: %s %q", st, code)
			}
			e.sab.mu.Lock()
			defer e.sab.mu.Unlock()
			if got := strings.Join(e.sab.deleted, ","); got != c.want {
				t.Errorf("SABnzbd was asked: %q, want %q", got, c.want)
			}
		})
	}
}

func TestImportClearHistoryLeavesTorrents(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{ModeTorrent: ptr("move"), ClearHistory: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" || exists(dir) {
		t.Fatalf("download: %s %q, folder there %v", st, code, exists(dir))
	}
	if len(e.qb.deleted) != 0 || len(e.sab.deleted) != 0 {
		t.Errorf("a client was asked to delete: %v %v", e.qb.deleted, e.sab.deleted)
	}
}

func TestImportHardlinkFallsBackToCopyWhenTagsChange(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	if _, err := e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("hardlink")}); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "imported" {
		t.Fatalf("status %s", st)
	}
	src, _ := os.Stat(filepath.Join(dir, "01 airbag.flac"))
	dst, _ := os.Stat(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "01 Airbag.flac"))
	if os.SameFile(src, dst) {
		t.Error("hard link although the tags had to change: the seeding file would be modified")
	}
	if old := tags(t, filepath.Join(dir, "01 airbag.flac")); old["ALBUM"][0] != "ok computer (download)" {
		t.Errorf("source tags changed: %v", old)
	}
}

func TestImportBlocksIncompleteAndReviews(t *testing.T) {
	e := newImportEnv(t)
	e.keepIncomplete(t)
	ctx := context.Background()
	files := map[string]string{"01 airbag.flac": "Airbag", "02 paranoid android.flac": "Paranoid Android"} // Karma Police is missing
	dir := e.rip(t, "release", files)
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	if listing(e.lib) != nil {
		t.Errorf("library touched: %v", listing(e.lib))
	}
	review, err := e.svc.ImportReview(ctx)
	if err != nil || len(review) != 1 {
		t.Fatalf("review: %+v %v", review, err)
	}
	r := review[0]
	if r.Album != "OK Computer" || r.Report.Files != 2 || len(r.Report.Reasons) == 0 || r.Report.Reasons[0].Code != ReasonMissingTracks || r.Report.Reasons[0].N != 1 {
		t.Errorf("reasons: %+v", r.Report)
	}
	if len(r.Report.Candidates) != 1 || !r.Report.Candidates[0].Best || len(r.Report.Candidates[0].Rows) != 3 || r.Report.Candidates[0].Missing != 1 {
		t.Fatalf("candidates: %+v", r.Report.Candidates)
	}
	rows := r.Report.Candidates[0].Rows
	if rows[0].File != "01 airbag.flac" || rows[0].Title != "Airbag" || rows[2].File != "" || rows[2].Title != "Karma Police" {
		t.Errorf("rows: %+v", rows)
	}
	// Members see that the album is being imported, nothing more.
	if mine, _ := e.svc.Downloads(ctx, e.anna.ID); len(mine) != 1 || mine[0].Redact().Status != "import_blocked" || mine[0].Redact().Error != "" || mine[0].Redact().Path != "" {
		t.Errorf("member view: %+v", mine)
	}
	// A blocked import stays blocked until somebody decides; it is not retried by itself.
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Errorf("status after another round: %s", st)
	}
	if !errors.Is(e.svc.Retry(ctx, okcMBID, false), ErrActiveDownload) {
		t.Error("album is searched again while its import waits")
	}

	// Import anyway with the release the admin picks.
	if err := e.svc.ImportWith(ctx, id, "not-an-id"); err == nil {
		t.Error("bad id accepted")
	}
	if err := e.svc.ImportWith(ctx, id, r.Report.Candidates[0].MBID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.status(t, id); st != "completed" {
		t.Errorf("queued again: %s", st)
	}
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("after the decision: %s %q", st, code)
	}
	if got := listing(filepath.Join(e.lib, "Radiohead")); len(got) != 2 {
		t.Errorf("imported: %v", got)
	}
	if err := e.svc.ImportWith(ctx, id, r.Report.Candidates[0].MBID); !errors.Is(err, ErrNotBlocked) {
		t.Errorf("decision on a finished import: %v", err)
	}
	if err := e.svc.RecheckImport(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func TestImportDiscardSearchesAgain(t *testing.T) {
	e := newImportEnv(t)
	e.keepIncomplete(t)
	ctx := context.Background()
	dir := e.rip(t, "release", map[string]string{"01 foo.flac": "Foo", "02 bar.flac": "Bar"})
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	if err := e.svc.DiscardImport(ctx, id); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "failed" || code != "import_discarded" {
		t.Errorf("discarded: %s %q", st, code)
	}
	if w := e.wanted(t, okcMBID); w.Status != "wanted" || w.Detail != "download_failed" {
		t.Errorf("album: %+v", w)
	}
	if got := strings.Join(e.qb.deleted, ","); got != "abc123:true" {
		t.Errorf("client: %q", got)
	}
	if err := e.svc.DiscardImport(ctx, id); !errors.Is(err, ErrNotBlocked) {
		t.Errorf("twice: %v", err)
	}
}

func TestImportRecheck(t *testing.T) {
	e := newImportEnv(t)
	e.keepIncomplete(t)
	ctx := context.Background()
	dir := e.rip(t, "release", map[string]string{"01 airbag.flac": "Airbag"})
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	// The rest of the album arrives (the client finished moving files), then the admin looks again.
	for f, title := range map[string]string{"02 paranoid android.flac": "Paranoid Android", "03 karma police.flac": "Karma Police"} {
		testaudio.Write(t, filepath.Join(dir, f), map[string]string{"title": title})
	}
	if err := e.svc.RecheckImport(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if st, _ := e.status(t, id); st != "imported" {
		t.Errorf("status %s", st)
	}
}

func TestImportPicksTheRightEdition(t *testing.T) {
	std := mbRelease("11111111-1111-4111-8111-111111111111", "", okcTracks)
	deluxe := mbRelease("22222222-2222-4222-8222-222222222222", "Deluxe", append(append([]mbTrack{}, okcTracks...), mbTrack{"Lucky", 1000}))
	single := mbRelease("33333333-3333-4333-8333-333333333333", "", okcTracks[:1])
	e := newImportEnv(t, single, deluxe, std)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "imported" {
		t.Fatalf("status %s", st)
	}
	var mbid string
	if err := e.pool.QueryRow(context.Background(), `SELECT mbid::text FROM albums WHERE release_group_mbid = $1`, okcMBID).Scan(&mbid); err != nil || mbid != std.ID {
		t.Errorf("album release: %s %v", mbid, err)
	}
	// Releases are looked at closest layout first, and the search stops at a perfect fit.
	if got := e.fake.lookupLog(); got != std.ID {
		t.Errorf("lookups: %s", got)
	}
}

func TestImportMultiDisc(t *testing.T) {
	two := mbRelease("44444444-4444-4444-8444-444444444444", "", []mbTrack{{"Airbag", 1000}, {"Paranoid Android", 1000}}, []mbTrack{{"Karma Police", 1000}})
	e := newImportEnv(t, two)
	dir := e.rip(t, "release", map[string]string{"CD1/01 airbag.flac": "Airbag", "CD1/02 paranoid android.flac": "Paranoid Android", "CD2/01 karma police.flac": "Karma Police"})
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("status %s %q", st, code)
	}
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	if got := listing(album); !slices.Equal(got, []string{"1-01 Airbag.flac", "1-02 Paranoid Android.flac", "2-01 Karma Police.flac"}) {
		t.Errorf("files: %v", got)
	}
	if got := tags(t, filepath.Join(album, "2-01 Karma Police.flac")); got["DISCNUMBER"][0] != "2" || got["DISCTOTAL"][0] != "2" || got["TRACKNUMBER"][0] != "1" || got["TRACKTOTAL"][0] != "1" {
		t.Errorf("tags: %v", got)
	}
}

func TestImportRefusesWhatIsInTheLibrary(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okcMBID)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	rev, _ := e.svc.ImportReview(context.Background())
	if len(rev) != 1 || rev[0].Report.Reasons[0].Code != ReasonInLibrary {
		t.Errorf("reasons: %+v", rev)
	}
	if listing(e.lib) != nil {
		t.Errorf("library touched: %v", listing(e.lib))
	}
}

func TestImportNeverOverwritesFiles(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	mine := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "02 Paranoid Android.flac")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	if got, _ := os.ReadFile(mine); string(got) != "precious" {
		t.Error("file overwritten")
	}
	if len(listing(e.lib)) != 1 {
		t.Errorf("other files written: %v", listing(e.lib))
	}
}

func TestImportWaitsForLibraryAndMusicBrainz(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)

	// The library is missing (a mount that is not there yet): wait, don't block.
	good := e.svc.libraryDir
	e.svc.libraryDir = filepath.Join(good, "not-there")
	e.run(t)
	if st, code := e.status(t, id); st != "completed" || code != ErrLibraryMissing {
		t.Fatalf("missing library: %s %q", st, code)
	}
	if info, _ := e.svc.ImportInfo(context.Background()); info.Library.Status != "not_found" {
		t.Errorf("library status: %+v", info.Library)
	}
	if wait := e.run(t); wait > retryLibrary || wait <= 0 {
		t.Errorf("wait: %v", wait)
	}
	// Not due yet: nothing happens.
	e.svc.libraryDir = good
	e.run(t)
	if st, _ := e.status(t, id); st != "completed" {
		t.Fatalf("retried too early: %s", st)
	}
	e.advance(retryLibrary + time.Second)

	// MusicBrainz is down: wait again.
	e.fake.setDown(true)
	e.run(t)
	if st, code := e.status(t, id); st != "completed" || code != ErrMusicBrainzDown {
		t.Fatalf("musicbrainz down: %s %q", st, code)
	}
	if listing(e.lib) != nil {
		t.Errorf("library touched: %v", listing(e.lib))
	}
	e.fake.setDown(false)
	e.advance(retryMusicBrainz + time.Second)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" || code != "" {
		t.Errorf("after recovery: %s %q", st, code)
	}
}

func TestImportPathMapping(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "Radiohead - OK Computer", okcFiles)
	// The client calls its download folder /downloads, Fjolka sees it somewhere else.
	id := e.completed(t, "torrent", "/downloads/Radiohead - OK Computer")
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("without a mapping: %s", st)
	}
	rev, _ := e.svc.ImportReview(ctx)
	if len(rev) != 1 || rev[0].Report.Reasons[0].Code != ReasonOutsideDownloads || rev[0].Report.Reasons[0].Detail != e.dl {
		t.Errorf("reasons: %+v", rev)
	}
	clients, _ := e.svc.DownloadClients(ctx)
	if _, err := e.svc.UpdateDownloadClient(ctx, clients[0].ID, ClientInput{RemotePath: ptr("/downloads/"), LocalPath: ptr(e.dl)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecheckImport(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Errorf("with the mapping: %s %q (source %s)", st, code, dir)
	}
}

func TestImportAfterACrash(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	// The first run got as far as placing one file and left a temporary one behind, then the server died.
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "01 Airbag.flac"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, fmt.Sprintf(".fjolka-%d-02 Paranoid Android.flac", id)), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.recorded(t, id, "01 Airbag.flac")
	e.svc.resetImports(ctx) // what Run does at start
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("after the crash: %s %q", st, code)
	}
	if got := listing(album); len(got) != 3 || len(hidden(album)) != 0 {
		t.Errorf("files: %v", got)
	}
	if got := tags(t, filepath.Join(album, "01 Airbag.flac")); got["TITLE"][0] != "Airbag" {
		t.Errorf("half written file was kept: %v", got)
	}

	// A move that had deleted its source before the crash is finished from what is in the library.
	e2 := newImportEnv(t)
	dir2 := e2.rip(t, "release", okcFiles)
	id2 := e2.completed(t, "torrent", dir2)
	album2 := filepath.Join(e2.lib, "Radiohead", "OK Computer (1997)")
	if err := os.MkdirAll(album2, 0o755); err != nil {
		t.Fatal(err)
	}
	testaudio.Write(t, filepath.Join(album2, "01 Airbag.flac"), map[string]string{"title": "Airbag"})
	if err := os.RemoveAll(dir2); err != nil {
		t.Fatal(err)
	}
	e2.exec(t, `UPDATE downloads SET status = 'importing', import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id2, album2,
		`{"files":3,"placed":["Radiohead/OK Computer (1997)/01 Airbag.flac","Radiohead/OK Computer (1997)/02 Paranoid Android.flac"]}`)
	e2.svc.resetImports(ctx)
	e2.run(t)
	if st, code := e2.status(t, id2); st != "imported" {
		t.Errorf("source gone after the move: %s %q", st, code)
	}
}

func TestImportFindsNothingToMatch(t *testing.T) {
	e := newImportEnv(t, mbRelease("11111111-1111-4111-8111-111111111111", "", okcTracks))
	e.fake.releases[0].ReleaseGroup.ID = "ffffffff-ffff-4fff-8fff-ffffffffffff" // another album
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	rev, _ := e.svc.ImportReview(context.Background())
	if rev[0].Report.Reasons[0].Code != ReasonNoRelease {
		t.Errorf("reasons: %+v", rev[0].Report)
	}

	// A folder without audio.
	e3 := newImportEnv(t)
	empty := filepath.Join(e3.dl, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(empty, "x.nfo"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	id3 := e3.completed(t, "torrent", empty)
	e3.run(t)
	rev, _ = e3.svc.ImportReview(context.Background())
	if st, _ := e3.status(t, id3); st != "import_blocked" || rev[0].Report.Reasons[0].Code != ReasonNoAudio || rev[0].Report.Reasons[0].N != 1 {
		t.Errorf("no audio: %s %+v", st, rev)
	}
}

func TestImportOfflineAndImporterOff(t *testing.T) {
	e := newImportEnv(t)
	e.svc.online = false
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Errorf("offline: %s", st)
	}
	// Without a library folder the importer does nothing at all.
	e2 := newImportEnv(t)
	e2.svc.libraryDir = ""
	dir2 := e2.rip(t, "release", okcFiles)
	id2 := e2.completed(t, "torrent", dir2)
	e2.run(t)
	if st, _ := e2.status(t, id2); st != "completed" {
		t.Errorf("importer off: %s", st)
	}
}

func TestImportSettings(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	info, err := e.svc.ImportInfo(ctx)
	if err != nil || info.ModeTorrent != "copy" || info.ModeUsenet != "move" || info.RemoveFromClient || info.ClearHistory || info.Template == "" || info.Library.Status != "ok" {
		t.Fatalf("defaults: %+v %v", info, err)
	}
	info, err = e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("hardlink"), Template: ptr("{albumartist} - {album}/{track:02} {title}"), RemoveFromClient: ptr(true), ClearHistory: ptr(true)})
	if err != nil || info.ModeTorrent != "hardlink" || info.ModeUsenet != "move" || !info.RemoveFromClient || !info.ClearHistory || info.Template != "{albumartist} - {album}/{track:02} {title}" {
		t.Fatalf("saved: %+v %v", info, err)
	}
	for _, in := range []ImportInput{{ModeTorrent: ptr("delete")}, {ModeUsenet: ptr("")}, {Template: ptr("{nope}/{title}")}, {Template: ptr("../{title}")}} {
		if _, err := e.svc.SetImportSettings(ctx, in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	if got, _ := e.svc.ImportSettings(ctx); got.ModeTorrent != "hardlink" || !got.ClearHistory {
		t.Errorf("a refused change altered the settings: %+v", got)
	}
	p := PreviewTemplate("{albumartist}/{album} ({year})/{disc:?}{track:02} - {title}.{ext}", nil)
	if !p.OK || p.Single != "Radiohead/OK Computer (1997)/02 - Paranoid Android.flac" || p.Multi != "Radiohead/OK Computer OKNOTOK (2017)/2-03 - The Tourist.flac" {
		t.Errorf("preview: %+v", p)
	}
	if p := PreviewTemplate("{foo}", nil); p.OK || p.Error == "" {
		t.Errorf("bad preview: %+v", p)
	}
	// The library is read-only as far as Fjolka can tell when the folder is missing.
	e.svc.libraryDir = filepath.Join(e.lib, "gone")
	if l := e.svc.LibraryStatus(); l.Status != "not_found" {
		t.Errorf("library: %+v", l)
	}
	e.svc.libraryDir = ""
	if l := e.svc.LibraryStatus(); l.Status != "not_set" {
		t.Errorf("library: %+v", l)
	}
}

func TestClientPathMapping(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	c, err := e.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("qbittorrent"), Name: ptr("Mapped"), URL: &e.qb.URL, RemotePath: ptr(" /downloads/ "), LocalPath: ptr(e.dl + "/")})
	if err != nil || c.RemotePath != "/downloads" || c.LocalPath != e.dl {
		t.Fatalf("created: %+v %v", c, err)
	}
	for _, in := range []ClientInput{
		{RemotePath: ptr("/downloads"), LocalPath: ptr("")}, // one side only
		{RemotePath: ptr(""), LocalPath: ptr("/data")},
		{RemotePath: ptr("/downloads"), LocalPath: ptr("data")}, // not absolute
	} {
		if _, err := e.svc.UpdateDownloadClient(ctx, c.ID, in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	// Both empty removes the mapping.
	if c, err = e.svc.UpdateDownloadClient(ctx, c.ID, ClientInput{RemotePath: ptr(""), LocalPath: ptr("")}); err != nil || c.RemotePath != "" || c.LocalPath != "" {
		t.Errorf("cleared: %+v %v", c, err)
	}
	// The test looks at the folder as Fjolka sees it.
	res, err := e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("qbittorrent"), URL: &e.qb.URL, RemotePath: ptr("/downloads"), LocalPath: ptr(e.dl)})
	if err != nil || !res.OK || len(res.Notes) != 0 {
		t.Errorf("good mapping: %+v %v", res, err)
	}
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("qbittorrent"), URL: &e.qb.URL, RemotePath: ptr("/downloads"), LocalPath: ptr(filepath.Join(e.dl, "nope"))})
	if !res.OK || !slices.Equal(res.Notes, []string{NoteLocalPathMissing}) {
		t.Errorf("missing folder: %+v", res)
	}
	// Outside the downloads folder: refused on save, reported by the test.
	for _, out := range []string{"/etc", "/data/downloads", e.dl + "/../x", e.dl + "2"} {
		_, err := e.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("qbittorrent"), Name: ptr("Out"), URL: &e.qb.URL, RemotePath: ptr("/downloads"), LocalPath: ptr(out)})
		var od ErrOutsideDownloads
		if !errors.As(err, &od) {
			t.Errorf("%s accepted: %v", out, err)
		}
		if res, _ := e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("qbittorrent"), URL: &e.qb.URL, RemotePath: ptr("/downloads"), LocalPath: ptr(out)}); res.OK || res.Code != "outside_downloads" {
			t.Errorf("test of %s: %+v", out, res)
		}
	}
	// Without a mapping the path of the client counts.
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("qbittorrent"), URL: &e.qb.URL, SavePath: ptr("/elsewhere")})
	if !res.OK || !slices.Contains(res.Notes, NoteOutsideDownloads) {
		t.Errorf("client path outside: %+v", res)
	}
	// Several folders: a path in any of them is fine.
	second := t.TempDir()
	e.svc.downloadsDirs = []string{e.dl, second}
	if _, err := e.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("sabnzbd"), Name: ptr("Two"), URL: &e.qb.URL, RemotePath: ptr("/data"), LocalPath: ptr(second + "/usenet")}); err != nil {
		t.Errorf("second folder: %v", err)
	}
	e.svc.downloadsDirs = nil
	if _, err := e.svc.CreateDownloadClient(ctx, ClientInput{Kind: ptr("sabnzbd"), Name: ptr("None"), URL: &e.qb.URL, RemotePath: ptr("/data"), LocalPath: ptr(e.dl)}); err == nil {
		t.Error("accepted without a downloads folder")
	}
	e.svc.downloadsDirs = []string{e.dl}
	res, _ = e.svc.TestDownloadClient(ctx, 0, ClientInput{Kind: ptr("qbittorrent"), URL: &e.qb.URL, RemotePath: ptr("/downloads")})
	if res.OK || res.Code != "invalid" {
		t.Errorf("half a mapping: %+v", res)
	}
}
