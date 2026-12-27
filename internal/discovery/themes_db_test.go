package discovery

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// themeScene is a library for theme tests: 70 metal artists (30 played, 40
// not, three tracks each), the first of them similar to an unplayed one, a
// liked track of an otherwise unplayed artist, twelve artists each of
// children's songs and pop, trap, one artist whose genre is only known from
// artist_genres and one whose weak genre doesn't count.
type themeScene struct {
	metal, played, unplayed []int64
	tr                      map[int64][]int64
	similar                 int64 // unplayed, close to the most played artist
	liked                   int64 // a liked track of an unplayed artist
	byTag, weak             int64
	kids, pop, trap         []int64
}

func newThemeScene(f *fx) themeScene {
	s := themeScene{tr: map[int64][]int64{}}
	mk := func(name, genre string, n int) int64 {
		a := f.artist(name, genre, 1990)
		s.tr[a] = f.tracks(a, name, n)
		return a
	}
	for i := range 70 {
		a := mk(fmt.Sprintf("Metal %02d", i), "Metal; Thrash Metal", 3)
		s.metal = append(s.metal, a)
		if i < 30 {
			s.played = append(s.played, a)
			for _, id := range s.tr[a] {
				f.plays(id, 1+5*max(0, 1-i)) // the first one is played most
			}
		} else {
			s.unplayed = append(s.unplayed, a)
		}
	}
	s.similar = s.unplayed[0]
	f.simArtist(s.played[0], s.similar, "listenbrainz", 1)
	s.liked = s.unplayed[1]
	f.like(s.tr[s.liked][0])

	s.byTag = mk("Tagged By Artist", "", 3)
	f.exec(`INSERT INTO artist_genres (artist_id, name, weight, source) VALUES ($1, 'heavy metal', 0.9, 'musicbrainz')`, s.byTag)
	s.weak = mk("Weakly Tagged", "Pop", 3)
	f.exec(`INSERT INTO artist_genres (artist_id, name, weight, source) VALUES ($1, 'metal', 0.3, 'lastfm')`, s.weak)

	for i := range 12 {
		s.kids = append(s.kids, mk(fmt.Sprintf("Kids %02d", i), "Kinderlieder", 3))
		s.pop = append(s.pop, mk(fmt.Sprintf("Pop %02d", i), "Pop", 3))
	}
	for i := range 10 {
		s.trap = append(s.trap, mk(fmt.Sprintf("Trap %02d", i), "Trap", 3))
	}
	f.exec(`UPDATE tracks SET duration_ms = 180000`)
	f.albumCounts()
	return s
}

// albumCounts fills albums.track_count like the scanner does after a scan.
func (f *fx) albumCounts() {
	f.t.Helper()
	f.exec(`UPDATE albums al SET track_count = (SELECT count(*) FROM tracks t WHERE t.album_id = al.id)`)
}

