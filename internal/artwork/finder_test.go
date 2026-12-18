package artwork

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func TestFindRanksCleanFirst(t *testing.T) {
	f := newFakes(t)
	cands, err := f.finder("").Find(context.Background(), Query{ReleaseGroup: rgDamn, Release: relExplicit})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 3 {
		t.Fatalf("want 3 candidates (release without front image skipped), got %d: %+v", len(cands), cands)
	}
	if cands[0].ReleaseMBID != relClean || cands[0].Clean == nil || !*cands[0].Clean {
		t.Errorf("clean edition should be first: %+v", cands[0])
	}
	// Plain (unknown) before the explicit one, even though the explicit
	// release is the album's own.
	if cands[1].ReleaseMBID != relPlain || cands[1].Clean != nil {
		t.Errorf("second: %+v", cands[1])
	}
	last := cands[2]
	if last.ReleaseMBID != relExplicit || last.Clean == nil || *last.Clean || !last.Mine {
		t.Errorf("explicit edition should be last: %+v", last)
	}
	c := cands[0]
	if c.Source != SourceCAA || !strings.HasSuffix(c.URL, "/img/clean-1200.png") || !strings.HasSuffix(c.PreviewURL, "/img/clean-500.png") ||
		c.Width != 1200 || c.Country != "US" || c.Date != "2017-04-21" || c.Disambiguation != "clean" || !c.Approved || c.ID == "" {
		t.Errorf("candidate fields: %+v", c)
	}
	if n := f.count("/ws/2/release"); n != 1 {
		t.Errorf("MusicBrainz requests: %d", n)
	}
	if f.count("/release/") != 3 {
		t.Errorf("Cover Art Archive requests: %d", f.count("/release/"))
	}
	if f.count("/v3/") != 0 {
		t.Error("fanart.tv asked without a key")
	}
}

func TestFindLimitsReleases(t *testing.T) {
	f := newFakes(t)
	fd := f.finder("")
	fd.MaxReleases = 1
	cands, err := fd.Find(context.Background(), Query{ReleaseGroup: rgDamn})
	if err != nil || len(cands) != 1 {
		t.Fatalf("%v %v", cands, err)
	}
	// The one release asked for is the clean one: best ranked first.
	if cands[0].ReleaseMBID != relClean || f.count("/release/") != 1 {
		t.Errorf("%+v, %d requests", cands[0], f.count("/release/"))
	}
}

func TestFindWithFanart(t *testing.T) {
	f := newFakes(t)
	cands, err := f.finder(fanartKey).Find(context.Background(), Query{ReleaseGroup: rgDamn})
	if err != nil {
		t.Fatal(err)
	}
	var fan *Candidate
	for i := range cands {
		if cands[i].Source == SourceFanart {
			fan = &cands[i]
		}
	}
	if fan == nil || fan.Clean != nil || fan.Likes != 7 || !strings.Contains(fan.PreviewURL, "/preview/albums/") && !strings.Contains(fan.PreviewURL, "/fanart/") {
		t.Fatalf("fanart candidate: %+v", fan)
	}
	// Neutral: after the clean edition and after the plain CAA cover, before the explicit one.
	idx := slices.IndexFunc(cands, func(c Candidate) bool { return c.Source == SourceFanart })
	if cands[0].ReleaseMBID != relClean || idx != 2 || cands[3].Clean == nil || *cands[3].Clean {
		t.Errorf("order: %v", ids(cands))
	}
	// No fanart entry for this group is not an error.
	cands, err = f.finder(fanartKey).Find(context.Background(), Query{ReleaseGroup: rgOnlyPlain})
	if err != nil || len(cands) != 1 || cands[0].Source != SourceCAA {
		t.Errorf("%v %v", cands, err)
	}
}

func TestFindNothing(t *testing.T) {
	f := newFakes(t)
	cands, err := f.finder(fanartKey).Find(context.Background(), Query{ReleaseGroup: rgNothing})
	if err != nil || len(cands) != 0 {
		t.Errorf("%v %v", cands, err)
	}
}

func TestFindReportsOutage(t *testing.T) {
	f := newFakes(t)
	f.failCAA = true
	_, err := f.finder("").Find(context.Background(), Query{ReleaseGroup: rgDamn})
	if err == nil {
		t.Error("a failing Cover Art Archive must not look like 'no art'")
	}
}

