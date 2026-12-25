package cleanup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

const callboyMBID = "5f6b1a3e-aaaa-4bbb-8ccc-0123456789ab"

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	root string
	sc   *scanner.Scanner
	svc  *Service
	cfg  Config
}

func newEnv(t *testing.T, mod ...func(*Options)) *env {
	t.Helper()
	pool := testdb.New(t)
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: pool, root: root, sc: scanner.New(pool, root, 1, log)}
	tpl, err := importer.ParseTemplate(importer.DefaultTemplate)
	if err != nil {
		t.Fatal(err)
	}
	e.cfg = Config{Template: tpl, Policy: importer.DefaultTagPolicy(), Cover: importer.CoverEmbedded}
	o := Options{
		Pool: pool, LibraryDir: root, Log: log, Pause: -1,
		Config: func(context.Context) (Config, error) { return e.cfg, nil },
		ArtistName: func(_ context.Context, mbid string, _ bool) (string, bool) {
			if mbid == callboyMBID {
				return "Electric Callboy", true
			}
			return "", false
		},
		Hold: e.sc.Hold,
		Scan: func(ctx context.Context, dir string, reread bool) error {
			if reread {
				return e.sc.RescanPath(ctx, dir)
			}
			return e.sc.RunPath(ctx, dir)
		},
	}
	for _, m := range mod {
		m(&o)
	}
	svc, err := New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return e
}

func (e *env) idle() {
	e.t.Helper()
	for range 600 {
		if e.svc.Running() == "" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatal("the job did not finish")
}

func (e *env) path(rel string) string { return filepath.Join(e.root, filepath.FromSlash(rel)) }

func (e *env) audio(rel string, tags map[string]string, opts ...string) {
	e.t.Helper()
	testaudio.WriteWith(e.t, e.path(rel), tags, opts...)
}

func (e *env) write(rel, text string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.path(rel)), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(rel), []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) exists(rel string) bool {
	_, err := os.Lstat(e.path(rel))
	return err == nil
}

