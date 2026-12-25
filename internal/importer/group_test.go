package importer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/testaudio"
)

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func track(t *testing.T, root, rel, artist, album string) {
	t.Helper()
	testaudio.Write(t, filepath.Join(root, rel), map[string]string{"artist": artist, "album": album, "title": filepath.Base(rel)})
}

func groupList(root string, groups []Group) []string {
	var out []string
	for _, g := range groups {
		var names []string
		for _, f := range g.Files {
			r, _ := filepath.Rel(root, f)
			names = append(names, filepath.ToSlash(r))
		}
		dir, _ := filepath.Rel(root, g.Dir)
		s := filepath.ToSlash(dir) + ": " + strings.Join(names, ", ")
		if g.Busy {
			s += " (busy)"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestFindGroups(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "library")
	outside := t.TempDir()
	// Disc folders, with a title too, merge into their parent; the tags of the discs differ.
	track(t, root, "Band/Double/CD1/01.flac", "Band", "Double (Disc 1)")
	track(t, root, "Band/Double/Disc 2 - The Rest/01.flac", "Band", "Double (Disc 2)")
	// Loose files: by artist and album, without album each for itself.
	track(t, root, "a1.flac", "A", "One")
	track(t, root, "a2.flac", "A", "One")
	track(t, root, "solo.flac", "A", "")
	// Two albums in one folder.
	track(t, root, "two/1.flac", "B", "First")
	track(t, root, "two/2.flac", "B", "Second")
	// A mix.
	for i, n := range []string{"1", "2", "3", "4", "5"} {
		track(t, root, "mix/"+n+".flac", "Artist "+n, "Album "+string(rune('a'+i)))
	}
	// Unfinished.
	track(t, root, "loading/1.flac", "C", "Part")
	put(t, filepath.Join(root, "loading", "2.flac.!qB"), "x")
	// Left alone.
	track(t, root, ".fjolka-trash/1/old.flac", "D", "Trash")
	track(t, root, ".hidden/1.flac", "D", "Hidden")
	track(t, root, "incomplete/1.flac", "D", "Incomplete")
	track(t, root, "_UNPACK_job/1.flac", "D", "Unpack")
	track(t, root, "Band/Double/Sample/1.flac", "D", "Sample")
	track(t, root, "library/x/1.flac", "D", "Library")
	track(t, outside, "1.flac", "D", "Outside")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "1.flac"), filepath.Join(root, "two", "link.flac")); err != nil {
		t.Fatal(err)
	}

	groups, err := FindGroups(context.Background(), root, GroupOptions{Skip: []string{lib}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		".: a1.flac, a2.flac",
		".: solo.flac",
		"Band/Double: Band/Double/CD1/01.flac, Band/Double/Disc 2 - The Rest/01.flac",
		"loading: loading/1.flac (busy)",
		"mix: mix/1.flac, mix/2.flac, mix/3.flac, mix/4.flac, mix/5.flac",
		"two: two/1.flac",
		"two: two/2.flac",
	}
	if got := groupList(root, groups); !slices.Equal(got, want) {
		t.Errorf("groups:\n%s", strings.Join(got, "\n"))
	}
	// Changed just now: busy.
	groups, err = FindGroups(context.Background(), root, GroupOptions{Skip: []string{lib}, Now: time.Now(), Quiet: 10 * time.Minute})
	if err != nil || len(groups) != len(want) || slices.ContainsFunc(groups, func(g Group) bool { return !g.Busy }) {
		t.Errorf("new files are busy: %v %v", groupList(root, groups), err)
	}
	// A root that is the library, or lies inside it, is left out.
	for _, r := range []string{lib, filepath.Join(lib, "x")} {
		if groups, err := FindGroups(context.Background(), r, GroupOptions{Skip: []string{lib}}); err != nil || len(groups) != 0 {
			t.Errorf("%s: %v %v", r, groups, err)
		}
	}
}

func TestUnfinishedInRootAndBadNames(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"a.flac", "b.flac", "c.flac", "d.flac"} {
		track(t, root, f, "A", "")
	}
	put(t, filepath.Join(root, "a.flac.part"), "x")
	put(t, filepath.Join(root, "B.!qB"), "x")
	put(t, filepath.Join(root, "c.mp3.aria2"), "x")
	put(t, filepath.Join(root, "film.mkv.part"), "x")
	put(t, filepath.Join(root, "latin", "caf\xe9.flac"), "x")
	put(t, filepath.Join(root, "latin", "fine.flac"), "x")
	var bad []string
	groups, err := FindGroups(context.Background(), root, GroupOptions{BadName: func(dir string) { bad = append(bad, dir) }})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".: a.flac (busy)", ".: b.flac (busy)", ".: c.flac (busy)", ".: d.flac"}
	if got := groupList(root, groups); !slices.Equal(got, want) {
		t.Errorf("groups:\n%s", strings.Join(got, "\n"))
	}
	if !slices.Equal(bad, []string{filepath.Join(root, "latin")}) {
		t.Errorf("bad names: %q", bad)
	}
}

