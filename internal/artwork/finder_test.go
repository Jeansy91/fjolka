package artwork

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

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
		c.Width != 0 || c.nominalWidth != 1200 || c.Country != "US" || c.Date != "2017-04-21" || c.Disambiguation != "clean, no Parental Advisory" || !c.Approved || c.ID == "" {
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
	cands, err := f.finder("").Find(context.Background(), Query{ReleaseGroup: rgDamn})
	if err != nil || len(cands) != 3 {
		t.Errorf("releases with a front image must be offered by their redirect URLs: %v %v", cands, err)
	}
	// A failing release group lookup after a failing release list is still an error.
	f.failMB = true
	if _, err := f.finder("").Find(context.Background(), Query{ReleaseGroup: rgDamn}); err == nil {
		t.Error("everything failing must not look like 'no art'")
	}
}

func TestFindCAARedirectFallback(t *testing.T) {
	f := newFakes(t)
	f.failRelease = true
	fd := f.finder("")
	check := func(cands []Candidate) {
		t.Helper()
		if len(cands) != 3 {
			t.Fatalf("want one candidate per release with a front image, got %+v", cands)
		}
		for _, c := range cands {
			if c.Source != SourceCAA || c.ReleaseMBID == "" || c.Width != 0 || c.Height != 0 ||
				c.URL != f.URL+"/release/"+c.ReleaseMBID+"/front-1200" || c.PreviewURL != f.URL+"/release/"+c.ReleaseMBID+"/front-500" {
				t.Errorf("fallback candidate: %+v", c)
			}
		}
	}
	cands, err := fd.FindCAA(context.Background(), Query{ReleaseGroup: rgDamn, Release: relExplicit})
	if err != nil {
		t.Fatal(err)
	}
	check(cands)
	cands, err = fd.Find(context.Background(), Query{ReleaseGroup: rgDamn})
	if err != nil {
		t.Fatal(err)
	}
	check(cands)

	// A lookup cap that is already used up asks no release at all.
	f2 := newFakes(t)
	fd = f2.finder("")
	fd.CAATimeout = time.Nanosecond
	cands, err = fd.FindCAA(context.Background(), Query{ReleaseGroup: rgDamn})
	if err != nil || len(cands) != 3 || f2.count("/release/") != 0 {
		t.Errorf("timeout: %v %v, %d requests", cands, err, f2.count("/release/"))
	}
	// A cancelled caller is not a fallback case.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.finder("").FindCAA(ctx, Query{ReleaseGroup: rgDamn}); err == nil {
		t.Error("cancelled context must be an error")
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
	if err != nil || len(imgs) != 1 || imgs[0].Width != 1200 || imgs[0].Preview == "" || imgs[0].ID != "40830094287" {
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
	if err != nil || len(imgs) != 1 || imgs[0].Width != 1200 || imgs[0].ID != "40830094287" {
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

func TestCAADecodesNumericAndStringIDs(t *testing.T) {
	// Real shape: the id is a number, here above 2^53.
	for name, id := range map[string]string{"number": `9007199254740993123`, "string": `"9007199254740993123"`} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"images":[{"types":["Front"],"front":true,"back":false,"edit":12345,"image":"http://coverartarchive.org/release/x/` + `9007199254740993123.jpg",` +
					`"comment":"","approved":true,"id":` + id + `,"thumbnails":{"250":"http://coverartarchive.org/release/x/1-250.jpg","500":"http://coverartarchive.org/release/x/1-500.jpg","1200":"http://coverartarchive.org/release/x/1-1200.jpg","small":"http://coverartarchive.org/release/x/1-250.jpg","large":"http://coverartarchive.org/release/x/1-500.jpg"}}],"release":"https://musicbrainz.org/release/x"}`))
			}))
			defer srv.Close()
			ims, err := NewCAA(srv.URL, "test").Fronts(context.Background(), "x")
			if err != nil || len(ims) != 1 || ims[0].ID != "9007199254740993123" || ims[0].Width != 1200 {
				t.Fatalf("%+v %v", ims, err)
			}
		})
	}
}
