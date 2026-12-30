package playlistimport

import (
	"context"
	"testing"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// A source may name a renamed artist by either name.
func TestMatchByEitherNameOfAnArtist(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const mbid = "cf075492-d880-4afc-b87b-d6b03e33dacc"
	old := e.song("Eskimo Callboy", "MC Thunder", "The Scene", 180000, "", "")
	current := e.song("Electric Callboy", "Pump It", "Tekkno", 190000, "", "")
	if _, err := e.pool.Exec(ctx, `UPDATE artists SET mbid = $1`, mbid); err != nil {
		t.Fatal(err)
	}
	if err := artistnames.Save(ctx, e.pool, mbid, musicbrainz.Artist{Name: "Electric Callboy",
		Aliases: []musicbrainz.Alias{{Name: "Eskimo Callboy", Ended: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := artistnames.Reconcile(ctx, e.pool); err != nil {
		t.Fatal(err)
	}
	src := func(title, artist string) SourceTrack { return SourceTrack{Title: title, Artists: []string{artist}} }
	got, err := e.svc.matchLocal(ctx, []SourceTrack{
		src("MC Thunder", "Electric Callboy"), src("Pump It", "Eskimo Callboy"), src("MC Thunder", "Eskimo Callboy"),
	}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != old || got[1] != current || got[2] != old {
		t.Errorf("matched %v, want %d %d %d", got, old, current, old)
	}
}
