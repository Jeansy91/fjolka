package playlistimport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	rgOne = "11111111-1111-4111-8111-111111111111"
	rgTwo = "22222222-2222-4222-8222-222222222222"
	recB  = "bbbbbbbb-0000-4000-8000-000000000002"
	recC  = "cccccccc-0000-4000-8000-000000000003"
)

func rgN(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }

func TestMatchLocal(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	remaster := e.song("Queen", "Don't Stop Me Now", "Jazz (2011 Remaster)", 209000, "", "")
	e.song("Eminem", "Without Me", "The Eminem Show (Clean)", 290000, "", "")
	explicit := e.song("Eminem", "Without Me", "The Eminem Show", 290500, "", "")
	short := e.song("Eminem", "Without Me", "Radio Singles", 175000, "", "") // another edit, far in length
	feat := e.song("Drake feat. Rihanna", "Take Care", "Take Care", 277000, "", "")
	e.song("Various Artists", "Shape of You", "Hits 2017", 233000, "", "")
	own := e.song("Ed Sheeran", "Shape of You", "÷", 233713, "", "")
	e.song("Radiohead", "Creep (Live)", "Live", 250000, "", "")
	studio := e.song("Radiohead", "Creep", "Pablo Honey", 238000, "", "")
	collab := e.song("Tyler, The Creator", "Yonkers", "Goblin", 250000, "", "")
	tracks := []SourceTrack{
		{Title: "Don’t Stop Me Now - Remastered 2011", Artists: []string{"Queen"}, DurationMs: 210000},
		{Title: "Without Me", Artists: []string{"Eminem"}, DurationMs: 290000},
		{Title: "Without Me", Artists: []string{"Eminem"}, DurationMs: 175500, Explicit: true},
		{Title: "Take Care (feat. Rihanna)", Artists: []string{"Drake", "Rihanna"}, DurationMs: 277000},
		{Title: "Shape of You", Artists: []string{"Ed Sheeran"}, DurationMs: 233000},
		{Title: "Creep", Artists: []string{"Radiohead"}},
		{Title: "Yonkers", Artists: []string{"Tyler", "The Creator"}},
		{Title: "Radiohead - Creep (Official Video)", Artists: []string{"Radiohead"}},
		{Title: "Unknown Song", Artists: []string{"Nobody"}},
		{Title: "Without Me", Artists: []string{"Eminem"}, DurationMs: 400000}, // far from any length
	}
	got, err := e.svc.matchLocal(ctx, tracks, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{remaster, explicit, short, feat, own, studio, collab, studio, 0, 0}
	if !slices.Equal(got, want) {
		t.Errorf("matches %v, want %v", got, want)
	}
	// Without the slower search, the song of "Drake feat. Rihanna" isn't found by artist name.
	got, err = e.svc.matchLocal(ctx, tracks[3:4], 0)
	if err != nil || got[0] != 0 {
		t.Errorf("exact artist only: %v %v", got, err)
	}
}

func TestMatchPrefersExplicitOverClean(t *testing.T) {
	e := newEnv(t)
	// The clean edition has the better length and the lower id; the explicit one still wins.
	clean := e.song("Eminem", "Without Me", "The Eminem Show (Clean Version)", 290000, "", "")
	explicit := e.song("Eminem", "Without Me", "The Eminem Show (Explicit)", 292000, "", "")
	got, err := e.svc.matchLocal(context.Background(), []SourceTrack{st("Without Me", "Eminem", 290)}, 0)
	if err != nil || got[0] != explicit {
		t.Errorf("%v %v, want explicit %d (clean %d)", got, err, explicit, clean)
	}
	// The cover's logo mark says nothing about the audio: with nothing else to
	// tell them apart the first one wins.
	e2 := newEnv(t)
	a := e2.song("Eminem", "Stan", "Album One", 404000, "", "")
	b := e2.song("Eminem", "Stan", "Album Two", 404000, "", "")
	if _, err := e2.pool.Exec(context.Background(), `UPDATE albums SET art_clean = (title = 'Album One') WHERE title IN ('Album One', 'Album Two')`); err != nil {
		t.Fatal(err)
	}
	if got, _ := e2.svc.matchLocal(context.Background(), []SourceTrack{st("Stan", "Eminem", 404)}, 0); got[0] != a {
		t.Errorf("cover mark must not count: %v, want %d (not %d)", got, a, b)
	}
}

func TestRecInfoPicksExplicitAlbum(t *testing.T) {
	rel := func(group, title, typ, dis string, secondary ...string) musicbrainz.Release {
		return musicbrainz.Release{
			Title: title, Status: "Official", Date: "2002-05-26", Disambiguation: dis,
			ReleaseGroup: musicbrainz.ReleaseGroup{ID: group, Title: title, PrimaryType: typ, SecondaryTypes: secondary},
		}
	}
	rec := musicbrainz.Recording{
		ID: "abc", Title: "Without Me", Length: 290000, Score: 100,
		ArtistCredit: []musicbrainz.Credit{{Name: "Eminem", Artist: musicbrainz.Artist{ID: "eeeeeeee-0000-4000-8000-000000000001", Name: "Eminem"}}},
		Releases: []musicbrainz.Release{
			rel("g-single", "Without Me", "Single", ""),
			rel("g-clean", "The Eminem Show", "Album", "clean"),
			rel("g-live", "Live Show", "Album", "", "Live"),
			rel("g-explicit", "The Eminem Show", "Album", "explicit"),
		},
	}
	info := recInfoOf(rec)
	if info.Group == nil || info.Group.MBID != "g-explicit" || !info.Explicit || info.Tier != 0 || info.Group.Artist != "Eminem" {
		t.Errorf("%+v %+v", info, info.Group)
	}
	// Only a clean edition exists: it is still the album.
	rec.Releases = []musicbrainz.Release{rel("g-clean", "The Eminem Show", "Album", "clean")}
	if info = recInfoOf(rec); info.Group == nil || info.Group.MBID != "g-clean" {
		t.Errorf("only clean: %+v", info)
	}
	rec.Releases = nil
	if info = recInfoOf(rec); info.Group != nil || len(info.ArtistKeys) == 0 {
		t.Errorf("no releases: %+v", info)
	}
}

func TestCreateMatchesLibraryAndLooksUpTheRest(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{
		{`"Song B"`, recordings(recording(recB, "Song B", "Band", 201000, rgOne+"|Album B||Album|2001-05-01"))},
		{"isrc:GBAYE9700003", recordings(recording(recC, "Song C (Remastered)", "Band", 180000, rgTwo+"|Album C||Album|1999"))},
	}
	src := Source{
		Name: "Mix", Description: "My list", URL: "https://example.org/l", Truncated: true,
		Tracks: []SourceTrack{
			st("Song A", "Band", 200),
			st("Song B", "Band", 200),
			{Title: "Song C", Artists: []string{"Band"}, ISRC: "GBAYE9700003", DurationMs: 180000},
			st("Song D", "Band", 200),
		},
	}
	imp := e.create(e.anna, src, CreateOptions{FetchMissing: false, Sync: true})
	// The playlist exists at once, with what the library has.
	if imp.Provider != "fake" || imp.ProviderName != "Fake" || imp.SourceName != "Mix" || imp.SourceURL != "https://example.org/l" || !imp.Truncated || !imp.Sync || imp.FetchMissing {
		t.Errorf("import %+v", imp)
	}
	if imp.Total != 4 || imp.Counts.Matched != 1 || imp.Counts.Pending != 3 || !imp.Working || imp.CanFetch {
		t.Errorf("counts %+v working %v", imp.Counts, imp.Working)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a}) {
		t.Fatalf("playlist %v", got)
	}
	p, err := e.pl.Get(ctx, e.anna, imp.PlaylistID)
	if err != nil || p.Name != "Mix" || p.Comment != "My list" {
		t.Errorf("playlist %+v %v", p, err)
	}

	e.run()
	if got := e.statuses(imp.ID); !slices.Equal(got, []string{"matched", "missing", "missing", "not_found"}) {
		t.Fatalf("statuses %v", got)
	}
	imp, err = e.svc.Get(ctx, e.anna, imp.ID)
	if err != nil || imp.Counts.Missing != 2 || imp.Counts.NotFound != 1 || imp.Working || imp.MissingAlbums != 2 || imp.QueuedAlbums != 0 {
		t.Errorf("after lookup %+v %v", imp, err)
	}
	page, _ := e.svc.Tracks(ctx, e.anna, imp.ID, "missing", 10, 0)
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("missing page %+v", page)
	}
	rg := page.Items[0].ReleaseGroup
	if page.Items[0].Title != "Song B" || rg == nil || rg.MBID != rgOne || rg.Title != "Album B" || rg.Artist != "Band" || rg.Type != "Album" {
		t.Errorf("song B %+v %+v", page.Items[0], rg)
	}
	var rec string
	if err := e.pool.QueryRow(ctx, `SELECT recording_mbid::text FROM playlist_import_tracks WHERE import_id = $1 AND position = 2`, imp.ID).Scan(&rec); err != nil || rec != recC {
		t.Errorf("recording of song C (by ISRC): %q %v", rec, err)
	}
	if len(e.acq.queued) != 0 {
		t.Errorf("fetchMissing was off: %v", e.acq.queuedTitles())
	}
	if n := e.mb.count(); n != 3 {
		t.Errorf("MusicBrainz queries: %d (%v)", n, e.mb.queries)
	}
	if !strings.Contains(e.mb.queries[0], `recording:"Song B" AND artist:"Band"`) || e.mb.queries[1] != "isrc:GBAYE9700003" {
		t.Errorf("queries %v", e.mb.queries)
	}

	// The same songs on another list cost no request (answers are cached, empty ones too).
	e.create(e.bob, src, CreateOptions{})
	e.run()
	if n := e.mb.count(); n != 3 {
		t.Errorf("second import asked MusicBrainz again: %d", n)
	}
}

