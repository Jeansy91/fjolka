package acquisition

import (
	"context"
	"testing"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/release"
)

func TestEditionUpgradeRule(t *testing.T) {
	tests := []struct {
		name          string
		haveClean     bool
		have, got     string
		kind          edition.Kind
		wantUpgrading bool
	}{
		{"explicit same format", true, release.FLAC, release.FLAC, edition.Explicit, true},
		{"explicit better format", true, release.MP3320, release.FLAC, edition.Explicit, true},
		{"explicit worse format", true, release.FLAC, release.MP3320, edition.Explicit, false},
		{"unmarked is not known to be explicit", true, release.FLAC, release.FLAC, edition.Unknown, false},
		{"clean again", true, release.FLAC, release.FLAC, edition.Clean, false},
		{"library album is not clean", false, release.FLAC, release.FLAC, edition.Explicit, false},
	}
	for _, tc := range tests {
		if got := editionUpgrade(tc.haveClean, tc.have, tc.got, tc.kind); got != tc.wantUpgrading {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestEvaluatePrefersExplicitReleases(t *testing.T) {
	w := wantedRow{MBID: okcMBID, Title: "OK Computer", Artist: "Radiohead", Year: 1997, Kind: "album"}
	p := Profile{Formats: []string{release.FLAC, release.MP3320}, Cutoff: release.FLAC, MinSeeders: 1, PreferExplicit: true}
	seed := func(n int) *int { return &n }
	rel := func(id int, title string, size int64, seeders int) prowlarr.Release {
		return prowlarr.Release{GUID: title, IndexerID: id, Title: title, Size: size, Protocol: "torrent", Seeders: seed(seeders)}
	}
	rels := []prowlarr.Release{
		rel(1, "Radiohead - OK Computer (1997) [Clean] FLAC", 300*mb, 900),
		rel(2, "Radiohead - OK Computer (1997) MP3 320", 100*mb, 5),
		rel(3, "Radiohead - OK Computer (1997) [Explicit] FLAC", 300*mb, 5),
	}
	list := evaluate(w, p, rels, blocklist{})
	if len(list) != 3 || list[0].Rel.IndexerID != 3 || list[1].Rel.IndexerID != 2 || list[2].Rel.IndexerID != 1 {
		t.Fatalf("order: %v %v %v", list[0].Rel.Title, list[1].Rel.Title, list[2].Rel.Title)
	}
	// The clean release stays acceptable: it is taken when nothing else exists.
	if !list[2].Res.Accepted() || candidate(list[2]).Edition != "clean" || candidate(list[0]).Edition != "explicit" {
		t.Errorf("clean: %+v", candidate(list[2]))
	}
	if list = evaluate(w, p, rels[:1], blocklist{}); len(list) != 1 || !list[0].Res.Accepted() {
		t.Error("a lone clean release must stay acceptable")
	}
	// Off: the seeders decide again.
	p.PreferExplicit = false
	if list = evaluate(w, p, rels, blocklist{}); list[0].Rel.IndexerID != 1 {
		t.Errorf("without the preference: %s first", list[0].Rel.Title)
	}
}

func TestCleanAlbumInLibraryIsUpgraded(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	clean := e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer (Clean Version)", okc)
	e.libraryTracks(t, clean, "flac", 900)
	plain := e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	e.libraryTracks(t, plain, "flac", 900)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'OK Computer', 'Radiohead', 'imported', $2)`, okc, e.anna.ID)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'Kid A', 'Radiohead', 'imported', $2)`, kidA, e.anna.ID)

	st, err := e.svc.AlbumUpgrade(ctx, clean)
	if err != nil || !st.Clean || !st.Possible || st.Format != release.FLAC {
		t.Errorf("clean album state: %+v %v", st, err)
	}
	if st, err = e.svc.AlbumUpgrade(ctx, plain); err != nil || st.Clean || st.Possible {
		t.Errorf("plain album state: %+v %v", st, err)
	}
	def, err := e.svc.profile(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !def.PreferExplicit {
		t.Fatal("the preference must be on by default")
	}
	// Upgrades off: nothing starts by itself.
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 0 {
		t.Fatalf("upgrades off: %d %v", n, err)
	}
	if _, err := e.svc.UpdateProfile(ctx, def.ID, ProfileInput{Upgrade: ptr(true), PreferExplicit: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 0 {
		t.Fatalf("preference off: %d %v", n, err)
	}
	if _, err := e.svc.UpdateProfile(ctx, def.ID, ProfileInput{PreferExplicit: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// Both are FLAC, so only the clean edition is searched again.
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 1 {
		t.Fatalf("clean album: %d %v", n, err)
	}
	var up bool
	if err := e.pool.QueryRow(ctx, `SELECT upgrade FROM wanted_albums WHERE release_group_mbid = $1`, okc).Scan(&up); err != nil || !up {
		t.Errorf("OK Computer: %v %v", up, err)
	}
	if err := e.svc.RequestUpgrade(ctx, e.admin, plain); err == nil {
		t.Error("a flac album that isn't clean can't be upgraded")
	}
}
