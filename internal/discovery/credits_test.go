package discovery

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/artistnames"
)

// Reported: a song radio played three songs with Timmy Trumpet back to back,
// as each collaboration is an artist of its own.
func TestSongRadioKeepsCollaborationsApart(t *testing.T) {
	f := newFx(t)
	seed := f.artist("küstenjung", "Dance", 2020)
	abgehn := f.tracks(seed, "ABGEHN (Extended Version)", 1)[0]
	add := func(artist, title string) int64 {
		a := f.artist(artist, "Dance", 2020)
		id := f.tracks(a, title, 1)[0]
		f.exec(`UPDATE tracks SET title = $2 WHERE id = $1`, id, title)
		f.simArtist(seed, a, "listenbrainz", 0.8)
		return id
	}
	timmy := []int64{
		add("Timmy Trumpet x R3HAB", "911"),
		add("Timmy Trumpet x Gabry Ponte", "Mad World"),
		add("Timmy Trumpet, KSHMR & Mildenhaus", "Ininna Tora"),
	}
	liked := append(slices.Clone(timmy),
		add("SAINt JHN & J Balvin", "Roses"),
		add("Alex Schulz", "Save A Life"),
		add("Clueso & Deichkind", "Auch im Bentley wird geweint"))
	for _, id := range liked {
		f.like(id)
	}
	for i := range 30 {
		add(fmt.Sprintf("Other %d", i), fmt.Sprintf("Song %d", i))
	}
	if err := artistnames.Reconcile(context.Background(), f.pool); err != nil {
		t.Fatal(err)
	}

	radioSeed := Seed{KindTrack, abgehn}
	all := f.radio(radioSeed, Options{Range: 2, Limit: 18})
	all = append(all, f.radio(radioSeed, Options{Range: 2, Limit: 18, Exclude: ids(all), After: all[len(all)-1].Track.ID})...)
	if len(all) != 36 {
		t.Fatalf("got %d picks", len(all))
	}
	// Not by the credit IDs alone: they are what is tested.
	last, found := -artistGap, 0
	for i, p := range all {
		if !slices.Contains(timmy, p.Track.ID) {
			continue
		}
		if i-last < artistGap {
			t.Errorf("position %d: %q, Timmy Trumpet was at %d", i, p.Track.Artist.Name, last)
		}
		last = i
		found++
		if len(p.Track.CreditIDs) == 0 {
			t.Errorf("%q: no creditIds", p.Track.Title)
		}
	}
	last2 := map[int64]int{}
	for i, p := range all {
		for _, a := range append([]int64{p.Track.Artist.ID}, p.Track.CreditIDs...) {
			if j, ok := last2[a]; ok && i-j < artistGap {
				t.Errorf("position %d: %q shares an artist with position %d", i, p.Track.Artist.Name, j)
			}
			last2[a] = i
		}
	}
	if found != len(timmy) {
		t.Errorf("%d of the collaborations in the radio", found)
	}

	// Close to the favourites only songs that fit well take part in gaps above
	// anyGap, and the fillers here don't.
	for rng := range 2 {
		last := -anyGap
		for i, p := range f.radio(radioSeed, Options{Range: rng, Limit: 18}) {
			if !slices.Contains(timmy, p.Track.ID) {
				continue
			}
			if i-last < anyGap {
				t.Errorf("range %d, position %d: Timmy Trumpet was at %d", rng, i, last)
			}
			last = i
		}
	}
}