func TestAutoFetchOnlyWithoutLimits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.acq.can[e.anna] = true // no request limits, downloads set up; bob has limits
	for i, title := range []string{"Song B", "Song C", "Song X", "Song Z"} {
		e.mb.answers = append(e.mb.answers, mbAnswer{`"` + title + `"`,
			recordings(recording(fmt.Sprintf("dddddddd-0000-4000-8000-%012d", i), title, "Band", 200000, rgN(i+1)+"|Album "+title[5:]+"||Album|200"+fmt.Sprint(i+1)))})
	}
	got := func(id int64) string { return strings.Join(e.statuses(id), ",") }
	queued := func() []string {
		titles := e.acq.queuedTitles()
		slices.Sort(titles)
		return titles
	}

	// A person with limits: the songs are missing and nothing is loaded; the row names the album to wish for.
	limited := e.create(e.bob, Source{Name: "L", Tracks: []SourceTrack{st("Song B", "Band", 200), st("Song C", "Band", 200)}}, CreateOptions{FetchMissing: true})
	e.run()
	if got(limited.ID) != "missing,missing" || len(e.acq.queued) != 0 {
		t.Fatalf("limits: %s, %v", got(limited.ID), queued())
	}
	page, _ := e.svc.Tracks(ctx, e.bob, limited.ID, "", 10, 0)
	if rg := page.Items[1].ReleaseGroup; rg == nil || rg.MBID != rgN(2) || rg.Title != "Album C" {
		t.Errorf("release group of a missing song: %+v", page.Items[1])
	}
	if w, _ := e.svc.Get(ctx, e.bob, limited.ID); w.CanFetch || w.MissingAlbums != 2 {
		t.Errorf("limited summary %+v", w)
	}

	// A person without limits: the albums are loaded, once each, for them.
	free := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song X", "Band", 200), st("Song X", "Band", 200)}}, CreateOptions{FetchMissing: true})
	off := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song Z", "Band", 200)}}, CreateOptions{FetchMissing: false})
	e.run()
	if got(free.ID) != "queued,queued" || got(off.ID) != "missing" {
		t.Errorf("no limits: %s, switch off: %s", got(free.ID), got(off.ID))
	}
	if q := queued(); !slices.Equal(q, []string{"Album X"}) {
		t.Errorf("queued albums %v", q)
	}
	if q := e.acq.queued[0]; q.MBID != rgN(3) || q.PrimaryType != "Album" || q.FirstReleaseDate != "2003" || q.Artist != "Band" || q.ArtistMBID == nil || e.acq.users[0] != e.anna {
		t.Errorf("album handed over %+v for %d", q, e.acq.users)
	}
	if w, _ := e.svc.Get(ctx, e.anna, free.ID); !w.CanFetch || w.QueuedAlbums != 1 || w.Counts.Queued != 2 {
		t.Errorf("summary %+v", w)
	}
	if w, _ := e.svc.Get(ctx, e.anna, off.ID); !w.CanFetch || w.FetchMissing || w.MissingAlbums != 1 {
		t.Errorf("summary with the switch off %+v", w)
	}

	// Turning the switch on afterwards loads the album.
	on := true
	if err := e.svc.Update(ctx, e.anna, off.ID, nil, &on); err != nil {
		t.Fatal(err)
	}
	e.svc.RunOnce(ctx)
	if got(off.ID) != "queued" || len(e.acq.queued) != 2 {
		t.Errorf("switch on: %s, %v", got(off.ID), queued())
	}

	// An album somebody wishes for (a limited person's request was approved) puts their songs on the way, and off again when the wish goes.
	if _, err := e.pool.Exec(ctx, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, requested_by) VALUES ($1, 'Album B', 'Band', $2)`, rgN(1), e.bob); err != nil {
		t.Fatal(err)
	}
	e.svc.RunOnce(ctx)
	if got(limited.ID) != "queued,missing" {
		t.Errorf("wished: %s", got(limited.ID))
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM wanted_albums WHERE release_group_mbid = $1`, rgN(1)); err != nil {
		t.Fatal(err)
	}
	e.svc.RunOnce(ctx)
	if got(limited.ID) != "missing,missing" || len(e.acq.queued) != 2 {
		t.Errorf("wish gone: %s", got(limited.ID))
	}
}

