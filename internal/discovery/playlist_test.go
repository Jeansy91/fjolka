package discovery

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestPlaylistSuggestions(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	ctx := context.Background()

	// A rock playlist: eight songs each by two rock artists.
	var inList []int64
	inList = append(inList, s.tr[s.rock[0]][:8]...)
	inList = append(inList, s.tr[s.rock[1]][:8]...)

	for rng := 0; rng <= MaxRange; rng++ {
		got, err := f.eng.PlaylistSuggestions(ctx, f.user, inList, nil, 12, rng)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 || len(got) > 12 {
			t.Fatalf("range %d: %d suggestions", rng, len(got))
		}
		seen := map[int64]bool{}
		jazz := 0
		for _, p := range got {
			if slices.Contains(inList, p.Track.ID) {
				t.Errorf("range %d: %q is in the playlist", rng, p.Track.Title)
			}
			if seen[p.Track.ID] {
				t.Errorf("range %d: %q twice", rng, p.Track.Title)
			}
			seen[p.Track.ID] = true
			if p.Reason.Code == "" {
				t.Errorf("range %d: no reason for %q", rng, p.Track.Title)
			}
			if strings.HasPrefix(p.Track.Artist.Name, "Jazz") {
				jazz++
			}
		}
		if jazz > 0 {
			t.Errorf("range %d: %d jazz songs suggested for a rock playlist", rng, jazz)
		}
	}

	// Songs that were shown or dismissed come back no more; a bigger exclude
	// list still leaves suggestions.
	first, err := f.eng.PlaylistSuggestions(ctx, f.user, inList, nil, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	var shown []int64
	for _, p := range first {
		shown = append(shown, p.Track.ID)
	}
	next, err := f.eng.PlaylistSuggestions(ctx, f.user, inList, shown, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(next) == 0 {
		t.Fatal("nothing left after excluding the first batch")
	}
	for _, p := range next {
		if slices.Contains(shown, p.Track.ID) || slices.Contains(inList, p.Track.ID) {
			t.Errorf("%q was excluded", p.Track.Title)
		}
	}

	// Other artists get in: not only the two of the playlist.
	artists := map[int64]bool{}
	for _, p := range first {
		artists[p.Track.Artist.ID] = true
	}
	if len(artists) < 3 {
		t.Errorf("suggestions from %d artists", len(artists))
	}

	// Empty playlists and n = 0 give an empty list, not an error.
	for _, c := range []struct {
		ids []int64
		n   int
	}{{nil, 10}, {inList, 0}} {
		got, err := f.eng.PlaylistSuggestions(ctx, f.user, c.ids, nil, c.n, 2)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("%v n=%d: %v %v", c.ids, c.n, got, err)
		}
	}
}