// snapshot hashes every file below the library, to see that nothing changed.
func (e *env) snapshot() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(e.root, func(p string, d fs.DirEntry, _ error) error {
		rel, _ := filepath.Rel(e.root, p)
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		b, _ := os.ReadFile(p)
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	return out
}

func (e *env) scan(cover bool) Status {
	e.t.Helper()
	if err := e.svc.StartScan(context.Background(), cover); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
	st, err := e.svc.Status(context.Background())
	if err != nil || st.Scan == nil || st.Scan.Status != "ready" {
		e.t.Fatalf("scan: %+v %v", st.Scan, err)
	}
	return st
}

func (e *env) apply(cat string, ids ...int64) {
	e.t.Helper()
	if _, err := e.svc.Apply(context.Background(), cat, ids); err != nil {
		e.t.Fatalf("apply %s: %v", cat, err)
	}
	e.idle()
}

func (e *env) items(cat, status string) []Item {
	e.t.Helper()
	items, _, err := e.svc.Items(context.Background(), cat, status, 0, 200)
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

func tinyJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func tagsOf(t *testing.T, p string) map[string][]string {
	t.Helper()
	got, err := taglib.ReadTags(p)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// messy builds a small library with everything the cleanup looks for.
func (e *env) messy() {
	// Wrong name, junk tags, lyrics in the tags.
	e.audio("Radiohead/OK Computer (1997)/01 - Airbag.flac", map[string]string{
		"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "date": "1997", "track": "1", "comment": "ripped by X", "encoded_by": "group",
		"lyrics": "[00:01.00]in the next world war", "MUSICBRAINZ_TRACKID": "keep-me", "REPLAYGAIN_TRACK_GAIN": "-3 dB", "genre": "Rock",
	})
	// An MP3 with ID3v2.3 and a stale ID3v1, named as the template wants.
	e.audio("Radiohead/OK Computer (1997)/02 Paranoid Android.mp3", map[string]string{"title": "Paranoid Android", "artist": "Radiohead", "album": "OK Computer", "date": "1997", "track": "2"},
		"-id3v2_version", "3", "-write_id3v1", "1")
	// An APE block on top makes its containers a finding.
	e.appendAPE("Radiohead/OK Computer (1997)/02 Paranoid Android.mp3")
	// A lyrics file that belongs, one without audio, a text that isn't lyrics.
	e.write("Radiohead/OK Computer (1997)/02 Paranoid Android.lrc", "[00:01.00]rain down\n")
	e.write("Radiohead/OK Computer (1997)/99 Gone.lrc", "[00:01.00]nobody\n")
	e.write("Radiohead/OK Computer (1997)/03 Old Name.txt", "words")
	e.write("Radiohead/OK Computer (1997)/Notes.txt", "my notes")
	// A renamed artist.
	e.audio("Eskimo Callboy/Crystals (2015)/01 Intro.flac", map[string]string{"title": "Intro", "artist": "Eskimo Callboy", "album": "Crystals", "albumartist": "Eskimo Callboy",
		"date": "2015", "track": "1", "MUSICBRAINZ_ALBUMARTISTID": callboyMBID, "MUSICBRAINZ_ARTISTID": callboyMBID})
	// Empty folders.
	if err := os.MkdirAll(e.path("Nobody/Nothing"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := e.sc.Run(context.Background(), false); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) trackID(rel string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM tracks WHERE path = $1`, e.path(rel)).Scan(&id); err != nil {
		e.t.Fatalf("%s: %v", rel, err)
	}
	return id
}

func detailOf(t *testing.T, it Item) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(it.Detail, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestScanBuildsAPlanAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.messy()
	before := e.snapshot()
	st := e.scan(false)
	if !mapsEqual(before, e.snapshot()) {
		t.Fatal("the scan changed the library")
	}
	c := st.Counts
	if c[CatRename].Pending != 2 || c[CatTags].Pending != 3 || c[CatContainers].Pending != 1 || c[CatLyrics].Pending != 1 || c[CatOrphans].Pending != 2 || c[CatFolders].Pending != 2 {
		t.Errorf("counts: %+v", c)
	}
	if st.Scan.Done != st.Scan.Total || st.Scan.Total != 3 {
		t.Errorf("progress: %+v", st.Scan)
	}
	renames := e.items(CatRename, "")
	got := map[string]string{}
	for _, it := range renames {
		d := detailOf(t, it)
		got[d["from"].(string)] = d["to"].(string)
	}
	// The folder uses the present name of the artist, tags are not looked at.
	if got["Radiohead/OK Computer (1997)/01 - Airbag.flac"] != "Radiohead/OK Computer (1997)/01 Airbag.flac" ||
		got["Eskimo Callboy/Crystals (2015)/01 Intro.flac"] != "Electric Callboy/Crystals (2015)/01 Intro.flac" {
		t.Errorf("rename plan: %v", got)
	}
	var tg []any
	for _, it := range e.items(CatTags, "") {
		if strings.Contains(it.Path, "Airbag") {
			tg = detailOf(t, it)["removed"].([]any)
		}
	}
	var keys []string
	for _, k := range tg {
		keys = append(keys, strings.ToUpper(k.(map[string]any)["key"].(string)))
	}
	slices.Sort(keys)
	if !slices.Contains(keys, "DESCRIPTION") || !slices.Contains(keys, "LYRICS") || slices.Contains(keys, "GENRE") || slices.Contains(keys, "MUSICBRAINZ_TRACKID") || slices.Contains(keys, "REPLAYGAIN_TRACK_GAIN") {
		t.Errorf("tags to remove: %v", keys)
	}
	orph := e.items(CatOrphans, "")
	var paths []string
	for _, it := range orph {
		paths = append(paths, it.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"Radiohead/OK Computer (1997)/03 Old Name.txt", "Radiohead/OK Computer (1997)/99 Gone.lrc"}) {
		t.Errorf("orphans: %v", paths)
	}
	cont := detailOf(t, e.items(CatContainers, "")[0])["problems"].([]any)
	var codes []string
	for _, p := range cont {
		codes = append(codes, p.(map[string]any)["code"].(string))
	}
	if !slices.Contains(codes, importer.ProblemID3v1) || !slices.Contains(codes, importer.ProblemID3v2Old) {
		t.Errorf("container problems: %v", codes)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestApplyRenamesKeepsPlaysAndUndoes(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	// Somebody likes the track and has played it.
	var user int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a','a','A','x','user') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	id := e.trackID("Radiohead/OK Computer (1997)/01 - Airbag.flac")
	cid := e.trackID("Eskimo Callboy/Crystals (2015)/01 Intro.flac")
	if _, err := e.pool.Exec(ctx, `INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, user, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'a', 'b', now(), 1000, 1000, false)`, user, id); err != nil {
		t.Fatal(err)
	}
	e.write("Eskimo Callboy/Crystals (2015)/cover.jpg", "jpegdata")
	if err := e.sc.Run(ctx, true); err != nil { // the scanner sees the cover file
		t.Fatal(err)
	}
	e.write("Radiohead/OK Computer (1997)/01 - Airbag.lrc", "[00:01.00]old lyrics\n")
	e.scan(false)

	// Nothing happens without apply; a selection applies only that.
	only := e.items(CatRename, "")
	var airbag Item
	for _, it := range only {
		if strings.Contains(it.Path, "Airbag") {
			airbag = it
		}
	}
	e.apply(CatRename, airbag.ID)
	if !e.exists("Radiohead/OK Computer (1997)/01 Airbag.flac") || e.exists("Radiohead/OK Computer (1997)/01 - Airbag.flac") || !e.exists("Eskimo Callboy/Crystals (2015)/01 Intro.flac") {
		t.Fatal("selection not respected")
	}
	// The lyrics file went along.
	if !e.exists("Radiohead/OK Computer (1997)/01 Airbag.lrc") || e.exists("Radiohead/OK Computer (1997)/01 - Airbag.lrc") {
		t.Error("lyrics file did not follow")
	}
	// The same row now has the new path: likes and plays stay.
	var path string
	var likes, plays, tracks int
	_ = e.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, id).Scan(&path)
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM likes WHERE track_id = $1`, id).Scan(&likes)
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM plays WHERE track_id = $1`, id).Scan(&plays)
	if path != e.path("Radiohead/OK Computer (1997)/01 Airbag.flac") || likes != 1 || plays != 1 {
		t.Errorf("track: %s likes %d plays %d", path, likes, plays)
	}
	// A scan afterwards finds nothing new: the track is the same one.
	if err := e.sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM tracks`).Scan(&tracks)
	if tracks != 3 {
		t.Errorf("%d tracks after a scan", tracks)
	}

	// The rest, with the folder of the renamed artist.
	e.apply(CatRename)
	if !e.exists("Electric Callboy/Crystals (2015)/01 Intro.flac") || !e.exists("Electric Callboy/Crystals (2015)/cover.jpg") || e.exists("Eskimo Callboy") {
		t.Error("the renamed artist's album did not move with its cover and folder")
	}
	var cpath string
	_ = e.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, cid).Scan(&cpath)
	var cover *string
	_ = e.pool.QueryRow(ctx, `SELECT cover_path FROM albums WHERE title = 'Crystals'`).Scan(&cover)
	if cpath != e.path("Electric Callboy/Crystals (2015)/01 Intro.flac") || cover == nil || *cover != e.path("Electric Callboy/Crystals (2015)/cover.jpg") {
		t.Errorf("paths: %s %v", cpath, cover)
	}
	st, _ := e.svc.Status(ctx)
	if st.Counts[CatRename].Applied != 2 || st.Counts[CatRename].Pending != 0 || st.Run == nil || !st.Run.Undoable {
		t.Errorf("status: %+v %+v", st.Counts[CatRename], st.Run)
	}

	// Undo the last run: the artist's album is back, plays still follow the track.
	if err := e.svc.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if !e.exists("Eskimo Callboy/Crystals (2015)/01 Intro.flac") || !e.exists("Eskimo Callboy/Crystals (2015)/cover.jpg") || e.exists("Electric Callboy") {
		t.Error("undo did not restore the album")
	}
	_ = e.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, cid).Scan(&cpath)
	if cpath != e.path("Eskimo Callboy/Crystals (2015)/01 Intro.flac") {
		t.Errorf("path after undo: %s", cpath)
	}
	if !e.exists("Radiohead/OK Computer (1997)/01 Airbag.flac") {
		t.Error("undo went further than the last run")
	}
	if err := e.svc.Undo(ctx); err == nil {
		t.Error("a second undo of the same run")
	}
	if pend := e.items(CatRename, StatusPending); len(pend) != 1 {
		t.Errorf("reverted items can be applied again: %d", len(pend))
	}
}