func TestAutoFetchIsCapped(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.acq.can[e.anna] = true
	const n = MaxQueuedAlbums + 10
	var tracks []SourceTrack
	for i := 0; i < n; i++ {
		title := fmt.Sprintf("Cap Song %d", i)
		tracks = append(tracks, st(title, "Band", 200))
		e.mb.answers = append(e.mb.answers, mbAnswer{`"` + title + `"`,
			recordings(recording(fmt.Sprintf("dddddddd-0000-4000-8000-%012d", i), title, "Band", 200000, rgN(i+1)+"|Album "+fmt.Sprint(i)+"||Album|2001"))})
	}
	imp := e.create(e.anna, Source{Name: "Big", Tracks: tracks}, CreateOptions{FetchMissing: true})
	e.run()
	imp, _ = e.svc.Get(ctx, e.anna, imp.ID)
	if imp.QueuedAlbums != MaxQueuedAlbums || imp.MissingAlbums != 10 || len(e.acq.queued) != MaxQueuedAlbums {
		t.Fatalf("queued %d missing %d handed over %d", imp.QueuedAlbums, imp.MissingAlbums, len(e.acq.queued))
	}
	// The first songs of the list come first.
	if e.acq.queued[0].Title != "Album 0" {
		t.Errorf("first album %q", e.acq.queued[0].Title)
	}
	// Five albums arrive; five more are loaded.
	for i := 0; i < 5; i++ {
		e.song("Band", fmt.Sprintf("Cap Song %d", i), fmt.Sprintf("Album %d", i), 200000, rgN(i+1), "")
	}
	e.svc.RunOnce(ctx)
	imp, _ = e.svc.Get(ctx, e.anna, imp.ID)
	if imp.Counts.Matched != 5 || imp.QueuedAlbums != MaxQueuedAlbums || imp.MissingAlbums != 5 || len(e.acq.queued) != MaxQueuedAlbums+5 {
		t.Errorf("after arrivals: %+v queued %d", imp, len(e.acq.queued))
	}
}