func TestSideFiles(t *testing.T) {
	root := t.TempDir()
	track(t, root, "album/01.flac", "A", "One")
	for _, f := range []string{"01.lrc", "cover.jpg", "rip.log", "Scans/back.png", "film/film.mkv", "film/film.nfo", "movie.mkv", "movie.nfo", "movie-poster.jpg", "setup.exe", ".hidden.txt"} {
		put(t, filepath.Join(root, "album", f), "x")
	}
	g := Group{Root: root, Dir: filepath.Join(root, "album"), Files: []string{filepath.Join(root, "album", "01.flac")}}
	rel := func(files []string) string {
		var out []string
		for _, f := range files {
			r, _ := filepath.Rel(g.Dir, f)
			out = append(out, filepath.ToSlash(r))
		}
		return strings.Join(out, ",")
	}
	if got := rel(SideFiles(g, SideOptions{})); got != "01.lrc,Scans/back.png,cover.jpg,rip.log" {
		t.Errorf("side files: %s", got)
	}
	if got := rel(SideFiles(g, SideOptions{Shared: true})); got != "01.lrc" {
		t.Errorf("shared folder: %s", got)
	}
	// Other music below the folder: only the lyrics.
	put(t, filepath.Join(root, "album", "other", "x.ape"), "x")
	if got := rel(SideFiles(g, SideOptions{})); got != "01.lrc" {
		t.Errorf("with other music: %s", got)
	}
	if err := os.RemoveAll(filepath.Join(root, "album", "other")); err != nil {
		t.Fatal(err)
	}
	src, err := ScanFiles(g.Dir, g.Files)
	if err != nil || len(src.Files) != 1 || src.Cover != filepath.Join(g.Dir, "cover.jpg") {
		t.Errorf("scan files: %+v %v", src, err)
	}
	track(t, root, "album/02.flac", "A", "Two")
	if src, err := ScanFiles(g.Dir, g.Files); err != nil || src.Cover != "" || len(src.Files) != 1 {
		t.Errorf("a shared folder has no cover: %+v %v", src, err)
	}
}

func TestParseFolderName(t *testing.T) {
	for _, c := range []struct {
		name, parent, artist, album string
		year                        int
	}{
		{"Radiohead - OK Computer (1997) [FLAC]", "", "Radiohead", "OK Computer", 1997},
		{"Radiohead-OK_Computer-1997-GRP", "", "Radiohead", "OK Computer", 1997},
		{"Radiohead - 1997 - OK Computer", "", "Radiohead", "OK Computer", 1997},
		{"OK Computer (1997)", "Radiohead", "Radiohead", "OK Computer", 1997},
		{"AURORA-Cure For Me (Acoustic)-16BIT-44-KHZ-WEB-FLAC-2021-WALKMAN", "music", "AURORA", "Cure For Me (Acoustic)", 2021},
		{"BlasterJaxx-XX Files EP-16BIT-44-KHZ-WEB-FLAC-2017-WALKMAN", "music", "BlasterJaxx", "XX Files EP", 2017},
		{"Bibi Blocksberg-Folge 61 Der Flaschengeist-16BIT-44-KHZ-WEB-FLAC-2018-WALKMAN", "", "Bibi Blocksberg", "Folge 61 Der Flaschengeist", 2018},
		{"die aerzte-Devil (Debil Re Release)-DE-16BIT-WEB-FLAC-1983-JAMBALLA", "", "die aerzte", "Devil (Debil Re Release)", 1983},
		{"AURORA-Cure For Me (Vintage Culture Remix)-16BIT-44-KHZ-WEB-FLAC-2021-WALKMAN", "music", "AURORA", "Cure For Me (Vintage Culture Remix)", 2021},
		{"Lady Gaga - Paparazzi (The Remixes) (2009)(CDM)[FLAC][MP3]", "", "Lady Gaga", "Paparazzi (The Remixes)", 2009},
		{"Dire Straits-Communique-CD-FLAC-1979-BUDDHA-FTP", "music", "Dire Straits", "Communique", 1979},
		// Ordinary names with hyphens stay whole.
		{"Songs of the Semi-Automatic Age-Part Two", "Band", "Band", "Songs of the Semi-Automatic Age-Part Two", 0},
		{"Spider-Man Into the Spider-Verse", "Various", "Various", "Spider-Man Into the Spider-Verse", 0},
		{"Live-in-Paris 2003 recordings", "Band", "Band", "Live-in-Paris 2003 recordings", 2003},
	} {
		artist, album, year := ParseFolderName(c.name, c.parent)
		if artist != c.artist || album != c.album || year != c.year {
			t.Errorf("%s: %q %q %d", c.name, artist, album, year)
		}
	}
}

func TestFolderNamesAboveFormatFolders(t *testing.T) {
	for _, c := range []struct{ dir, artist, album string }{
		{"Lady Gaga - Paparazzi (The Remixes) (2009)(CDM)[FLAC][MP3]/FLAC", "Lady Gaga", "Paparazzi (The Remixes)"},
		{"Lady Gaga - Paparazzi (The Remixes) (2009)(CDM)[FLAC][MP3]/MP3", "Lady Gaga", "Paparazzi (The Remixes)"},
		{"Radiohead/Kid A/FLAC 24bit-96kHz", "Radiohead", "Kid A"},
		{"Radiohead/Kid A/[320]/CD1", "Radiohead", "Kid A"},
		{"Radiohead - Kid A/WEB", "Radiohead", "Kid A"},
		// Albums that only look alike.
		{"Adele/25", "Adele", "25"},
		{"Prince/1999", "Prince", "1999"},
		{"Band/Web of Lies", "Band", "Web of Lies"},
		// Nothing above to go to.
		{"FLAC", "", "FLAC"},
	} {
		g := Group{Root: "/dl", Dir: "/dl/" + c.dir}
		if artist, album, _ := g.FolderNames(); artist != c.artist || album != c.album {
			t.Errorf("%s: %q %q", c.dir, artist, album)
		}
	}
}