func (f *fx) createTheme(query, name string, rng int) ThemeDetail {
	f.t.Helper()
	d, err := f.eng.CreateTheme(context.Background(), f.user, rng, query, name, "", "en")
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *fx) playedSet() map[int64]bool {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT DISTINCT track_id FROM plays WHERE user_id = $1`, f.user)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		out[id] = true
	}
	return out
}

func (f *fx) rename(id int64, name string) (Theme, error) {
	return f.eng.UpdateTheme(context.Background(), f.user, id, ThemeChange{Name: &name}, "de")
}

func trackIDsOf(d ThemeDetail) []int64 {
	out := make([]int64, len(d.Tracks))
	for i, p := range d.Tracks {
		out[i] = p.Track.ID
	}
	return out
}

func TestPreviewTheme(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	ctx := context.Background()

	p, err := f.eng.PreviewTheme(ctx, "Metal", "de")
	if err != nil {
		t.Fatal(err)
	}
	// 70 tagged artists and the one known from artist_genres; the weak one doesn't count.
	if p.TrackCount != 71*3 || p.ArtistCount != 71 || p.Name != "Metal" || p.ThemeKey == nil || *p.ThemeKey != "metal" {
		t.Errorf("metal: %+v", p)
	}
	if len(p.Terms) < 2 || p.Terms[0].Label != "Metal" || p.Terms[0].Tracks != 210 || p.Terms[1].Label != "Thrash Metal" && p.Terms[1].Label != "Heavy Metal" {
		t.Errorf("metal terms: %+v", p.Terms)
	}

	p, err = f.eng.PreviewTheme(ctx, "kinderlieder", "de")
	if err != nil || p.TrackCount != 36 || p.Name != "Kinderlieder" {
		t.Errorf("kinderlieder: %+v %v", p, err)
	}
	if p, _ = f.eng.PreviewTheme(ctx, "kids", "en"); p.TrackCount != 36 || p.Name != "Children's songs" {
		t.Errorf("kids in English: %+v", p)
	}
	// Free text: its own name; "rap" doesn't match trap.
	p, err = f.eng.PreviewTheme(ctx, "trap", "en")
	if err != nil || p.TrackCount != 30 || p.ThemeKey == nil || *p.ThemeKey != "hiphop" {
		t.Errorf("trap: %+v %v", p, err)
	}
	// The phrase matches nothing, so its words are tried: "pop" does.
	if p, _ = f.eng.PreviewTheme(ctx, "pop  punk", "en"); p.Name != "Pop Punk" || p.ThemeKey != nil || p.TrackCount != 39 {
		t.Errorf("pop punk: %+v", p)
	}
	if p, _ = f.eng.PreviewTheme(ctx, "polka", "en"); p.TrackCount != 0 || p.ArtistCount != 0 || len(p.Terms) != 0 {
		t.Errorf("polka: %+v", p)
	}
	for _, bad := range []string{"", "   ", "!!!", string(make([]rune, 200))} {
		if _, err := f.eng.PreviewTheme(ctx, bad, "en"); !errors.Is(err, library.ErrBadRequest) {
			t.Errorf("query %q: %v", bad, err)
		}
	}
	_ = s
}

func TestThemeSuggestions(t *testing.T) {
	f := newFx(t)
	newThemeScene(f)
	list, err := f.eng.Themes(context.Background(), f.user, 2, "de")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range list.Suggestions {
		keys = append(keys, s.Key)
		if s.Name == "" || s.NameDE == "" || s.NameEN == "" {
			t.Errorf("suggestion %+v", s)
		}
	}
	if len(keys) < 5 || keys[0] != "metal" || keys[1] != "kinderlieder" || !slices.Contains(keys, "pop") || slices.Contains(keys, "jazz") {
		t.Errorf("suggestions: %v", keys)
	}
	if list.Suggestions[1].Name != "Kinderlieder" || list.Suggestions[1].NameEN != "Children's songs" {
		t.Errorf("names: %+v", list.Suggestions[1])
	}
}

func TestCreateThemeFollowsTheDiscoveryRange(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	played := f.playedSet()

	unplayed := func(d ThemeDetail) int {
		n := 0
		for _, p := range d.Tracks {
			if !played[p.Track.ID] {
				n++
			}
		}
		return n
	}
	var share [MaxRange + 1]int
	for rng := 0; rng <= MaxRange; rng++ {
		d := f.createTheme("metal", "", rng)
		share[rng] = unplayed(d)
		if d.Kind != ThemeCustom || d.Name != "Metal" || d.Query != "metal" || d.RangeUsed != rng || len(d.Tracks) != 50 || d.TrackCount != 50 ||
			d.DurationMS != 50*180000 || len(d.Albums) == 0 || len(d.Albums) > 4 || d.Palette < 0 || d.Palette >= 6 || d.RefreshedAt.IsZero() {
			t.Errorf("range %d: %+v", rng, d.Theme)
		}
		if !slices.Contains(d.Terms, "Metal") || !slices.Contains(d.Terms, "Thrash Metal") {
			t.Errorf("terms: %v", d.Terms)
		}
		perArtist, perAlbum := map[int64]int{}, map[int64]int{}
		seen := map[int64]bool{}
		for i, p := range d.Tracks {
			perArtist[p.Track.Artist.ID]++
			perAlbum[p.Track.Album.ID]++
			if seen[p.Track.ID] || i > 0 && d.Tracks[i-1].Track.Artist.ID == p.Track.Artist.ID {
				t.Errorf("range %d: track %d twice or the same artist twice in a row", rng, p.Track.ID)
			}
			seen[p.Track.ID] = true
			if p.Reason.Code == "" {
				t.Errorf("track %d has no reason", p.Track.ID)
			}
		}
		for a, n := range perArtist {
			if n > themeArtistMax {
				t.Errorf("range %d: artist %d has %d tracks", rng, a, n)
			}
		}
		// The liked track is in whatever the range; the artist known only from
		// artist_genres is eligible, the weakly tagged one is not.
		if !slices.Contains(trackIDsOf(d), s.tr[s.liked][0]) {
			t.Errorf("range %d: the liked track is missing", rng)
		}
		if perArtist[s.weak] != 0 {
			t.Errorf("range %d: the weakly tagged artist is in", rng)
		}
	}
	// 10 %, 25 %, 40 %, 55 %, 70 % of 50 tracks (plus the liked track, which counts as known).
	for rng, want := range [MaxRange + 1]int{5, 12, 20, 27, 35} {
		if share[rng] < want-4 || share[rng] > want+4 {
			t.Errorf("range %d: %d tracks never played, want about %d", rng, share[rng], want)
		}
	}
	if share[0] >= share[1] || share[1] >= share[2] || share[2] >= share[3] || share[3] >= share[4] {
		t.Errorf("the share of unplayed tracks should grow with the range: %v", share)
	}
}

func TestThemePersonalisation(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	d := f.createTheme("metal", "My metal", 2)
	if d.Name != "My metal" {
		t.Errorf("name %q", d.Name)
	}
	reasons := map[int64]Reason{}
	for _, p := range d.Tracks {
		reasons[p.Track.ID] = p.Reason
	}
	if r := reasons[s.tr[s.liked][0]]; r.Code != ReasonLiked {
		t.Errorf("liked track: %+v", r)
	}
	// Often played: the most played artist's tracks are in, as "often played".
	often := 0
	for _, id := range s.tr[s.played[0]] {
		if reasons[id].Code == ReasonOftenPlayed {
			often++
		}
	}
	if often == 0 {
		t.Errorf("no often-played track of the favourite artist: %+v", reasons)
	}
	// An unplayed artist close to the favourite comes with the artist as the reason.
	var found bool
	for _, id := range s.tr[s.similar] {
		if r, ok := reasons[id]; ok {
			found = true
			if r.Code != ReasonSimilarArtist || r.ArtistID != s.played[0] || r.ArtistName != "Metal 00" {
				t.Errorf("similar artist's track: %+v", r)
			}
		}
	}
	if !found {
		t.Error("the artist similar to the favourite is not in the playlist")
	}
	// The others say which genre matched.
	var genre bool
	for _, r := range reasons {
		if r.Code == ReasonGenre {
			genre = true
			if r.Genre != "Metal" && r.Genre != "Thrash Metal" && r.Genre != "Heavy Metal" {
				t.Errorf("genre reason %+v", r)
			}
		}
	}
	if !genre {
		t.Error("no track with a genre reason")
	}
}

func TestSkippedTracksSink(t *testing.T) {
	f := newFx(t)
	a := f.artist("Solo", "Metal", 1990)
	b := f.artist("Duo", "Metal", 1990)
	ta := f.tracks(a, "Solo", 2)
	f.tracks(b, "Duo", 2)
	f.albumCounts()
	// Only two slots for the unplayed: skipped lately, ta[0] sinks below the rest.
	f.play(ta[0], "3 days", true, "")
	f.play(ta[0], "4 days", true, "")
	d := f.createTheme("metal", "", 4)
	ids := trackIDsOf(d)
	if len(ids) != 4 || ids[len(ids)-1] != ta[0] && slices.Index(ids, ta[0]) < slices.Index(ids, ta[1]) {
		t.Errorf("order: %v (skipped track %d)", ids, ta[0])
	}
}

func TestCreateThemeErrors(t *testing.T) {
	f := newFx(t)
	newThemeScene(f)
	ctx := context.Background()
	if _, err := f.eng.CreateTheme(ctx, f.user, 2, "Polka", "", "", "en"); !errors.Is(err, ErrNoMatch) {
		t.Errorf("polka: %v", err)
	}
	if _, err := f.eng.CreateTheme(ctx, f.user, 2, "", "", "", "en"); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("empty: %v", err)
	}
	long := string(slices.Repeat([]byte("x"), 100))
	if _, err := f.eng.CreateTheme(ctx, f.user, 2, "metal", long, "", "en"); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("long name: %v", err)
	}
	var n int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM theme_playlists`).Scan(&n)
	if n != 0 {
		t.Errorf("%d playlists stored by failed requests", n)
	}
}