func TestPlaceSongs(t *testing.T) {
	rows := func(spec string) []placeRow {
		var out []placeRow
		for i, c := range strings.Fields(spec) {
			if c == "-" { // not a matched song
				continue
			}
			ins := !strings.HasPrefix(c, "+")
			out = append(out, placeRow{Position: i, Song: int64(strings.TrimPrefix(c, "+")[0]), Inserted: ins})
		}
		return out
	}
	str := func(l []int64) string {
		var b strings.Builder
		for _, x := range l {
			b.WriteByte(byte(x))
		}
		return b.String()
	}
	cur := func(s string) []int64 {
		var l []int64
		for _, c := range s {
			l = append(l, int64(c))
		}
		return l
	}
	for _, c := range []struct{ name, spec, cur, want string }{
		{"in the middle", "A +B C +D E", "ACE", "ABCDE"},
		{"missing first", "+A B", "B", "AB"},
		{"missing last", "A +B", "A", "AB"},
		{"two in a row", "A +B +C D", "AD", "ABCD"},
		{"after the nearest earlier source song", "A B +C", "BA", "BCA"},
		{"nothing there yet", "+A +B", "", "AB"},
		{"an earlier one removed by hand", "A B +C D", "AD", "ACD"}, // B isn't in the list: A is the anchor
		{"all earlier ones removed", "A B +C D", "D", "CD"},         // before the next one that is there
		{"anchors gone", "A +B", "Z", "ZB"},                         // none of the source songs is there: at the end
		{"the person's own songs stay", "A +B C", "AXC", "ABXC"},
	} {
		got, placed := placeSongs(cur(c.cur), rows(c.spec))
		if str(got) != c.want {
			t.Errorf("%s: %s, want %s", c.name, str(got), c.want)
		}
		if n := strings.Count(c.spec, "+"); len(placed) != n {
			t.Errorf("%s: placed %v", c.name, placed)
		}
	}
}

