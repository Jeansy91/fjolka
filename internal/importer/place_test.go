package importer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/testaudio"
)

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	testaudio.Write(t, filepath.Join(root, "CD1", "01 - Airbag.flac"), map[string]string{"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "track": "1"})
	testaudio.Write(t, filepath.Join(root, "CD1", "10 - Lucky.flac"), map[string]string{"title": "Lucky"})
	testaudio.Write(t, filepath.Join(root, "CD1", "2 - Paranoid Android.mp3"), nil)
	testaudio.Write(t, filepath.Join(root, "CD2", "1-03 - Karma Police.flac"), map[string]string{"title": "Karma Police"})
	testaudio.Write(t, filepath.Join(root, "Sample", "sample.flac"), nil)
	testaudio.Write(t, filepath.Join(root, ".hidden.flac"), nil)
	write(t, filepath.Join(root, "release.nfo"))
	write(t, filepath.Join(root, "rip.log"))
	write(t, filepath.Join(root, "Cover.jpg"))
	write(t, filepath.Join(root, "CD1", "folder.jpg"))
	write(t, filepath.Join(root, "random.jpg"))
	write(t, filepath.Join(root, "broken.flac"))

	src, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range src.Files {
		names = append(names, f.Rel)
	}
	want := []string{"CD1/01 - Airbag.flac", "CD1/2 - Paranoid Android.mp3", "CD1/10 - Lucky.flac", "CD2/1-03 - Karma Police.flac"}
	if !slices.Equal(names, want) {
		t.Errorf("files: %v", names)
	}
	if !slices.Equal(src.Unreadable, []string{"broken.flac"}) {
		t.Errorf("unreadable: %v", src.Unreadable)
	}
	if src.Ignored != 4 { // nfo, log, random.jpg and the second cover
		t.Errorf("ignored: %d", src.Ignored)
	}
	if filepath.Base(src.Cover) != "Cover.jpg" || filepath.Dir(src.Cover) != root {
		t.Errorf("cover: %s", src.Cover)
	}
	air, par, last := src.Files[0], src.Files[1], src.Files[3]
	if air.Title != "Airbag" || air.Track != 1 || air.Disc != 1 || air.DurationMS < 900 || air.DurationMS > 1100 {
		t.Errorf("tagged file: %+v", air)
	}
	if par.Track != 2 || par.Disc != 1 || par.NameTitle() != "Paranoid Android" {
		t.Errorf("file known by name only: %+v %q", par, par.NameTitle())
	}
	if last.Disc != 1 || last.Track != 3 { // "1-03": disc 1 track 3, even though the folder says CD2? name wins for the track, folder for the disc only when unset
		t.Errorf("disc-track name: disc %d track %d", last.Disc, last.Track)
	}

	// One file instead of a folder.
	one, err := Scan(filepath.Join(root, "CD1", "10 - Lucky.flac"))
	if err != nil || len(one.Files) != 1 {
		t.Fatalf("single file: %+v %v", one, err)
	}
	if _, err := Scan(filepath.Join(root, "missing")); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func tagged(t *testing.T, path string) map[string][]string {
	t.Helper()
	tags, err := taglib.ReadTags(path)
	if err != nil {
		t.Fatal(err)
	}
	return tags
}

func TestPlaceCopyTagsAndKeepsSource(t *testing.T) {
	src, lib := t.TempDir(), t.TempDir()
	for _, ext := range []string{"flac", "mp3", "m4a", "opus"} {
		in := filepath.Join(src, "a."+ext)
		testaudio.Write(t, in, map[string]string{"title": "Old", "genre": "Rock", "musicbrainz_artistid": "wrong"})
		rel := release("rel-1", "OK Computer", "", album12[:2])
		rel.ReleaseGroup.ID = "b1392450-e666-3926-a536-22c65f834433"
		tr := Tracks(rel)[1]
		f, err := Scan(in)
		if err != nil || len(f.Files) != 1 {
			t.Fatal(err)
		}
		tags := BuildTags(f.Files[0].Tags, rel, tr, DefaultTagPolicy()).Result
		dst := filepath.Join(lib, "Radiohead", "OK Computer", "02 - Paranoid Android."+ext)
		if _, err := Place(7, []Item{{Src: in, Dst: dst, Tags: tags}}); err != nil {
			t.Fatalf("%s: %v", ext, err)
		}
		got := tagged(t, dst)
		check := func(key string, want ...string) {
			if !slices.Equal(got[key], want) {
				t.Errorf("%s %s = %v, want %v", ext, key, got[key], want)
			}
		}
		check("TITLE", "Paranoid Android")
		check("ARTIST", "Radiohead")
		check("ALBUMARTIST", "Radiohead")
		check("ALBUM", "OK Computer")
		check("TRACKNUMBER", "2")
		check("TRACKTOTAL", "2")
		check("DISCNUMBER", "1")
		check("DISCTOTAL", "1")
		check("DATE", "1997-05-21")
		check("ORIGINALDATE", "1997-05-21")
		check("MUSICBRAINZ_ALBUMID", "rel-1")
		check("MUSICBRAINZ_RELEASEGROUPID", "b1392450-e666-3926-a536-22c65f834433")
		check("MUSICBRAINZ_ARTISTID", "a74b1b7f-71a5-4011-9441-d0b5e4122711")
		check("MUSICBRAINZ_ALBUMARTISTID", "a74b1b7f-71a5-4011-9441-d0b5e4122711")
		check("MUSICBRAINZ_RELEASETRACKID", "rel-1-t1-2")
		check("MUSICBRAINZ_TRACKID", "rec-1-2")
		check("GENRE", "Rock") // what MusicBrainz doesn't say is kept
		// The source is untouched: tags and all.
		if old := tagged(t, in); !slices.Equal(old["TITLE"], []string{"Old"}) || !slices.Equal(old["GENRE"], []string{"Rock"}) {
			t.Errorf("%s: source changed: %v", ext, old)
		}
		// The audio is the same length.
		pa, _ := taglib.ReadProperties(in)
		pb, _ := taglib.ReadProperties(dst)
		if pa.Length != pb.Length || pa.SampleRate != pb.SampleRate {
			t.Errorf("%s: audio changed: %v vs %v", ext, pa, pb)
		}
	}
	// No temporary names are left behind.
	left, _ := filepath.Glob(filepath.Join(lib, "Radiohead", "OK Computer", ".fjolka-*"))
	if len(left) != 0 {
		t.Errorf("leftovers: %v", left)
	}
}

func TestPlaceNeverOverwritesAndIsSafeOnErrors(t *testing.T) {
	src, lib := t.TempDir(), t.TempDir()
	a, b := filepath.Join(src, "a.flac"), filepath.Join(src, "b.flac")
	testaudio.Write(t, a, nil)
	testaudio.Write(t, b, nil)
	dir := filepath.Join(lib, "Artist", "Album")
	d1, d2 := filepath.Join(dir, "01 - A.flac"), filepath.Join(dir, "02 - B.flac")

	// A file in the way: an error, and nothing is written.
	write(t, d2)
	_, err := Place(1, []Item{{Src: a, Dst: d1}, {Src: b, Dst: d2}})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing file: %v", err)
	}
	if _, err := os.Stat(d1); err == nil {
		t.Error("first file written although the second one is in the way")
	}
	if got, _ := os.ReadFile(d2); string(got) != "x" {
		t.Error("existing file was overwritten")
	}
	_ = os.Remove(d2)

	// The second source is missing: the first is not left behind, neither as final nor as temporary file.
	_, err = Place(2, []Item{{Src: a, Dst: d1}, {Src: filepath.Join(src, "missing.flac"), Dst: d2}})
	if err == nil {
		t.Fatal("missing source accepted")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("left in the folder: %v", entries)
	}

	// A broken file cannot be tagged: an error again, nothing left.
	broken := filepath.Join(src, "broken.flac")
	write(t, broken)
	_, err = Place(3, []Item{{Src: a, Dst: d1, Tags: map[string][]string{"TITLE": {"x"}}}, {Src: broken, Dst: d2, Tags: map[string][]string{"TITLE": {"x"}}}})
	if err == nil || !strings.Contains(err.Error(), "tag") {
		t.Fatalf("broken file: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left in the folder: %v", entries)
	}

	// A repeated run with replace set takes over files of the interrupted one, and removes its temporary files.
	write(t, d1)
	write(t, TempName(d2, 4))
	if _, err := Place(4, []Item{{Src: a, Dst: d1, Replace: true}, {Src: b, Dst: d2, Replace: true}}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(d1); st.Size() < 100 {
		t.Error("file was not replaced")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".fjolka-*")); len(left) != 0 {
		t.Errorf("leftovers: %v", left)
	}
}

func TestPlaceHardlink(t *testing.T) {
	src, lib := t.TempDir(), t.TempDir()
	in := filepath.Join(src, "a.flac")
	testaudio.Write(t, in, nil)
	dst := filepath.Join(lib, "x", "01.flac")
	linked, err := Place(1, []Item{{Src: in, Dst: dst, Link: true}})
	if err != nil || linked != 1 {
		t.Fatalf("link: %d %v", linked, err)
	}
	a, _ := os.Stat(in)
	b, _ := os.Stat(dst)
	if !os.SameFile(a, b) {
		t.Error("not the same file")
	}
	// A link to a missing source falls back to copying, which then fails with a clear error.
	if _, err := Place(2, []Item{{Src: filepath.Join(src, "nope.flac"), Dst: filepath.Join(lib, "x", "02.flac"), Link: true}}); err == nil {
		t.Error("missing source accepted")
	}
}

func TestSameTags(t *testing.T) {
	rel := release("rel-1", "OK Computer", "", album12[:2])
	tr := Tracks(rel)[0]
	want := BuildTags(map[string][]string{"GENRE": {"Rock"}}, rel, tr, DefaultTagPolicy())
	if !SameTags(want.Result, want) {
		t.Error("equal tags differ")
	}
	other := BuildTags(nil, rel, Tracks(rel)[1], DefaultTagPolicy())
	if SameTags(other.Result, want) {
		t.Error("different tags are the same")
	}
}

func TestRemoveSource(t *testing.T) {
	root := t.TempDir()
	dl := filepath.Join(root, "Release")
	a, b := filepath.Join(dl, "CD1", "01.flac"), filepath.Join(dl, "CD1", "02.flac")
	write(t, a)
	write(t, b)
	write(t, filepath.Join(dl, "x.nfo"))
	other := filepath.Join(root, "Other", "01.flac")
	write(t, other)
	RemoveSource(dl, []string{a}, false)
	if _, err := os.Stat(filepath.Join(dl, "CD1")); err != nil {
		t.Error("folder removed although a file is left")
	}
	RemoveSource(dl, []string{b}, false)
	if _, err := os.Stat(filepath.Join(dl, "CD1")); err == nil {
		t.Error("empty disc folder stays")
	}
	// Other files in the download folder keep it alive; nothing else is deleted.
	if _, err := os.Stat(filepath.Join(dl, "x.nfo")); err != nil {
		t.Error("a file that was not imported was deleted")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a neighbour download was touched")
	}
}

func TestRemoveSourceKeepsTop(t *testing.T) {
	// The torrent has no folder of its own: the files lie directly in the folder all downloads share.
	root := t.TempDir()
	a, keep := filepath.Join(root, "01.flac"), filepath.Join(root, "other", "02.flac")
	write(t, a)
	write(t, keep)
	RemoveSource(root, []string{a}, true)
	if _, err := os.Stat(root); err != nil {
		t.Error("shared folder removed")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("other files removed")
	}
	if _, err := os.Stat(a); err == nil {
		t.Error("imported file stays")
	}
	// An own folder goes when it is empty afterwards, but never anything above it.
	own := filepath.Join(root, "own", "01.flac")
	write(t, own)
	RemoveSource(filepath.Join(root, "own"), []string{own}, false)
	if _, err := os.Stat(filepath.Join(root, "own")); err == nil {
		t.Error("empty own folder stays")
	}
	if _, err := os.Stat(root); err != nil {
		t.Error("parent removed")
	}
	// Files outside top are not deleted.
	out := filepath.Join(root, "other", "02.flac")
	RemoveSource(filepath.Join(root, "own"), []string{out}, false)
	if _, err := os.Stat(out); err != nil {
		t.Error("file outside the folder deleted")
	}
}

func TestPlaceDoesNotOverwriteLateFile(t *testing.T) {
	src, lib := t.TempDir(), t.TempDir()
	a := filepath.Join(src, "a.flac")
	testaudio.Write(t, a, nil)
	dst := filepath.Join(lib, "A", "01.flac")
	tmp := TempName(dst, 1)
	write(t, tmp)
	// The destination appears after the checks: the move must not replace it.
	write(t, dst)
	if err := moveInto(tmp, dst, false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("late file: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "x" {
		t.Error("existing file replaced")
	}
	// Without Replace an existing file is refused, and a link in the way is not replaced even with it.
	if _, err := Place(1, []Item{{Src: a, Dst: dst}}); !errors.Is(err, os.ErrExist) {
		t.Errorf("existing file: %v", err)
	}
	link := filepath.Join(lib, "A", "02.flac")
	if err := os.Symlink(dst, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Place(2, []Item{{Src: a, Dst: link, Replace: true}}); !errors.Is(err, os.ErrExist) {
		t.Errorf("link in the way: %v", err)
	}
	// Replace works for a regular file.
	if _, err := Place(3, []Item{{Src: a, Dst: dst, Replace: true}}); err != nil {
		t.Errorf("replace: %v", err)
	}
}

func TestSpecialFilesAreIgnored(t *testing.T) {
	root := t.TempDir()
	testaudio.Write(t, filepath.Join(root, "01 - A.flac"), map[string]string{"title": "A"})
	testaudio.Write(t, filepath.Join(root, "02 - B.flac"), map[string]string{"title": "B"})
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("not lyrics"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A linked .lrc and a linked cover are not taken over.
	if err := os.Symlink(secret, filepath.Join(root, "01 - A.lrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "cover.jpg")); err != nil {
		t.Fatal(err)
	}
	// A pipe with an audio name neither hangs nor is read.
	if err := syscall.Mkfifo(filepath.Join(root, "03 - C.flac"), 0o644); err != nil {
		t.Skip("no fifos here:", err)
	}
	// A real .lrc that is too large, one that is no UTF-8 and a good one.
	big := make([]byte, MaxLyricsBytes+1)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(root, "02 - B.lrc"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan Source, 1)
	go func() {
		src, _ := Scan(root)
		done <- src
	}()
	var src Source
	select {
	case src = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("scan hangs on a pipe")
	}
	if len(src.Files) != 2 || len(src.Unreadable) != 0 {
		t.Fatalf("files %d, unreadable %v", len(src.Files), src.Unreadable)
	}
	for _, f := range src.Files {
		if f.Lyrics != "" {
			t.Errorf("%s: lyrics %q taken over", f.Rel, f.Lyrics)
		}
	}
	if src.Cover != "" {
		t.Errorf("linked cover taken: %s", src.Cover)
	}
	if src.Ignored < 3 {
		t.Errorf("ignored %d", src.Ignored)
	}
	// Scanning the pipe itself or a link to a file is no import either.
	if s, err := Scan(filepath.Join(root, "03 - C.flac")); err != nil || len(s.Files) != 0 {
		t.Errorf("pipe as root: %v %v", s.Files, err)
	}
	// A good .lrc is found, a bad encoding is not.
	_ = os.Remove(filepath.Join(root, "01 - A.lrc"))
	if err := os.WriteFile(filepath.Join(root, "01 - A.lrc"), []byte("[00:01.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, _ = Scan(root)
	if src.Files[0].Lyrics == "" {
		t.Error("good lyrics file not found")
	}
	if err := os.WriteFile(filepath.Join(root, "01 - A.lrc"), []byte{0xff, 0xfe, 'x'}, 0o644); err != nil {
		t.Fatal(err)
	}
	src, _ = Scan(root)
	if src.Files[0].Lyrics != "" {
		t.Error("lyrics that are no UTF-8 taken over")
	}
	// CopyLyrics refuses a link and a big file as well.
	lib := t.TempDir()
	if err := CopyLyrics(secret, filepath.Join(lib, "x.flac"), 1); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.lrc")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if err := CopyLyrics(link, filepath.Join(lib, "y.flac"), 1); err == nil {
		t.Error("linked lyrics copied")
	}
	if err := CopyLyrics(filepath.Join(root, "02 - B.lrc"), filepath.Join(lib, "z.flac"), 1); err == nil {
		t.Error("oversized lyrics copied")
	}
	if _, err := os.Stat(filepath.Join(lib, "y.lrc")); err == nil {
		t.Error("lyrics file written")
	}
	// A pipe is no source for a copy.
	if err := copyFile(filepath.Join(root, "03 - C.flac"), filepath.Join(lib, "c.flac")); err == nil {
		t.Error("pipe copied")
	}
}

func TestCheckWritable(t *testing.T) {
	dir := t.TempDir()
	if err := CheckWritable(dir); err != nil {
		t.Errorf("writable: %v", err)
	}
	if err := CheckWritable(filepath.Join(dir, "missing")); !errors.Is(err, ErrNoLibrary) {
		t.Errorf("missing: %v", err)
	}
	if os.Geteuid() != 0 { // root writes anywhere
		if err := os.Chmod(dir, 0o555); err == nil {
			defer os.Chmod(dir, 0o755) //nolint:errcheck
			if err := CheckWritable(dir); !errors.Is(err, ErrNotWritable) {
				t.Errorf("read-only: %v", err)
			}
		}
	}
}

func TestPlaceWithStopsBeforeTheFirstName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.flac")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "album", "01.flac")
	stop := errors.New("not recorded")
	_, err := PlaceWith(1, []Item{{Src: src, Dst: dst}}, func(temps []string) error {
		if b, err := os.ReadFile(temps[0]); err != nil || string(b) != "new" {
			t.Errorf("temporary file: %q %v", b, err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err: %v", err)
	}
	if left, err := os.ReadDir(filepath.Dir(dst)); err != nil || len(left) != 0 {
		t.Errorf("left: %v %v", left, err)
	}
}

// A file that changed or appeared while the copies were written is not replaced.
func TestPlaceAsksAgainBeforeReplacing(t *testing.T) {
	for _, existed := range []bool{true, false} {
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "src.flac"), filepath.Join(dir, "01.flac")
		if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		if existed {
			if err := os.WriteFile(dst, []byte("ours"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		own := func(fi os.FileInfo) bool { return fi.Size() == int64(len("ours")) }
		_, err := PlaceWith(1, []Item{{Src: src, Dst: dst, Replace: true, Own: own}}, func([]string) error {
			return os.WriteFile(dst, []byte("somebody else's"), 0o644)
		})
		if b, rerr := os.ReadFile(dst); !errors.Is(err, os.ErrExist) || rerr != nil || string(b) != "somebody else's" {
			t.Errorf("existed %v: %v, %q %v", existed, err, b, rerr)
		}
	}
}