func TestCustomThemeLimit(t *testing.T) {
	f := newFx(t)
	a := f.artist("Solo", "Metal", 1990)
	f.tracks(a, "Solo", 6)
	for i := range MaxCustomThemes {
		if _, err := f.eng.CreateTheme(context.Background(), f.user, 2, "metal", fmt.Sprintf("Metal %d", i), "", "en"); err != nil {
			t.Fatalf("theme %d: %v", i, err)
		}
	}
	if _, err := f.eng.CreateTheme(context.Background(), f.user, 2, "metal", "One too many", "", "en"); !errors.Is(err, ErrTooManyThemes) {
		t.Errorf("31st theme: %v", err)
	}
	other := f.newUser("berta")
	if _, err := f.eng.CreateTheme(context.Background(), other, 2, "metal", "", "", "en"); err != nil {
		t.Errorf("another person: %v", err)
	}
}

func TestThemeIsMadeAnewEachDay(t *testing.T) {
	f := newFx(t)
	newThemeScene(f)
	f.eng.SetJitter(rand.Float64)
	ctx := context.Background()
	d := f.createTheme("metal", "", 2)

	// Same day, same range: the same playlist.
	again, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 2, "en")
	if err != nil || !slices.Equal(trackIDsOf(again), trackIDsOf(d)) || !again.RefreshedAt.Equal(d.RefreshedAt) {
		t.Fatalf("same day: %v", err)
	}
	// Another range: new tracks, same ID.
	other, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 4, "en")
	if err != nil || other.ID != d.ID || other.RangeUsed != 4 || slices.Equal(trackIDsOf(other), trackIDsOf(d)) {
		t.Errorf("range change: %+v %v", other.Theme, err)
	}
	// The next day: new tracks, same ID and name.
	f.eng.SetClock(func() time.Time { return time.Now().Add(30 * time.Hour) })
	next, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 4, "en")
	if err != nil || next.ID != d.ID || !next.RefreshedAt.After(other.RefreshedAt) || slices.Equal(trackIDsOf(next), trackIDsOf(other)) {
		t.Errorf("next day: %v", err)
	}
	// Refresh now.
	r, err := f.eng.RefreshTheme(ctx, f.user, d.ID, 4, "en")
	if err != nil || r.ID != d.ID || slices.Equal(trackIDsOf(r), trackIDsOf(next)) {
		t.Errorf("refresh: %v", err)
	}
	if len(r.Tracks) != 50 {
		t.Errorf("%d tracks", len(r.Tracks))
	}
}