func TestArrivalsAreInsertedAtTheirPlace(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.acq.can[e.anna] = true
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	c := e.song("Band", "Song C", "Album A", 200000, "", "")
	eSong := e.song("Band", "Song E", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{
		{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))},
		{`"Song D"`, recordings(recording(recC, "Song D", "Band", 200000, rgTwo+"|Album D||Album|2002"))},
	}
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{
		st("Song A", "Band", 200), st("Song B", "Band", 200), st("Song C", "Band", 200), st("Song D", "Band", 200), st("Song E", "Band", 200),
	}}, CreateOptions{FetchMissing: true})
	e.run()
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, c, eSong}) {
		t.Fatalf("before: %v", got)
	}
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,queued,matched,queued,matched" {
		t.Fatalf("statuses %s", got)
	}

	// Album D arrives first (the order of arrival is not the order of the list).
	d := e.song("Band", "Song D", "Album D", 200000, rgTwo, "")
	e.svc.RunOnce(ctx)
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, c, d, eSong}) {
		t.Fatalf("D arrived: %v", e.titlesOf(got))
	}
	b := e.song("Band", "Song B", "Album B", 200000, rgOne, "")
	e.svc.RunOnce(ctx)
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, b, c, d, eSong}) {
		t.Fatalf("B arrived: %v", e.titlesOf(got))
	}
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,matched,matched,matched,matched" {
		t.Errorf("statuses %s", got)
	}
	// Nothing is added twice.
	e.svc.RunOnce(ctx)
	e.svc.LibraryChanged()
	e.svc.RunOnce(ctx)
	if got := e.songs(imp.PlaylistID); len(got) != 5 {
		t.Errorf("again: %v", e.titlesOf(got))
	}
	imp, _ = e.svc.Get(ctx, e.anna, imp.ID)
	if imp.Counts.Matched != 5 || imp.Working || imp.QueuedAlbums != 0 {
		t.Errorf("summary %+v", imp)
	}
}