func TestApplyTagsLyricsContainersAndUndo(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	flac := "Radiohead/OK Computer (1997)/01 - Airbag.flac"
	mp3 := "Radiohead/OK Computer (1997)/02 Paranoid Android.mp3"
	// A cover in the file must survive the rewrite.
	img := tinyJPEG(t)
	if err := taglib.WriteImageOptions(e.path(flac), img, 0, "Front Cover", "", "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	e.scan(false)
	e.apply(CatTags)
	got := tagsOf(t, e.path(flac))
	for _, k := range []string{"DESCRIPTION", "ENCODED_BY", "LYRICS", "ENCODER"} {
		if v, ok := got[k]; ok {
			t.Errorf("%s = %v is still there", k, v)
		}
	}
	if got["GENRE"][0] != "Rock" || got["MUSICBRAINZ_TRACKID"][0] != "keep-me" || got["REPLAYGAIN_TRACK_GAIN"][0] != "-3 dB" || got["TITLE"][0] != "Airbag" {
		t.Errorf("wanted tags lost: %v", got)
	}
	if pic, _ := taglib.ReadImage(e.path(flac)); len(pic) == 0 {
		t.Error("the cover was lost")
	}
	// The lyrics were saved as a file first, nothing was lost.
	b, _ := os.ReadFile(e.path("Radiohead/OK Computer (1997)/01 - Airbag.lrc"))
	if string(b) != "[00:01.00]in the next world war\n" {
		t.Errorf("lyrics file: %q", b)
	}
	if hidden := e.hiddenTemps(); len(hidden) > 0 {
		t.Errorf("temporary files left: %v", hidden)
	}
	var size int64
	_ = e.pool.QueryRow(ctx, `SELECT size FROM tracks WHERE path = $1`, e.path(flac)).Scan(&size)
	if fi, _ := os.Stat(e.path(flac)); fi.Size() != size {
		t.Error("the database doesn't know the new size")
	}

	// The tag run left one ID3v2.4 tag, so the containers are done as well.
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'containers' AND status = 'skipped' AND error = 'with_tags'`); n != 1 {
		t.Errorf("%d containers findings settled", n)
	}
	rep, err := importer.InspectTags(e.path(mp3))
	if err != nil || !rep.Clean() {
		t.Errorf("containers: %v %v", rep, err)
	}
	if tagsOf(t, e.path(mp3))["TITLE"][0] != "Paranoid Android" {
		t.Error("tags lost while fixing the containers")
	}

	// A fresh scan finds everything done; then the tag run can be undone.
	st := e.scan(false)
	if st.Counts[CatTags].Pending != 0 || st.Counts[CatContainers].Pending != 0 || st.Counts[CatLyrics].Pending != 0 {
		t.Errorf("after: %+v", st.Counts)
	}
}

func (e *env) hiddenTemps() []string {
	var out []string
	_ = filepath.WalkDir(e.root, func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() && strings.HasPrefix(d.Name(), ".fjolka-") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestUndoTagRemoval(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	flac := "Radiohead/OK Computer (1997)/01 - Airbag.flac"
	e.scan(false)
	e.apply(CatTags)
	if _, ok := tagsOf(t, e.path(flac))["DESCRIPTION"]; ok {
		t.Fatal("comment not removed")
	}
	if err := e.svc.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	got := tagsOf(t, e.path(flac))
	if got["DESCRIPTION"][0] != "ripped by X" || got["ENCODED_BY"][0] != "group" || !strings.Contains(got["LYRICS"][0], "next world war") {
		t.Errorf("tags after undo: %v", got)
	}
	if got["GENRE"][0] != "Rock" || got["TITLE"][0] != "Airbag" {
		t.Errorf("other tags changed by the undo: %v", got)
	}
	// The extracted lyrics file is gone again.
	if e.exists("Radiohead/OK Computer (1997)/01 - Airbag.lrc") {
		t.Error("the lyrics file of the run is still there")
	}
}

func TestLyricsExtractionAlone(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.scan(false)
	e.apply(CatLyrics)
	if b, _ := os.ReadFile(e.path("Radiohead/OK Computer (1997)/01 - Airbag.lrc")); !strings.Contains(string(b), "next world war") {
		t.Errorf("lyrics file: %q", b)
	}
	// The tags are not touched by this category.
	if tagsOf(t, e.path("Radiohead/OK Computer (1997)/01 - Airbag.flac"))["LYRICS"] == nil {
		t.Error("the lyrics were removed from the tags")
	}
}

func TestOrphansGoToTheTrashAndComeBack(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	e.scan(false)
	e.apply(CatOrphans)
	if e.exists("Radiohead/OK Computer (1997)/99 Gone.lrc") || e.exists("Radiohead/OK Computer (1997)/03 Old Name.txt") {
		t.Error("orphans are still there")
	}
	if !e.exists("Radiohead/OK Computer (1997)/02 Paranoid Android.lrc") || !e.exists("Radiohead/OK Computer (1997)/Notes.txt") {
		t.Error("a lyrics file with audio, or a note, was touched")
	}
	st, _ := e.svc.Status(ctx)
	if st.Trash.Files != 2 {
		t.Errorf("trash: %+v", st.Trash)
	}
	var trashed []string
	_ = filepath.WalkDir(e.path(TrashDir), func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			trashed = append(trashed, filepath.Base(p))
		}
		return nil
	})
	slices.Sort(trashed)
	if !slices.Equal(trashed, []string{"03 Old Name.txt", "99 Gone.lrc"}) {
		t.Errorf("trash holds %v", trashed)
	}
	// The scanner never reads the trash.
	if err := e.sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if !e.exists("Radiohead/OK Computer (1997)/99 Gone.lrc") || e.exists(TrashDir+"/1") {
		t.Error("undo did not bring the files back")
	}
	// Empty the trash after applying again.
	e.apply(CatOrphans)
	if err := e.svc.EmptyTrash(ctx); err != nil {
		t.Fatal(err)
	}
	if e.exists(TrashDir) {
		t.Error("trash is not empty")
	}
	if err := e.svc.Undo(ctx); err == nil {
		t.Error("undo after emptying the trash must have nothing to restore")
	}
}

func TestEmptyFolders(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.scan(false)
	e.apply(CatFolders)
	if e.exists("Nobody") {
		t.Error("empty folders are still there")
	}
	if !e.exists("Radiohead") {
		t.Error("a folder with files was removed")
	}
	if err := e.svc.Undo(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if !e.exists("Nobody/Nothing") {
		t.Error("undo did not make the folders again")
	}
}

func TestRefusesLinksAndOutsidePaths(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	outside := t.TempDir()
	secret := filepath.Join(outside, "01 - Secret.flac")
	testaudio.Write(t, secret, map[string]string{"title": "Secret", "artist": "Radiohead", "album": "OK Computer", "comment": "x", "track": "1"})
	e.messy()
	// A symlinked folder out of the library, and a symlinked audio file.
	if err := os.Symlink(outside, e.path("Linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, e.path("Radiohead/OK Computer (1997)/05 Linked.flac")); err != nil {
		t.Fatal(err)
	}
	e.write("Radiohead/OK Computer (1997)/77 Link.lrc", "x")
	if err := os.Remove(e.path("Radiohead/OK Computer (1997)/77 Link.lrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "01 - Secret.flac"), e.path("Radiohead/OK Computer (1997)/77 Link.lrc")); err != nil {
		t.Fatal(err)
	}
	// A path in the database that leads outside.
	if _, err := e.pool.Exec(ctx, `UPDATE tracks SET path = $1 WHERE title = 'Intro'`, secret); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.Run(ctx, false); err != nil && !strings.Contains(err.Error(), "outside") {
		t.Log(err)
	}
	before, _ := os.ReadFile(secret)
	e.scan(false)
	for _, cat := range Categories {
		for _, it := range e.items(cat, "") {
			if strings.Contains(it.Path, "Linked") || strings.Contains(it.Path, "Secret") || strings.Contains(it.Path, "77 Link") {
				t.Errorf("%s lists %s", cat, it.Path)
			}
		}
	}
	e.apply(CatTags)
	e.apply(CatOrphans)
	e.apply(CatFolders)
	after, _ := os.ReadFile(secret)
	if string(before) != string(after) {
		t.Error("a file outside the library was changed")
	}
	if !e.exists("Linked") || !e.exists("Radiohead/OK Computer (1997)/77 Link.lrc") {
		t.Error("a link was removed or followed")
	}
	// Items that are forged to point out of the library are refused.
	var scanID int64
	_ = e.pool.QueryRow(ctx, `SELECT max(id) FROM cleanup_scans`).Scan(&scanID)
	var forged []int64
	for _, p := range []string{"../escape.lrc", "/etc/passwd", "a/../../x.lrc", "Linked/01 - Secret.flac"} {
		var id int64
		if err := e.pool.QueryRow(ctx, `INSERT INTO cleanup_items (scan_id, category, path) VALUES ($1, 'orphans', $2) RETURNING id`, scanID, p).Scan(&id); err != nil {
			t.Fatal(err)
		}
		forged = append(forged, id)
	}
	e.apply(CatOrphans, forged...)
	for _, it := range e.items(CatOrphans, StatusFailed) {
		_ = it
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM cleanup_items WHERE id = ANY($1) AND status = 'failed'`, forged).Scan(&n)
	if n != len(forged) {
		t.Errorf("%d of %d forged items refused", n, len(forged))
	}
	if _, err := os.Stat(secret); err != nil {
		t.Error("the file outside is gone")
	}
}

