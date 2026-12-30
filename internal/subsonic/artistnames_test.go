package subsonic

import (
	"context"
	"os"
	"testing"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// A renamed artist is listed once and answers to both names and both ids.
func TestRenamedArtist(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const mbid = "cf075492-d880-4afc-b87b-d6b03e33dacc"
	for name, album := range map[string]string{"Eskimo Callboy": "Bury Me", "Electric Callboy": "Tekkno"} {
		testaudio.Write(t, e.root+"/"+name+"/"+album+"/01.mp3",
			map[string]string{"title": album + " Song", "artist": name, "album": album})
	}
	if err := scanner.New(e.pool, e.root, 2, e.inner.log).Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	id := func(name string) (n int64) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = $1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	old, current := id("Eskimo Callboy"), id("Electric Callboy")
	e.exec(`UPDATE artists SET mbid = $1 WHERE id = ANY($2)`, mbid, []int64{old, current})
	if err := artistnames.Save(ctx, e.pool, mbid, musicbrainz.Artist{Name: "Electric Callboy",
		Aliases: []musicbrainz.Alias{{Name: "Eskimo Callboy", Ended: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := artistnames.Reconcile(ctx, e.pool); err != nil {
		t.Fatal(err)
	}

	var listed []string
	for _, index := range e.ok("getArtists").obj("artists").list("index") {
		for _, a := range index.list("artist") {
			if a.str("id") == ids("ar", current) || a.str("id") == ids("ar", old) {
				listed = append(listed, a.str("name"))
			}
		}
	}
	if join(listed) != "Electric Callboy" {
		t.Errorf("listed: %v", listed)
	}
	for _, q := range []string{"eskimo callboy", "electric"} {
		r := e.ok("search3", "query", q).obj("searchResult3")
		if join(titles(r.list("artist"))) != "Electric Callboy" || len(r.list("album")) != 2 || len(r.list("song")) != 2 {
			t.Errorf("search %q: %v", q, r)
		}
	}
	for _, ref := range []string{ids("ar", old), ids("ar", current)} {
		if a := e.ok("getArtist", "id", ref).obj("artist"); a.str("id") != ids("ar", current) || len(a.list("album")) != 2 {
			t.Errorf("getArtist %s: %v", ref, a)
		}
		if d := e.ok("getMusicDirectory", "id", ref).obj("directory"); len(d.list("child")) != 2 {
			t.Errorf("directory %s: %v", ref, d)
		}
	}
	e.ok("star", "artistId", ids("ar", old), "artistId", ids("ar", current))
	e.ok("setRating", "id", ids("ar", old), "rating", "3")
	starred := e.ok("getStarred2").obj("starred2").list("artist")
	if len(starred) != 1 || starred[0].str("id") != ids("ar", current) || starred[0].num("userRating") != 3 {
		t.Errorf("starred: %v", starred)
	}
	e.ok("unstar", "artistId", ids("ar", old))
	if got := e.ok("getStarred2").obj("starred2").list("artist"); len(got) != 0 {
		t.Errorf("unstarred: %v", got)
	}
	if err := os.WriteFile(e.root+"/Eskimo Callboy/Bury Me/01.lrc", []byte("la la"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Eskimo Callboy", "Electric Callboy"} {
		if got := e.ok("getTopSongs", "artist", name).obj("topSongs").list("song"); len(got) != 2 {
			t.Errorf("top songs of %s: %v", name, got)
		}
		if got := e.ok("getLyrics", "artist", name, "title", "Bury Me Song").obj("lyrics"); got.str("value") == "" {
			t.Errorf("lyrics by %s: %v", name, got)
		}
	}
}