func TestArrivalFirstAndLast(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{
		{`"Song X"`, recordings(recording(recB, "Song X", "Band", 200000, rgOne+"|Album X||Album|2001"))},
		{`"Song Y"`, recordings(recording(recC, "Song Y", "Band", 200000, rgTwo+"|Album Y||Album|2002"))},
	}
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song X", "Band", 200), st("Song A", "Band", 200), st("Song Y", "Band", 200)}}, CreateOptions{})
	e.run()
	y := e.song("Band", "Song Y", "Album Y", 200000, rgTwo, "")
	x := e.song("Band", "Song X", "Album X", 200000, rgOne, "")
	e.svc.RunOnce(ctx)
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{x, a, y}) {
		t.Errorf("%v", e.titlesOf(got))
	}
}

func TestSongsTheAlbumLacksAndSongsRemovedByHand(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.acq.can[e.anna] = true
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{
		{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))},
		{`"Song Q"`, recordings(recording(recC, "Song Q", "Band", 200000, rgOne+"|Album B||Album|2001"))},
	}
	e.prov.set(Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200), st("Song B", "Band", 200), st("Song Q", "Band", 200)}}, nil)
	imp, err := e.svc.Create(ctx, e.anna, "fake:l", CreateOptions{Sync: true, FetchMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	e.run()
	// The album arrives, without song Q (another edition); song B is there.
	b := e.song("Band", "Song B", "Album B", 200000, rgOne, "")
	e.svc.RunOnce(ctx)
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,matched,not_found" {
		t.Fatalf("statuses %s", got)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, b}) {
		t.Fatalf("%v", got)
	}
	// The person takes song B out. The next read of the source notes it and never puts it back.
	if err := e.pl.RemoveSong(ctx, e.anna, imp.PlaylistID, 1, b); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	if w, _ := e.svc.Get(ctx, e.anna, imp.ID); !w.Working {
		t.Error("sync was asked for: working")
	}
	e.svc.RunOnce(ctx)
	e.svc.LibraryChanged()
	e.svc.RunOnce(ctx)
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,removed,not_found" {
		t.Errorf("statuses %s", got)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a}) {
		t.Errorf("removed song came back: %v", got)
	}
	if w, _ := e.svc.Get(ctx, e.anna, imp.ID); w.Working || w.Counts.Removed != 1 {
		t.Errorf("summary %+v", w)
	}
}

