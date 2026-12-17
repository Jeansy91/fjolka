package discovery

import (
	"context"
	"fmt"
	"testing"
)

// fetched adds an artist with an album that was loaded for the person
// (acquisition source discovery) and has just been imported.
func (f *fx) fetched(name, genre, via string, n int) (int64, []int64) {
	f.t.Helper()
	a := f.artist(name, genre, 2024)
	mbid := fmt.Sprintf("f%07d-0000-4000-8000-000000000000", f.n+1)
	f.exec(`UPDATE albums SET release_group_mbid = $2::uuid WHERE artist_id = $1`, a, mbid)
	f.exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by, source)
	        VALUES ($1::uuid, $2, $2, 'imported', $3, 'discovery')`, mbid, name, f.user)
	f.exec(`INSERT INTO weekly_picks (user_id, week, position, artist_mbid, artist_name, release_group_mbid, title, via_name)
	        VALUES ($1, current_date, $2, $3::uuid, $4, $3::uuid, $4, $5)`, f.user, f.n, mbid, name, via)
	return a, f.tracks(a, name, n)
}

func discoveryMix(t *testing.T, f *fx) MixDetail {
	t.Helper()
	for _, m := range f.mixes(2) {
		if m.Kind == MixDiscovery {
			return f.mix(m.ID)
		}
	}
	t.Fatal("no discovery mix")
	return MixDetail{}
}

func TestFreshFetchedTracks(t *testing.T) {
	f := newFx(t)
	_, tr := f.fetched("Fetched A", "Rock", "Rock 0", 4)
	// An upgrade of an album and an album that is too old don't count.
	_, old := f.fetched("Fetched Old", "Rock", "Rock 0", 2)
	f.exec(`UPDATE wanted_albums SET status_changed_at = now() - interval '40 days' WHERE title = 'Fetched Old'`)
	_, upg := f.fetched("Fetched Upgrade", "Rock", "Rock 0", 2)
	f.exec(`UPDATE wanted_albums SET source = 'upgrade' WHERE title = 'Fetched Upgrade'`)
	other := f.newUser("bert")
	_, theirs := f.fetched("Fetched Other", "Rock", "Rock 0", 2)
	f.exec(`UPDATE wanted_albums SET requested_by = $1 WHERE title = 'Fetched Other'`, other)

	got, err := f.eng.freshFetched(context.Background(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(tr) {
		t.Fatalf("fresh tracks: %v", got)
	}
	for _, id := range tr {
		if got[id].via != "Rock 0" || got[id].albumID == 0 {
			t.Errorf("track %d: %+v", id, got[id])
		}
	}
	for _, id := range append(append(old, upg...), theirs...) {
		if _, ok := got[id]; ok {
			t.Errorf("track %d should not be fresh", id)
		}
	}
}

func TestDiscoveryMixHoldsFreshFetchedTracks(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	base := discoveryMix(t, f)

	// Three loaded albums by artists the similarity graph knows nothing about;
	// one track of the first is played already.
	var all []int64
	for i := range 3 {
		_, tr := f.fetched(fmt.Sprintf("Fetched %d", i), "Pop", "Rock 0", 5)
		all = append(all, tr...)
	}
	f.play(all[0], "1 day", false, "")
	if _, err := f.eng.RefreshMixes(context.Background(), f.user, 2); err != nil {
		t.Fatal(err)
	}
	d := discoveryMix(t, f)
	if len(d.Tracks) != len(base.Tracks) {
		t.Errorf("size changed: %d, was %d", len(d.Tracks), len(base.Tracks))
	}
	fresh := map[int64]int{}
	n := 0
	for _, p := range d.Tracks {
		if p.Reason.Code != ReasonFetched {
			continue
		}
		n++
		fresh[p.Track.Album.ID]++
		if p.Track.ID == all[0] {
			t.Errorf("a played track was put in")
		}
		if p.Reason.ArtistName != "Rock 0" {
			t.Errorf("reason: %+v", p.Reason)
		}
	}
	if n != freshMixTracks || len(fresh) != 3 {
		t.Errorf("%d fresh tracks over albums %v, want %d over 3", n, fresh, freshMixTracks)
	}
	for id, c := range fresh {
		if c > freshPerAlbum {
			t.Errorf("album %d has %d tracks", id, c)
		}
	}
	checkDiversity(t, d.Tracks, 0, func(int64) int { return 2 })
	// They are spread over the mix, not stacked at the start.
	first := 0
	for _, p := range d.Tracks[:freshMixTracks] {
		if p.Reason.Code == ReasonFetched {
			first++
		}
	}
	if first == freshMixTracks {
		t.Errorf("all fresh tracks come first")
	}
}

func TestDiscoveryMixCapsUnrelatedFetchedTracks(t *testing.T) {
	f := newFx(t)
	sc := newMixScene(f)
	// Little else to pick from: all but one never played artist are known now,
	// so the fetched tracks would fill the mix if they were all let in.
	for a, ids := range sc.tr {
		if a == sc.jazzNear {
			continue
		}
		for _, id := range ids {
			f.play(id, "40 days", false, "")
		}
	}
	for i := range 12 {
		f.fetched(fmt.Sprintf("Fetched %d", i), "Pop", fmt.Sprintf("Unrelated %d", i), 5)
	}
	if _, err := f.eng.RefreshMixes(context.Background(), f.user, 2); err != nil {
		t.Fatal(err)
	}
	d := discoveryMix(t, f)
	n := 0
	for _, p := range d.Tracks {
		if p.Reason.Code == ReasonFetched {
			n++
		}
	}
	if n == 0 || n > freshMixTracks {
		t.Errorf("%d fetched tracks in the discovery mix, want 1..%d", n, freshMixTracks)
	}
}

func TestFetchedTracksNeedARelationInRadios(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	rel, relTr := f.fetched("Fetched Related", "Rock", "Seed", 3)
	_, unrelTr := f.fetched("Fetched Unrelated", "Polka", "Seed", 3)
	// Related to the seed artist of the scene.
	f.simArtist(s.seed, rel, "listenbrainz", 0.8)

	picks := f.radio(Seed{Kind: KindArtist, ID: s.seed}, Options{Range: 3, Limit: 30})
	got := map[int64]Reason{}
	for _, p := range picks {
		got[p.Track.ID] = p.Reason
	}
	n := 0
	for _, id := range relTr {
		if r, ok := got[id]; ok {
			n++
			if r.Code != ReasonFetched || r.ArtistName != "Seed" {
				t.Errorf("reason of a related fetched track: %+v", r)
			}
		}
	}
	if n == 0 {
		t.Errorf("no related fetched track in the radio")
	}
	for _, id := range unrelTr {
		if _, ok := got[id]; ok {
			t.Errorf("unrelated fetched track %d in the radio", id)
		}
	}
	// A played track loses the lift and the reason.
	f.play(relTr[0], "3 days", false, "")
	for _, p := range f.radio(Seed{Kind: KindArtist, ID: s.seed}, Options{Range: 3, Limit: 30}) {
		if p.Track.ID == relTr[0] && p.Reason.Code == ReasonFetched {
			t.Errorf("played track still fetched")
		}
	}
}

func TestWeave(t *testing.T) {
	mk := func(artist int64) *cand { return &cand{id: artist * 100, artistID: artist} }
	order := []*cand{mk(1), mk(2), mk(1), mk(2), mk(3), mk(1)}
	got := weave(order, []*cand{mk(1), mk(4)})
	if len(got) != 8 {
		t.Fatalf("len %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].artistID == got[i-1].artistID {
			t.Errorf("same artist twice in a row at %d", i)
		}
	}
}

func TestDailyMixLiftsRelatedFreshFetchedTracks(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	art, tr := f.fetched("Rock Fresh", "Rock", "Rock 0", 6)
	for _, a := range s.rock {
		f.simArtist(a, art, "listenbrainz", 0.95)
	}
	found := 0
	for _, m := range f.mixes(4) {
		if m.Kind != MixDaily {
			continue
		}
		for _, p := range f.mix(m.ID).Tracks {
			if p.Reason.Code == ReasonFetched && contains(tr, p.Track.ID) {
				found++
			}
		}
	}
	if found == 0 {
		t.Error("no fresh fetched track in the daily mixes")
	}
}