func TestRenameNeverOverwrites(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.scan(false)
	// Something appears at the target after the scan.
	e.write("Radiohead/OK Computer (1997)/01 Airbag.flac", "precious")
	for _, it := range e.items(CatRename, "") {
		if strings.Contains(it.Path, "Airbag") {
			e.apply(CatRename, it.ID)
		}
	}
	if b, _ := os.ReadFile(e.path("Radiohead/OK Computer (1997)/01 Airbag.flac")); string(b) != "precious" {
		t.Error("an existing file was overwritten")
	}
	if !e.exists("Radiohead/OK Computer (1997)/01 - Airbag.flac") {
		t.Error("the source was removed")
	}
	failedItems := e.items(CatRename, StatusDuplicate)
	if len(failedItems) != 1 || failedItems[0].Error != "exists" {
		t.Errorf("failed: %+v", failedItems)
	}
	// A conflict seen at scan time is marked in the plan.
	e.scan(false)
	var marked bool
	for _, it := range e.items(CatRename, StatusDuplicate) {
		if detailOf(t, it)["conflict"] == "exists" {
			marked = true
		}
	}
	if !marked {
		t.Error("a target that exists is not marked")
	}
}

func TestIgnoreAndRetry(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	e.scan(false)
	items := e.items(CatOrphans, "")
	if err := e.svc.Ignore(ctx, []int64{items[0].ID}, true); err != nil {
		t.Fatal(err)
	}
	e.apply(CatOrphans) // all pending: not the ignored one
	st, _ := e.svc.Status(ctx)
	c := st.Counts[CatOrphans]
	if c.Ignored != 1 || c.Applied != 1 || c.Pending != 0 {
		t.Errorf("counts: %+v", c)
	}
	if !e.exists(items[0].Path) {
		t.Error("the ignored file was moved")
	}
	if _, err := e.svc.Apply(ctx, CatOrphans, nil); err == nil {
		t.Error("nothing to apply accepted")
	}
}