func TestFanartClient(t *testing.T) {
	f := newFakes(t)
	ctx := context.Background()

	off := NewFanart(f.URL, "", "test")
	if off.Enabled() {
		t.Error("enabled without key")
	}
	if c, err := off.AlbumCovers(ctx, rgDamn); err != nil || c != nil {
		t.Errorf("no key: %v %v", c, err)
	}
	if f.count("/v3/") != 0 {
		t.Error("request without key")
	}

	fa := NewFanart(f.URL, fanartKey, "test")
	covers, err := fa.AlbumCovers(ctx, rgDamn)
	if err != nil || len(covers) != 1 || covers[0].Likes != 7 {
		t.Errorf("covers: %v %v", covers, err)
	}
	art, err := fa.ArtistImages(ctx, "a74b1b7f-71a5-4011-9441-d0b5e4122711")
	if err != nil || len(art.Thumbs) != 1 || art.Thumbs[0].Likes != 3 || len(art.Backgrounds) != 1 || len(art.Logos) != 0 || len(art.Banners) != 1 {
		t.Errorf("artist images: %+v %v", art, err)
	}
	// A wrong key is an error that doesn't leak the key.
	bad := NewFanart(f.URL, "wrong-key-123", "test")
	_, err = bad.AlbumCovers(ctx, rgDamn)
	if err == nil || strings.Contains(err.Error(), "wrong-key-123") {
		t.Errorf("error: %v", err)
	}
}

func TestCAAClient(t *testing.T) {
	f := newFakes(t)
	c := NewCAA(f.URL, "test")
	imgs, err := c.Fronts(context.Background(), relClean)
	if err != nil || len(imgs) != 1 || imgs[0].Width != 1200 || imgs[0].Preview == "" || imgs[0].ID != "clean" {
		t.Errorf("%+v %v", imgs, err)
	}
	if _, err := c.Fronts(context.Background(), relNoFront); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing release: %v", err)
	}
}

func TestCAAGroupFronts(t *testing.T) {
	f := newFakes(t)
	c := NewCAA(f.URL, "test")
	imgs, err := c.GroupFronts(context.Background(), rgDamn)
	if err != nil || len(imgs) != 1 || imgs[0].Width != 1200 || imgs[0].ID != "group" {
		t.Errorf("%+v %v", imgs, err)
	}
	if _, err := c.GroupFronts(context.Background(), rgNothing); !errors.Is(err, ErrNotFound) {
		t.Errorf("group without art: %v", err)
	}
}

func TestFindCAAFallsBackToReleaseGroup(t *testing.T) {
	f := newFakes(t)
	f.failMB = true
	fd := f.finder("")

	cands, err := fd.FindCAA(context.Background(), Query{ReleaseGroup: rgDamn, Release: relExplicit})
	if err != nil || len(cands) != 1 {
		t.Fatalf("%v %v", cands, err)
	}
	c := cands[0]
	if c.Source != SourceCAA || c.ReleaseMBID != "" || c.Mine || !strings.HasSuffix(c.URL, "/img/group-1200.png") || !strings.HasPrefix(c.ID, "caa-") {
		t.Errorf("fallback candidate: %+v", c)
	}
	// The automatic job gets the fallback too.
	if cands, err := fd.Find(context.Background(), Query{ReleaseGroup: rgDamn}); err != nil || len(cands) != 1 {
		t.Errorf("Find: %v %v", cands, err)
	}

	// Without art at the group either, the MusicBrainz error is reported, so
	// the album is tried again later.
	if _, err := fd.FindCAA(context.Background(), Query{ReleaseGroup: rgNothing}); !errors.Is(err, musicbrainz.ErrUnavailable) {
		t.Errorf("want ErrUnavailable, got %v", err)
	}
	// Both failing is an error, too.
	f.failCAA = true
	if _, err := fd.FindCAA(context.Background(), Query{ReleaseGroup: rgDamn}); !errors.Is(err, musicbrainz.ErrUnavailable) {
		t.Errorf("want ErrUnavailable, got %v", err)
	}
}

func TestFindLeavesAppleToThePicker(t *testing.T) {
	f := newFakes(t)
	fd := f.finder("")
	fd.Apple = NewApple(f.URL, "", "test")
	if _, err := fd.Find(context.Background(), Query{ReleaseGroup: rgDamn, Artist: "Artist A", Title: "A"}); err != nil {
		t.Fatal(err)
	}
	if f.count("/search") != 0 {
		t.Error("the automatic job asked Apple Music")
	}
}