func TestThemePicksUpNewTracks(t *testing.T) {
	f := newFx(t)
	a := f.artist("Old Metal", "Metal", 1990)
	f.tracks(a, "Old", 4)
	d := f.createTheme("metal", "", 2)
	if len(d.Tracks) != 4 {
		t.Fatalf("%d tracks", len(d.Tracks))
	}
	b := f.artist("New Metal", "Metal", 1990)
	f.tracks(b, "New", 3)
	r, err := f.eng.RefreshTheme(context.Background(), f.user, d.ID, 2, "en")
	if err != nil || len(r.Tracks) != 7 {
		t.Errorf("refresh: %d tracks %v", len(r.Tracks), err)
	}
	// If everything disappears the playlist keeps what it has.
	f.exec(`DELETE FROM albums WHERE genre = 'Metal' AND false`)
	f.exec(`UPDATE albums SET genre = 'Polka'`)
	r, err = f.eng.RefreshTheme(context.Background(), f.user, d.ID, 2, "en")
	if err != nil || len(r.Tracks) != 7 {
		t.Errorf("nothing matches any more: %d tracks %v", len(r.Tracks), err)
	}
}

func TestThemeTitleKeywords(t *testing.T) {
	f := newFx(t)
	f.tracks(f.artist("Pop Star", "Pop", 2001), "Jingle Bell Rock", 3)
	f.tracks(f.artist("Another Star", "Pop", 2001), "Santa Claus Is Coming", 2)
	f.tracks(f.artist("Third Star", "Pop", 2001), "Weihnachtsmann", 1)
	s := f.artist("Santana", "Rock", 1970)
	f.tracks(s, "Santana", 4)
	x := f.artist("Holiday Records", "Christmas", 2005)
	f.tracks(x, "Winter", 2)
	f.tracks(f.artist("Other", "Jazz", 1960), "Other", 5)
	f.albumCounts()

	p, err := f.eng.PreviewTheme(context.Background(), "Weihnachten", "de")
	if err != nil || p.TrackCount != 8 || p.Name != "Weihnachten" {
		t.Errorf("preview: %+v %v", p, err)
	}
	d := f.createTheme("christmas", "", 2)
	if len(d.Tracks) != 8 {
		t.Errorf("%d tracks", len(d.Tracks))
	}
	for _, p := range d.Tracks {
		if p.Track.Artist.Name == "Santana" || p.Track.Artist.Name == "Other" {
			t.Errorf("%s is no Christmas song", p.Track.Title)
		}
	}
}