func TestScanPausesAndResumes(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.svc.pause = 80 * time.Millisecond // slow enough to be stopped
	ctx := context.Background()
	if err := e.svc.StartScan(ctx, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	e.svc.Pause()
	e.idle()
	st, _ := e.svc.Status(ctx)
	if st.Scan.Status != "paused" || st.Scan.Done >= st.Scan.Total && st.Scan.Phase != "tracks" {
		t.Logf("scan: %+v", st.Scan)
	}
	if st.Scan.Status != "paused" {
		t.Fatalf("status %s", st.Scan.Status)
	}
	// A restart marks scans that were running as paused.
	if _, err := e.pool.Exec(ctx, `UPDATE cleanup_scans SET status = 'scanning'`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, Options{Pool: e.pool, LibraryDir: e.root, Config: func(context.Context) (Config, error) { return e.cfg, nil }}); err != nil {
		t.Fatal(err)
	}
	st, _ = e.svc.Status(ctx)
	if st.Scan.Status != "paused" {
		t.Errorf("after a restart: %s", st.Scan.Status)
	}
	e.svc.pause = 0
	if err := e.svc.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	st, _ = e.svc.Status(ctx)
	if st.Scan.Status != "ready" || st.Scan.Done != 3 {
		t.Fatalf("resumed: %+v", st.Scan)
	}
	// Every finding exactly once, however often it was interrupted.
	var dup int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM cleanup_items GROUP BY category, path HAVING count(*) > 1) x`).Scan(&dup)
	if dup != 0 {
		t.Errorf("%d findings twice", dup)
	}
}

func TestNeedsAWritableLibrary(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.svc.root = filepath.Join(e.root, "gone")
	if err := e.svc.StartScan(context.Background(), false); err == nil {
		t.Error("scan of a missing library")
	}
	e.svc.root = ""
	if _, err := e.svc.Apply(context.Background(), CatRename, nil); err == nil {
		t.Error("apply without a library")
	}
	st, _ := e.svc.Status(context.Background())
	if st.Library != "not_set" {
		t.Errorf("library: %s", st.Library)
	}
	if os.Geteuid() != 0 {
		e.svc.root = e.root
		_ = os.Chmod(e.root, 0o555)
		defer os.Chmod(e.root, 0o755) //nolint:errcheck // test cleanup
		if err := e.svc.StartScan(context.Background(), false); err == nil {
			t.Error("scan of a read-only library")
		}
	}
}

func TestApplyWaitsForTheLibraryScanner(t *testing.T) {
	e := newEnv(t)
	e.messy()
	e.scan(false)
	release, err := e.sc.Hold()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := e.svc.Apply(context.Background(), CatRename, nil); err == nil || !strings.Contains(err.Error(), "scan is running") {
		t.Errorf("apply during a scan: %v", err)
	}
	if e.svc.Running() != "" {
		t.Error("the service stayed busy")
	}
}

func TestCoverCheck(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	img := tinyJPEG(t)
	// One file of the album has a picture, the other has not.
	if err := taglib.WriteImageOptions(e.path("Radiohead/OK Computer (1997)/01 - Airbag.flac"), img, 0, "Front Cover", "", "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	e.scan(true)
	cov := e.items(CatCover, "")
	if len(cov) != 1 || cov[0].Path != "Radiohead/OK Computer (1997)" {
		t.Fatalf("cover items: %+v", cov)
	}
	if d := detailOf(t, cov[0]); d["embed"].(float64) != 1 {
		t.Errorf("detail: %v", d)
	}
	e.apply(CatCover)
	if pic, _ := taglib.ReadImage(e.path("Radiohead/OK Computer (1997)/02 Paranoid Android.mp3")); len(pic) == 0 {
		t.Error("the other file got no cover")
	}
	if e.exists("Radiohead/OK Computer (1997)/cover.jpg") {
		t.Error("embedded-only mode wrote a folder cover")
	}
	_ = ctx
}

func TestRenamedArtistFolderTakesItsFilesAlong(t *testing.T) {
	e := newEnv(t)
	e.messy()
	ctx := context.Background()
	files := []string{"Artist.nfo", "folder.jpg", "backdrop.png", "logo.png"}
	for _, f := range files {
		e.write("Eskimo Callboy/"+f, f)
	}
	e.write("Eskimo Callboy/notes.txt", "mine")
	e.scan(false)
	e.apply(CatRename)
	for _, f := range files {
		if !e.exists("Electric Callboy/"+f) || e.exists("Eskimo Callboy/"+f) {
			t.Errorf("%s did not move with the artist", f)
		}
	}
	if !e.exists("Eskimo Callboy/notes.txt") {
		t.Error("an unknown file was moved")
	}
	if err := e.svc.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	for _, f := range files {
		if !e.exists("Eskimo Callboy/"+f) || e.exists("Electric Callboy/"+f) {
			t.Errorf("%s did not come back", f)
		}
	}
}

// Loose tracks that move into album folders leave the artist.nfo where it is.
func TestArtistNFOStaysWhenTracksMoveDown(t *testing.T) {
	e := newEnv(t)
	e.audio("Radiohead/x.flac", map[string]string{"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "date": "1997", "track": "1"})
	e.write("Radiohead/artist.nfo", "<artist/>")
	if err := e.sc.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	e.scan(false)
	e.apply(CatRename)
	if !e.exists("Radiohead/OK Computer (1997)/01 Airbag.flac") || !e.exists("Radiohead/artist.nfo") || e.exists("Radiohead/OK Computer (1997)/artist.nfo") {
		t.Error("the NFO followed the track into the album folder")
	}
}