func TestSyncAppendsNewSongs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	c := e.song("Band", "Song C", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{{`"Song D"`, recordings(recording(recB, "Song D", "Band", 200000, rgOne+"|Album D||Album|2001"))}}
	l1 := []SourceTrack{st("Song A", "Band", 200), st("Song B", "Band", 200)}
	imp := e.create(e.anna, Source{Name: "L", Tracks: l1}, CreateOptions{Sync: true})
	e.run()
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,not_found" {
		t.Fatal(got)
	}
	// Not due yet: the source is not read.
	e.prov.set(Source{Name: "L2", Tracks: append(slices.Clone(l1), st("Song C", "Band", 200))}, nil)
	e.svc.RunOnce(ctx)
	if got := len(e.statuses(imp.ID)); got != 2 {
		t.Fatalf("read before it was due: %d rows", got)
	}
	// A day later it is read: Song C is new and in the library, Song D is new and has to be looked up. Song B stays one row.
	*e.clock = e.clock.Add(25 * time.Hour)
	e.prov.set(Source{Name: "L2", ImageURL: "https://example.org/new.jpg", Tracks: append(slices.Clone(l1), st("Song C", "Band", 200), st("Song D", "Band", 200))}, nil)
	e.run()
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,not_found,matched,missing" {
		t.Fatalf("statuses %s", got)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, c}) {
		t.Errorf("playlist %v", e.titlesOf(got))
	}
	w, _ := e.svc.Get(ctx, e.anna, imp.ID)
	if w.SourceName != "L2" || w.ImageURL != "https://example.org/new.jpg" || w.LastSyncedAt == nil || !w.LastSyncedAt.Equal(*e.clock) || w.LastError != "" {
		t.Errorf("import %+v", w)
	}
	// Reading again finds nothing new, and the person's own additions stay.
	own := e.song("Other", "Own Song", "Own", 100000, "", "")
	if err := e.pl.AddSongs(ctx, e.anna, imp.PlaylistID, []int64{own}, nil, false); err != nil {
		t.Fatal(err)
	}
	*e.clock = e.clock.Add(25 * time.Hour)
	e.svc.RunOnce(ctx)
	if got := len(e.statuses(imp.ID)); got != 4 {
		t.Errorf("rows after a read without news: %d", got)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{a, c, own}) {
		t.Errorf("playlist %v", e.titlesOf(got))
	}

	// A failing read is recorded and tried again after two hours.
	e.prov.set(Source{}, ErrNotFound)
	*e.clock = e.clock.Add(25 * time.Hour)
	e.svc.RunOnce(ctx)
	if w, _ = e.svc.Get(ctx, e.anna, imp.ID); w.LastError != "playlist_not_found" {
		t.Errorf("last error %q", w.LastError)
	}
	e.prov.set(Source{Name: "L3", Tracks: append(slices.Clone(l1), st("Song C", "Band", 200), st("Song D", "Band", 200), st("Song E", "Band", 200))}, nil)
	*e.clock = e.clock.Add(time.Hour)
	e.svc.RunOnce(ctx)
	if got := len(e.statuses(imp.ID)); got != 4 {
		t.Errorf("tried again too early: %d rows", got)
	}
	*e.clock = e.clock.Add(61 * time.Minute)
	e.run()
	if w, _ = e.svc.Get(ctx, e.anna, imp.ID); w.LastError != "" || w.Total != 5 {
		t.Errorf("after the retry %+v", w)
	}
}

func TestSyncOnlyWhenSwitchedOnOrAsked(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200)}}, CreateOptions{Sync: false})
	*e.clock = e.clock.Add(48 * time.Hour)
	e.prov.set(Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200), st("Song B", "Band", 200)}}, nil)
	e.run()
	if got := len(e.statuses(imp.ID)); got != 1 {
		t.Fatalf("a list without sync was read: %d", got)
	}
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.run()
	if got := len(e.statuses(imp.ID)); got != 2 {
		t.Errorf("asked for: %d", got)
	}
	if w, _ := e.svc.Get(ctx, e.anna, imp.ID); w.Working || w.Sync {
		t.Errorf("%+v", w)
	}
	on := true
	if err := e.svc.Update(ctx, e.anna, imp.ID, &on, nil); err != nil {
		t.Fatal(err)
	}
	if w, _ := e.svc.Get(ctx, e.anna, imp.ID); !w.Sync || w.FetchMissing {
		t.Errorf("%+v", w)
	}
}

func TestFileImport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	s := e.song("Ed Sheeran", "Shape of You", "÷", 233713, "", "")
	csv := strings.NewReader(string(fixture(t, "exportify.csv")))
	imp, err := e.svc.CreateFromFile(ctx, e.anna, csv, "My Spotify List.csv", CreateOptions{Sync: true, FetchMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Provider != "file" || imp.Sync || imp.SourceName != "My Spotify List" || imp.Counts.Matched != 1 || imp.Counts.Pending != 1 {
		t.Errorf("%+v", imp)
	}
	if got := e.songs(imp.PlaylistID); !slices.Equal(got, []int64{s}) {
		t.Errorf("%v", got)
	}
	on := true
	if err := e.svc.Update(ctx, e.anna, imp.ID, &on, nil); !errors.Is(err, ErrNoSync) {
		t.Errorf("sync on a file: %v", err)
	}
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); !errors.Is(err, ErrNoSync) {
		t.Errorf("sync of a file: %v", err)
	}
	if _, err := e.svc.CreateFromFile(ctx, e.anna, strings.NewReader("a,b\n1,2\n"), "x.csv", CreateOptions{}); !errors.Is(err, ErrBadFile) {
		t.Errorf("bad file: %v", err)
	}
}