func TestThemeDecade(t *testing.T) {
	f := newFx(t)
	for i := range 4 {
		f.tracks(f.artist(fmt.Sprintf("Eighties %d", i), "Pop", 1980+i), "Eighties", 3)
		f.tracks(f.artist(fmt.Sprintf("Nineties %d", i), "Pop", 1990+i), "Nineties", 3)
	}
	p, err := f.eng.PreviewTheme(context.Background(), "80er", "de")
	if err != nil || p.TrackCount != 12 || len(p.Terms) != 1 || p.Terms[0].Label != "1980s" {
		t.Errorf("80er: %+v %v", p, err)
	}
	d := f.createTheme("90s", "", 2)
	if len(d.Tracks) != 12 || d.Name != "The 90s" {
		t.Errorf("90s: %d tracks, name %q", len(d.Tracks), d.Name)
	}
}

func TestForYouThemes(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	ctx := context.Background()

	list, err := f.eng.Themes(ctx, f.user, 2, "de")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]Theme{}
	for _, th := range list.ForYou {
		names[th.Name] = th
		if th.Kind != ThemeGenre || th.TrackCount < minGenreTheme || th.TrackCount > themeSize || len(th.Albums) == 0 || len(th.Terms) == 0 {
			t.Errorf("for you: %+v", th)
		}
	}
	// The person listens to metal: it comes first. Kinderlieder and Pop are big enough.
	if len(list.ForYou) < 3 || list.ForYou[0].Name != "Metal" || names["Kinderlieder"].ID == 0 || names["Pop"].ID == 0 {
		t.Fatalf("for you: %v", names)
	}
	if len(list.ForYou) > maxForYou || len(list.Mine) != 0 {
		t.Errorf("%d for you, %d mine", len(list.ForYou), len(list.Mine))
	}
	// Names follow the language, the ID stays.
	en, err := f.eng.Themes(ctx, f.user, 2, "en")
	if err != nil {
		t.Fatal(err)
	}
	var kidsEN string
	for _, th := range en.ForYou {
		if th.ID == names["Kinderlieder"].ID {
			kidsEN = th.Name
		}
	}
	if kidsEN != "Children's songs" {
		t.Errorf("English name %q", kidsEN)
	}
	// Within the day nothing changes; the next day the playlists are made anew but keep their IDs.
	f.eng.SetClock(func() time.Time { return time.Now().Add(30 * time.Hour) })
	next, err := f.eng.Themes(ctx, f.user, 2, "de")
	if err != nil || len(next.ForYou) != len(list.ForYou) {
		t.Fatalf("next day: %v", err)
	}
	for i, th := range next.ForYou {
		if th.ID != list.ForYou[i].ID || !th.RefreshedAt.After(list.ForYou[i].RefreshedAt) {
			t.Errorf("next day %d: %+v", i, th)
		}
	}

	// They can't be renamed or removed, but kept.
	kids := names["Kinderlieder"].ID
	if err := f.eng.DeleteTheme(ctx, f.user, kids); !errors.Is(err, ErrThemeFixed) {
		t.Errorf("delete: %v", err)
	}
	if _, err := f.rename(kids, "x"); !errors.Is(err, ErrThemeFixed) {
		t.Errorf("rename: %v", err)
	}
	kept, err := f.eng.KeepTheme(ctx, f.user, kids, "de")
	if err != nil || kept.Kind != ThemeCustom || kept.Name != "Kinderlieder" || kept.ID == kids || kept.TrackCount == 0 {
		t.Fatalf("keep: %+v %v", kept, err)
	}
	if _, err := f.eng.KeepTheme(ctx, f.user, kept.ID, "de"); !errors.Is(err, ErrThemeFixed) {
		t.Errorf("keep a custom theme: %v", err)
	}
	// A kept theme survives the next regeneration of the ready-made ones.
	if _, err := f.eng.Themes(ctx, f.user, 4, "de"); err != nil {
		t.Fatal(err)
	}
	both, err := f.eng.Themes(ctx, f.user, 4, "de")
	if err != nil || len(both.Mine) != 1 || both.Mine[0].ID != kept.ID {
		t.Errorf("mine: %+v %v", both.Mine, err)
	}
	for _, th := range both.ForYou {
		if th.RangeUsed != 4 {
			t.Errorf("range of %s is %d", th.Name, th.RangeUsed)
		}
	}

	// Other people don't see or open them.
	other := f.newUser("berta")
	if _, err := f.eng.ThemeDetail(ctx, other, kept.ID, 2, "en"); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("berta opens anna's theme: %v", err)
	}
	if err := f.eng.DeleteTheme(ctx, other, kept.ID); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("berta deletes: %v", err)
	}
	ol, err := f.eng.Themes(ctx, other, 2, "en")
	if err != nil || len(ol.Mine) != 0 || len(ol.ForYou) == 0 {
		t.Errorf("berta: %d mine, %d for you, %v", len(ol.Mine), len(ol.ForYou), err)
	}
	for _, th := range ol.ForYou {
		if th.ID == kids {
			t.Error("berta shares anna's playlist")
		}
	}
	_ = s
}

