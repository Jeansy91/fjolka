package acquisition

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// tagged writes files of the artist Radiohead with the given titles.
func tagged(t *testing.T, dir, albumTag string, titles ...string) {
	t.Helper()
	for i, title := range titles {
		testaudio.Write(t, filepath.Join(dir, fmt.Sprintf("%02d %s.flac", i+1, title)),
			map[string]string{"title": title, "artist": "Radiohead", "album": albumTag, "track": fmt.Sprint(i + 1)})
	}
}

// add lets the fake MusicBrainz know a release.
func (e *importEnv) add(r *musicbrainz.Release) {
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	e.fake.releases = append(e.fake.releases, r)
}

// age makes the last change of all items older than a new lookup needs.
func (e *importEnv) age(t *testing.T) {
	t.Helper()
	e.exec(t, `UPDATE leftover_items SET updated_at = updated_at - interval '2 hours'`)
}

func hasReason(d LeftoverDetail, code string) bool {
	return slices.ContainsFunc(d.Reasons, func(r Reason) bool { return r.Code == code })
}

func TestLeftoverFilesDecideBetweenGroups(t *testing.T) {
	e := newLeftoverEnv(t)
	remixes := album{"66666666-6666-4666-8666-666666666666", "66666666-0000-4666-8666-666666666666", "Kid A"}.mb()
	for i := range remixes.Media[0].Tracks {
		remixes.Media[0].Tracks[i].Title = fmt.Sprintf("Something Else %d", i)
		remixes.Media[0].Tracks[i].Length = 200000
	}
	e.add(remixes)
	old(t, filepath.Join(e.dl, "kida"), lKidA, ".flac", 3)
	e.scanLeft(t)
	if it := e.one(t, "fits"); it.Match.ReleaseGroup != lKidA.group {
		t.Errorf("match: %+v", it.Match)
	}
}

func TestLeftoverFoundByRoughName(t *testing.T) {
	e := newLeftoverEnv(t)
	noLengths := lBends.mb()
	for i := range noLengths.Media[0].Tracks {
		noLengths.Media[0].Tracks[i].Length = 0
	}
	e.fake.releases[2] = noLengths
	tagged(t, filepath.Join(e.dl, "okc"), "OK Computer Sessions", "OK Computer One", "OK Computer Two", "OK Computer Three")
	tagged(t, filepath.Join(e.dl, "bends"), "The Bends Sessions", "The Bends One", "The Bends Two", "The Bends Three")
	// The name fits roughly, the files don't.
	tagged(t, filepath.Join(e.dl, "kida"), "Kid A Sessions", "Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta", "Eta")
	e.scanLeft(t)
	if it := e.one(t, "fits"); it.Match.ReleaseGroup != lOKC.group {
		t.Errorf("fits: %+v", it.Match)
	}
	d := e.item(t, e.one(t, "unsure").ID)
	if d.Match == nil || d.Match.ReleaseGroup != lBends.group || !hasReason(d, ReasonNoLengths) {
		t.Errorf("without lengths: %+v", d)
	}
	if it := e.one(t, "unknown"); it.Match != nil {
		t.Errorf("unknown: %+v", it.Match)
	}
}

func TestLeftoverLooksAgainLater(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "later"), album{title: "Amnesiac"}, ".flac", 3)
	old(t, filepath.Join(e.dl, "hidden"), album{title: "In Rainbows"}, ".flac", 3)
	e.scanLeft(t)
	hidden := e.itemsOf(t, "unknown")[0]
	later := e.itemsOf(t, "unknown")[1]
	if hidden.Dir != "hidden" {
		hidden, later = later, hidden
	}
	if err := e.svc.IgnoreLeftovers(ctx, []int64{hidden.ID}, true); err != nil {
		t.Fatal(err)
	}
	e.add(album{"77777777-7777-4777-8777-777777777777", "77777777-0000-4777-8777-777777777777", "Amnesiac"}.mb())

	// Twice right after: nothing is asked, also not because a scan passed by.
	asked := e.fake.requests
	e.scanLeft(t)
	e.scanLeft(t)
	if e.fake.requests != asked {
		t.Errorf("asked again: %d", e.fake.requests-asked)
	}
	// Names read by an older version are replaced.
	e.exec(t, `UPDATE leftover_items SET artist = 'music', album = 'junk'`)
	e.scanLeft(t)
	if it := e.one(t, "unknown"); it.Artist != "Radiohead" || it.Album != "Amnesiac" {
		t.Errorf("names: %+v", it)
	}
	e.age(t)
	e.scanLeft(t)
	if it := e.one(t, "fits"); it.ID != later.ID {
		t.Errorf("fits: %+v", it)
	}
	if it := e.one(t, "ignored"); it.ID != hidden.ID || it.Match != nil {
		t.Errorf("ignored: %+v", it)
	}
}

