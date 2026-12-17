package acquisition

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// A renamed artist: the folder carries the present name, the tags the credited one.
func TestImportFolderUsesCurrentArtistName(t *testing.T) {
	rel := mbRelease("11111111-1111-4111-8111-111111111111", "", okcTracks)
	rel.ArtistCredit = []musicbrainz.Credit{{Name: "Eskimo Callboy", Artist: musicbrainz.Artist{ID: radiohead, Name: "Electric Callboy", SortName: "Callboy, Electric"}}}
	e := newImportEnv(t, rel)
	ctx := context.Background()
	dir := e.rip(t, "Eskimo Callboy - OK Computer [FLAC]", okcFiles)
	id := e.completed(t, "torrent", dir)
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	p := filepath.Join(e.lib, "Electric Callboy", "OK Computer (1997)", "02 Paranoid Android.flac")
	got := tags(t, p)
	if got["ALBUMARTIST"][0] != "Eskimo Callboy" || got["ARTIST"][0] != "Eskimo Callboy" {
		t.Errorf("tags must keep the credited name: %v", got)
	}
	if _, err := os.Stat(filepath.Join(e.lib, "Eskimo Callboy")); err == nil {
		t.Error("a folder of the old name was made")
	}
}

func TestArtistName(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO catalog_artists (mbid, name) VALUES ($1::uuid, 'Electric Callboy')`, radiohead); err != nil {
		t.Fatal(err)
	}
	if n, ok := e.svc.ArtistName(ctx, radiohead, false); !ok || n != "Electric Callboy" {
		t.Errorf("cached name: %q %v", n, ok)
	}
	if _, ok := e.svc.ArtistName(ctx, "not-an-id", false); ok {
		t.Error("bad id accepted")
	}
	if _, ok := e.svc.ArtistName(ctx, "22222222-2222-4222-8222-222222222222", true); ok && !e.svc.online {
		t.Error("unknown artist found offline")
	}
}

// Lyrics in the tags go to a .lrc file before the tag is removed.
func TestImportExtractsEmbeddedLyrics(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "Radiohead - OK Computer [FLAC]")
	for file, title := range okcFiles {
		testaudio.Write(t, filepath.Join(dir, file), map[string]string{"title": title, "artist": "radiohead", "lyrics": "[00:01.00]embedded words"})
	}
	// One file brings a .lrc of its own: it wins.
	if err := os.WriteFile(filepath.Join(dir, "02 paranoid android.lrc"), []byte("[00:02.00]from the download\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(album, n)); return string(b) }
	if got := read("01 Airbag.lrc"); got != "[00:01.00]embedded words\n" {
		t.Errorf("extracted lyrics: %q", got)
	}
	if got := read("02 Paranoid Android.lrc"); got != "[00:02.00]from the download\n" {
		t.Errorf("the download's file: %q", got)
	}
	for _, n := range []string{"01 Airbag.flac", "02 Paranoid Android.flac"} {
		if v := tags(t, filepath.Join(album, n))["LYRICS"]; len(v) != 0 {
			t.Errorf("%s: lyrics %v left in the tags", n, v)
		}
	}
}

func TestImportSettingsLists(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	cfg, err := e.svc.ImportSettings(ctx)
	if err != nil || !slices.Contains(cfg.TagRemove, "COMMENT*") || !cfg.TagRemoveUnknown || !cfg.Replacements.Windows || len(cfg.Replacements.Table) != 9 {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	fresh, _ := newImportEnvSettings(t)
	if fresh.Cover != importer.CoverEmbedded {
		t.Errorf("default cover = %q", fresh.Cover)
	}
	list := []string{" foo* ", "FOO*", "Bar", ""}
	off := false
	repl := importer.Replacements{Windows: false, Table: []importer.Replacement{{From: "/", To: "-"}}}
	info, err := e.svc.SetImportSettings(ctx, ImportInput{TagRemove: &list, TagRemoveUnknown: &off, Replacements: &repl})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.TagRemove, []string{"foo*", "Bar"}) || info.TagRemoveUnknown || info.Replacements.Windows || info.Replacements.Table[0].To != "-" {
		t.Errorf("stored: %+v", info.ImportSettings)
	}
	p := info.TagPolicy()
	if p.Keeps("FOO1") || !p.Keeps("COMMENT") || !p.Keeps("whatever") || !p.Keeps("MUSICBRAINZ_TRACKID") {
		t.Error("policy of the settings")
	}
	// Refused: protected tags, a lone star, bad replacements. Nothing changes.
	for _, in := range []ImportInput{
		{TagRemove: &[]string{"ISRC"}}, {TagRemove: &[]string{"*"}}, {TagRemove: &[]string{"A*B"}},
		{Replacements: &importer.Replacements{Table: []importer.Replacement{{From: "*", To: "a/b"}}}},
		{Replacements: &importer.Replacements{Table: []importer.Replacement{{From: "ab", To: "x"}}}},
	} {
		if _, err := e.svc.SetImportSettings(ctx, in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	if again, _ := e.svc.ImportSettings(ctx); !slices.Equal(again.TagRemove, []string{"foo*", "Bar"}) {
		t.Errorf("a refused change altered the list: %v", again.TagRemove)
	}
	// The preview follows the table.
	pv := PreviewTemplate(DefaultTemplate(), &repl)
	if !pv.OK || pv.Special == "" {
		t.Errorf("preview: %+v", pv)
	}
	// Reset to the defaults.
	def := importer.DefaultRemove()
	on := true
	dr := importer.DefaultReplacements()
	info, _ = e.svc.SetImportSettings(ctx, ImportInput{TagRemove: &def, TagRemoveUnknown: &on, Replacements: &dr})
	if !slices.Equal(info.TagRemove, def) || !info.Replacements.Windows {
		t.Errorf("reset: %+v", info.ImportSettings)
	}
}

func DefaultTemplate() string { return importer.DefaultTemplate }

func newImportEnvSettings(t *testing.T) (ImportSettings, error) {
	t.Helper()
	d := newDLEnv(t)
	cfg, err := d.svc.ImportSettings(context.Background())
	return cfg, err
}