func TestForYouWithTagsOfLibraryOnly(t *testing.T) {
	// A genre that no catalogue theme covers gets a playlist named after the tag.
	f := newFx(t)
	for i := range 10 {
		f.tracks(f.artist(fmt.Sprintf("Gaze %d", i), "Dream Gaze", 2010), "Gaze", 3)
	}
	f.albumCounts()
	list, err := f.eng.Themes(context.Background(), f.user, 2, "en")
	if err != nil || len(list.ForYou) != 1 || list.ForYou[0].Name != "Dream Gaze" || list.ForYou[0].Query != "dream gaze" {
		t.Fatalf("%+v %v", list.ForYou, err)
	}
	// An empty library, or tags too few for a playlist: nothing, and no error.
	g := newFx(t)
	g.tracks(g.artist("Few", "Metal", 1990), "Few", 5)
	g.albumCounts()
	list, err = g.eng.Themes(context.Background(), g.user, 2, "en")
	if err != nil || len(list.ForYou) != 0 || list.ForYou == nil || list.Mine == nil || list.Suggestions == nil {
		t.Errorf("%+v %v", list, err)
	}
}

func TestRenameDeleteAndSnapshot(t *testing.T) {
	f := newFx(t)
	newThemeScene(f)
	ctx := context.Background()
	d := f.createTheme("kinderlieder", "", 2)
	if d.Name != "Children's songs" {
		t.Errorf("default name %q", d.Name)
	}
	th, err := f.rename(d.ID, "  Für die Kleinen ")
	if err != nil || th.Name != "Für die Kleinen" {
		t.Errorf("rename: %+v %v", th, err)
	}
	if _, err := f.rename(d.ID, "  "); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("empty name: %v", err)
	}
	name, ids, err := f.eng.ThemeSnapshot(ctx, f.user, d.ID, "de")
	if err != nil || name != "Für die Kleinen" || !slices.Equal(ids, trackIDsOf(d)) {
		t.Errorf("snapshot: %q %d tracks %v", name, len(ids), err)
	}
	if err := f.eng.DeleteTheme(ctx, f.user, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 2, "de"); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("deleted theme: %v", err)
	}
	var n int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM theme_tracks`).Scan(&n)
	if n != 0 {
		t.Errorf("%d theme tracks left", n)
	}
}

func TestPregenerateThemes(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	ctx := context.Background()
	d := f.createTheme("metal", "", 2)
	f.play(s.tr[s.played[0]][0], "1 day", false, "") // the scene's plays are older than 14 days
	f.eng.SetClock(func() time.Time { return time.Now().Add(30 * time.Hour) })
	if n, err := f.eng.PregenerateThemes(ctx); err != nil || n != 1 {
		t.Fatalf("pregenerate: %d %v", n, err)
	}
	var forYou int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM theme_playlists WHERE kind = 'genre'`).Scan(&forYou)
	if forYou == 0 {
		t.Error("no ready-made playlists made")
	}
	got, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 2, "en")
	if err != nil || !got.RefreshedAt.After(d.RefreshedAt.Add(time.Hour)) {
		t.Errorf("custom theme not renewed: %v %v", got.RefreshedAt, err)
	}
	// Somebody who never listened is left alone.
	f.newUser("berta")
	if n, _ := f.eng.PregenerateThemes(ctx); n != 1 {
		t.Errorf("handled %d people", n)
	}
}