func TestOfflineAndMusicBrainzDown(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mb.status = 503
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song X", "Band", 200)}}, CreateOptions{})
	// MusicBrainz is down: the song waits and the job rests for a while.
	for i := 1; i < maxAttempts; i++ {
		if wait := e.svc.RunOnce(ctx); wait != mbDownWait {
			t.Errorf("wait %v", wait)
		}
		if got := e.statuses(imp.ID)[0]; got != "pending" {
			t.Fatalf("round %d: %s", i, got)
		}
	}
	e.svc.RunOnce(ctx)
	if got := e.statuses(imp.ID)[0]; got != "not_found" {
		t.Errorf("after %d failures: %s", maxAttempts, got)
	}

	// Online off: songs the library lacks are not found at once.
	e.svc.online = false
	imp = e.create(e.anna, Source{Name: "L2", Tracks: []SourceTrack{st("Song X", "Band", 200)}}, CreateOptions{})
	if got := e.statuses(imp.ID)[0]; got != "not_found" {
		t.Errorf("offline: %s", got)
	}
	if w, _ := e.svc.Get(ctx, e.anna, imp.ID); w.Working {
		t.Error("offline import is working")
	}
}

func TestOwnershipAndCascade(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song X", "Band", 200)}}, CreateOptions{})
	yes := true
	for name, err := range map[string]error{
		"get":    func() error { _, err := e.svc.Get(ctx, e.bob, imp.ID); return err }(),
		"tracks": func() error { _, err := e.svc.Tracks(ctx, e.bob, imp.ID, "", 10, 0); return err }(),
		"update": e.svc.Update(ctx, e.bob, imp.ID, &yes, nil),
		"sync":   e.svc.RequestSync(ctx, e.bob, imp.ID),
		"detach": e.svc.Detach(ctx, e.bob, imp.ID),
		"byList": func() error { _, err := e.svc.ForPlaylist(ctx, e.bob, imp.PlaylistID); return err }(),
	} {
		if !errors.Is(err, library.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if l, err := e.svc.List(ctx, e.bob); err != nil || len(l) != 0 {
		t.Errorf("bob's list: %v %v", l, err)
	}
	if l, err := e.svc.List(ctx, e.anna); err != nil || len(l) != 1 {
		t.Errorf("anna's list: %v %v", l, err)
	}
	if _, err := e.svc.Tracks(ctx, e.anna, imp.ID, "nonsense", 10, 0); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("bad status: %v", err)
	}
	// Forgetting the import keeps the playlist; deleting the playlist removes the import.
	if err := e.svc.Detach(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Get(ctx, e.anna, imp.PlaylistID); err != nil {
		t.Error("playlist went with the import")
	}
	imp = e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song X", "Band", 200)}}, CreateOptions{})
	if err := e.pl.Delete(ctx, e.anna, imp.PlaylistID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM playlist_imports) + (SELECT count(*) FROM playlist_import_tracks)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows left: %d %v", n, err)
	}
	// Errors of the provider reach the caller, and nothing is left behind.
	if _, err := e.svc.Create(ctx, e.anna, "https://nowhere.example/x", CreateOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unsupported: %v", err)
	}
	e.prov.set(Source{}, ErrRateLimited)
	if _, err := e.svc.Create(ctx, e.anna, "fake:x", CreateOptions{}); !errors.Is(err, ErrRateLimited) {
		t.Errorf("rate limited: %v", err)
	}
	e.prov.set(Source{Name: "Empty"}, nil)
	if _, err := e.svc.Create(ctx, e.anna, "fake:x", CreateOptions{}); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty: %v", err)
	}
	if l, _ := e.pl.List(ctx, e.anna); len(l) != 1 { // the detached one
		t.Errorf("playlists left behind: %d", len(l))
	}
	pv, err := e.svc.Preview(ctx, 0, "fake:x")
	if err != nil || pv.Provider != "fake" {
		t.Errorf("preview %+v %v", pv, err)
	}
}

func TestRunStopsWithContext(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	e.svc.Kick()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}