func TestLeftoverAudiobook(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	for _, r := range e.fake.releases {
		if r.ReleaseGroup.ID == lOKC.group {
			r.ReleaseGroup.SecondaryTypes = []string{"Audio drama"}
		}
		if r.ReleaseGroup.ID == lKidA.group {
			r.ReleaseGroup.SecondaryTypes = []string{"Audiobook"}
		}
	}
	old(t, filepath.Join(e.dl, "drama"), lOKC, ".flac", 3)
	old(t, filepath.Join(e.dl, "book"), lKidA, ".flac", 3)
	o := e.scanLeft(t)
	if o.Counts["audiobook"].N != 2 || o.Counts["fits"].N != 0 {
		t.Fatalf("counts: %+v", o.Counts)
	}
	items := e.itemsOf(t, "audiobook")
	drama, book := items[0], items[1]
	if drama.Dir != "drama" {
		drama, book = book, drama
	}
	for _, view := range []string{"fits", "better"} {
		if _, err := e.svc.ImportLeftovers(ctx, nil, view, ""); !errors.Is(err, ErrLeftoverNothing) {
			t.Errorf("bulk %s: %v", view, err)
		}
	}
	if _, err := e.svc.ImportLeftovers(ctx, []int64{drama.ID, book.ID}, "", ""); !errors.Is(err, ErrLeftoverNothing) {
		t.Errorf("by id: %v", err)
	}
	// A chosen release goes through.
	if n, err := e.svc.ImportLeftovers(ctx, []int64{drama.ID}, "", lOKC.release); err != nil || n != 1 {
		t.Fatalf("chosen: %d %v", n, err)
	}
	e.run(t)
	if d := e.item(t, drama.ID); d.Status != "imported" {
		t.Errorf("imported: %+v %+v", d.LeftoverItem, d.Report)
	}
	if moved, failed, err := e.svc.TrashLeftovers(ctx, []int64{book.ID}, ""); err != nil || moved != 1 || failed != 0 {
		t.Errorf("trash: %d %d %v", moved, failed, err)
	}
}

// Matches made before audiobooks were told apart don't go in unasked.
func TestLeftoverUntypedMatches(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "drama"), lOKC, ".flac", 3)
	e.scanLeft(t)
	it := e.one(t, "fits")
	forget := func() {
		e.exec(t, `UPDATE leftover_items SET report = report - 'audiobook', verdict = 'fits'`)
	}
	for _, r := range e.fake.releases {
		if r.ReleaseGroup.ID == lOKC.group {
			r.ReleaseGroup.SecondaryTypes = []string{"Audio drama"}
		}
	}

	forget()
	if err := e.svc.IgnoreLeftovers(ctx, []int64{it.ID}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.IgnoreLeftovers(ctx, []int64{it.ID}, false); err != nil {
		t.Fatal(err)
	}
	e.one(t, "unsure")

	// The bulk import asks first.
	forget()
	if _, err := e.svc.ImportLeftovers(ctx, nil, "fits", ""); !errors.Is(err, ErrLeftoverNothing) {
		t.Errorf("bulk: %v", err)
	}
	e.one(t, "audiobook")

	// So does a scan, once.
	forget()
	asked := e.fake.requests
	e.scanLeft(t)
	e.one(t, "audiobook")
	if n := e.fake.requests - asked; n != 1 {
		t.Errorf("%d requests", n)
	}
	// Ignored ones too, and they stay ignored.
	forget()
	if err := e.svc.IgnoreLeftovers(ctx, []int64{it.ID}, true); err != nil {
		t.Fatal(err)
	}
	forget()
	e.scanLeft(t)
	if got := e.one(t, "ignored"); got.Verdict != "audiobook" {
		t.Errorf("ignored: %+v", got)
	}
}

func TestLeftoverSearchFallsBack(t *testing.T) {
	e := newLeftoverEnv(t)
	ctx := context.Background()
	old(t, filepath.Join(e.dl, "mystery"), album{title: "Pablo Honey II"}, ".flac", 2)
	e.scanLeft(t)
	items := append(e.itemsOf(t, "unknown"), e.itemsOf(t, "unsure")...)
	for _, q := range []string{"", "Radiohead Pablo Honey II", "Honey Pablo something"} {
		found, err := e.svc.SearchLeftover(ctx, items[0].ID, q)
		if err != nil || !slices.ContainsFunc(found, func(r LeftoverRelease) bool { return r.MBID == lPablo.release }) {
			t.Errorf("%q: %+v %v", q, found, err)
		}
	}
}