func TestThemeIconChoice(t *testing.T) {
	f := newFx(t)
	newThemeScene(f)
	ctx := context.Background()

	d, err := f.eng.CreateTheme(ctx, f.user, 2, "metal", "Loud", "skull", "en")
	if err != nil || d.Icon != "skull" || d.IconAuto != "hand-metal" || !d.IconChosen {
		t.Fatalf("create: %+v %v", d.Theme, err)
	}
	if _, err := f.eng.CreateTheme(ctx, f.user, 2, "metal", "", "unicorn", "en"); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("unknown icon: %v", err)
	}
	auto := f.createTheme("kinderlieder", "", 2)
	if auto.Icon != "baby" || auto.IconAuto != "baby" || auto.IconChosen {
		t.Errorf("automatic: %+v", auto.Theme)
	}

	// The choice survives a refresh and the daily rebuild.
	if got, err := f.eng.RefreshTheme(ctx, f.user, d.ID, 2, "en"); err != nil || got.Icon != "skull" || !got.IconChosen {
		t.Errorf("refresh: %+v %v", got.Theme, err)
	}
	f.play(d.Tracks[0].Track.ID, "1 day", false, "")
	f.eng.SetClock(func() time.Time { return time.Now().Add(30 * time.Hour) })
	if _, err := f.eng.PregenerateThemes(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 4, "en"); err != nil || got.Icon != "skull" || !got.IconChosen {
		t.Errorf("rebuild: %+v %v", got.Theme, err)
	}

	update := func(change ThemeChange) (Theme, error) {
		return f.eng.UpdateTheme(ctx, f.user, d.ID, change, "en")
	}
	str := func(s string) *string { return &s }
	if th, err := update(ThemeChange{Icon: str("flame")}); err != nil || th.Icon != "flame" || th.Name != "Loud" {
		t.Errorf("icon only: %+v %v", th, err)
	}
	if th, err := update(ThemeChange{Name: str("Louder")}); err != nil || th.Icon != "flame" || th.Name != "Louder" {
		t.Errorf("name only: %+v %v", th, err)
	}
	// Nothing is written when one of the values is wrong.
	for _, c := range []ThemeChange{{}, {Name: str("Broken"), Icon: str("unicorn")}, {Name: str(" "), Icon: str("sun")}} {
		if _, err := update(c); !errors.Is(err, library.ErrBadRequest) {
			t.Errorf("invalid change: %v", err)
		}
	}
	if th, err := f.eng.oneTheme(ctx, f.user, d.ID, "en"); err != nil || th.Icon != "flame" || th.Name != "Louder" {
		t.Errorf("after invalid changes: %+v %v", th, err)
	}
	// A stored icon that is no longer offered falls back to the fitting one.
	f.exec(`UPDATE theme_playlists SET icon = 'gone' WHERE id = $1`, d.ID)
	if th, err := f.eng.oneTheme(ctx, f.user, d.ID, "en"); err != nil || th.Icon != "hand-metal" || !th.IconChosen {
		t.Errorf("unknown stored icon: %+v %v", th, err)
	}
	if th, err := update(ThemeChange{Icon: str("")}); err != nil || th.Icon != "hand-metal" || th.IconChosen {
		t.Errorf("reset: %+v %v", th, err)
	}
}
