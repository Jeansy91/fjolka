package artistinfo

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type env struct {
	*fakes
	pool *pgxpool.Pool
	svc  *Service
	dir  string
}

func newEnv(t *testing.T, key string) *env {
	t.Helper()
	pool := testdb.New(t)
	f := newFakes(t)
	dir := filepath.Join(t.TempDir(), "artists")
	svc := New(Options{
		Pool: pool, Dir: dir, Online: true, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		MB:     musicbrainz.New(musicbrainz.Options{BaseURL: f.URL + "/mb", Version: "test", Backoff: time.Millisecond}),
		Wiki:   newTestWiki(f),
		Fanart: artwork.NewFanart(f.URL+"/fanart", key, "test"),
	})
	return &env{fakes: f, pool: pool, svc: svc, dir: dir}
}

// artist inserts an artist with one album unless noAlbum; mbid may be empty.
func (e *env) artist(t *testing.T, name, mbid string, noAlbum bool) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key, mbid) VALUES ($1, lower($1), lower($1), lower($1), nullif($2, '')::uuid)
		RETURNING id`, name, mbid).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if !noAlbum {
		if _, err := e.pool.Exec(ctx, `INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ($1, $2, $1, $1, $1)`, name+" album", id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

type stored struct {
	Found                         bool
	QID, BioDE, BioEN, WPDE, WPEN *string
	Website, Source, Path, URL    *string
	Credit, Background            *string
	Rev                           int
	Checked                       time.Time
}

func (e *env) info(t *testing.T, id int64) stored {
	t.Helper()
	var s stored
	err := e.pool.QueryRow(context.Background(), `
		SELECT wikidata_qid, bio_de, bio_en, wikipedia_de_url, wikipedia_en_url, website, image_source, image_path, image_url,
		       image_credit_url, image_rev, background_url, checked_at FROM artist_info WHERE artist_id = $1`, id).
		Scan(&s.QID, &s.BioDE, &s.BioEN, &s.WPDE, &s.WPEN, &s.Website, &s.Source, &s.Path, &s.URL, &s.Credit, &s.Rev, &s.Background, &s.Checked)
	s.Found = err == nil
	return s
}

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func (e *env) run(t *testing.T) error {
	t.Helper()
	return e.svc.Run(context.Background())
}

func TestJobStoresBioAndWikipediaImage(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	in := e.info(t, id)
	if !in.Found || str(in.QID) != "Q42455" || !strings.HasPrefix(str(in.BioDE), "Björk Guðmundsdóttir") || !strings.Contains(str(in.BioEN), "Icelandic") ||
		str(in.WPDE) != "https://de.wikipedia.org/wiki/Bj%C3%B6rk" || str(in.WPEN) != "https://en.wikipedia.org/wiki/Bj%C3%B6rk" ||
		str(in.Website) != "https://bjork.com" {
		t.Errorf("stored: %+v", in)
	}
	if str(in.Source) != "wikipedia" || in.Rev != 1 || str(in.Credit) != "https://en.wikipedia.org/wiki/Bj%C3%B6rk" ||
		!strings.HasSuffix(str(in.Path), ".png") || in.Background != nil {
		t.Errorf("image: %+v", in)
	}
	if _, err := os.Stat(e.svc.File(str(in.Path))); err != nil {
		t.Errorf("picture not stored: %v", err)
	}
	if e.count("/fanart/") != 0 {
		t.Error("fanart.tv asked without a key")
	}

	st, err := e.svc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Artists != (Counts{Eligible: 1, WithBio: 1, WithImage: 1}) || st.Processed != 1 || st.Bios != 1 || st.Images != 1 || st.Running || st.FinishedAt == nil {
		t.Errorf("status: %+v", st)
	}

	// Nothing is due for 90 days: a second run asks nobody.
	before := e.count("/")
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if e.count("/") != before {
		t.Errorf("second run made %d requests", e.count("/")-before)
	}

	// After the recheck time the artist is looked at again; the unchanged picture stays (same revision).
	if _, err := e.pool.Exec(context.Background(), `UPDATE artist_info SET checked_at = now() - interval '91 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	again := e.info(t, id)
	if again.Rev != 1 || str(again.Path) != str(in.Path) || !again.Checked.After(in.Checked) || e.count("/img/") != 1 {
		t.Errorf("recheck: %+v, picture requests %d", again, e.count("/img/"))
	}
}

func TestJobPrefersFanartThumbAndKeepsBackground(t *testing.T) {
	e := newEnv(t, fanKey)
	e.fanart = `{"name":"Björk","mbid_id":"` + mbBjork + `",
	  "artistthumb":[{"id":"1","url":"{host}/img/fanart/a.jpg","likes":"2"},{"id":"2","url":"{host}/img/fanart/b.jpg","likes":"7"}],
	  "artistbackground":[{"id":"3","url":"{host}/img/fanart/bg.jpg","likes":"1"}]}`
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	in := e.info(t, id)
	if str(in.Source) != "fanart" || str(in.URL) != e.URL+"/img/fanart/b.jpg" || str(in.Credit) != "https://fanart.tv/artist/"+mbBjork+"/" ||
		str(in.Background) != e.URL+"/img/fanart/bg.jpg" || in.Rev != 1 {
		t.Errorf("stored: %+v", in)
	}
	if e.count("/img/thumb/") != 0 {
		t.Error("Wikipedia picture downloaded although fanart.tv had one")
	}
	if in.BioEN == nil {
		t.Error("biography missing")
	}

	// A new thumbnail at the next recheck replaces the picture and grows the revision; the background stays.
	e.fanart = `{"artistthumb":[{"id":"9","url":"{host}/img/fanart/c-new.jpg","likes":"1"}]}`
	if _, err := e.pool.Exec(context.Background(), `UPDATE artist_info SET checked_at = now() - interval '91 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if again := e.info(t, id); again.Rev != 2 || str(again.URL) != e.URL+"/img/fanart/c-new.jpg" || str(again.Background) != str(in.Background) {
		t.Errorf("new picture: %+v", again)
	}
}

func TestJobFallsBackToWikipediaWhenFanartHasNothing(t *testing.T) {
	e := newEnv(t, fanKey) // key set, fanart.tv answers 404
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if in := e.info(t, id); str(in.Source) != "wikipedia" || in.Rev != 1 {
		t.Errorf("stored: %+v", in)
	}
}

func TestJobRemembersArtistsWithoutArticles(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Nobody", mbNobody, false)
	unknown := e.artist(t, "Gone", "33333333-3333-4333-8333-333333333333", false) // MusicBrainz 404
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{id, unknown} {
		in := e.info(t, id)
		if !in.Found || in.BioDE != nil || in.BioEN != nil || in.Path != nil || in.Website != nil {
			t.Errorf("artist %d: %+v", id, in)
		}
	}
	st, _ := e.svc.Status(context.Background())
	if st.Artists.Eligible != 2 || st.Artists.Pending != 0 || st.Artists.WithBio != 0 || st.Failed != 0 {
		t.Errorf("status: %+v", st)
	}
}

func TestJobOnlyHandlesEligibleArtists(t *testing.T) {
	e := newEnv(t, "")
	e.artist(t, "No ID", "", false)
	e.artist(t, "No album", mbBjork, true)
	e.artist(t, "Various Artists", musicbrainz.VariousArtistsID, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if e.count("/") != 0 {
		t.Errorf("requests for artists that don't qualify: %v", e.hits)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM artist_info`).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows: %d %v", n, err)
	}
}

func TestJobRetriesFailuresNextRunAndGivesUp(t *testing.T) {
	e := newEnv(t, "")
	good := e.artist(t, "Björk", mbBjork, false)
	var broken []int64
	for i := range 6 {
		broken = append(broken, e.artist(t, "Broken "+string(rune('a'+i)), mbBroken, false))
	}
	err := e.run(t)
	if err == nil || !strings.Contains(err.Error(), "giving up after 5") {
		t.Fatalf("run: %v", err)
	}
	st, _ := e.svc.Status(context.Background())
	if st.Failed != 5 || st.Error == "" || st.Artists.Pending != 6 || st.Processed != 6 {
		t.Errorf("status: %+v", st)
	}
	if !e.info(t, good).Found {
		t.Error("the artist before the failures was not stored")
	}
	for _, id := range broken {
		if e.info(t, id).Found {
			t.Error("a failed artist was recorded as checked")
		}
	}

	// MusicBrainz recovers: the next run takes up exactly the failed ones.
	e.brokenFixed = true
	hits := e.count("/mb/ws/2/artist/" + mbBjork)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	for _, id := range broken {
		if !e.info(t, id).Found {
			t.Error("failed artist not retried")
		}
	}
	if e.count("/mb/ws/2/artist/"+mbBjork) != hits {
		t.Error("an artist that was done got looked up again")
	}
}

func TestJobFailureDoesNotLoseWhatWasKnown(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	first := e.info(t, id)
	stale := func() {
		if _, err := e.pool.Exec(context.Background(), `UPDATE artist_info SET checked_at = now() - interval '91 days'`); err != nil {
			t.Fatal(err)
		}
	}

	stale()
	e.wikidataFails = true
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.Status(context.Background()); st.Failed != 1 || st.Artists.Pending != 1 {
		t.Errorf("a failed recheck must stay due: %+v", st)
	}
	e.wikidataFails = false

	// The English article is gone (or only a disambiguation page now): what was stored stays.
	e.summaryOverride = `{"type":"disambiguation","title":"Björk","extract":"may refer to"}`
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	now := e.info(t, id)
	if now.Checked.Equal(first.Checked) || str(now.BioEN) != str(first.BioEN) || str(now.WPEN) != str(first.WPEN) || str(now.Path) != str(first.Path) {
		t.Errorf("lost data: before %+v after %+v", first, now)
	}
}

func TestJobRetriesBusyWikipedia(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	e.wikipediaStatus, e.wikipediaFails = 429, 2
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if in := e.info(t, id); in.BioEN == nil || in.BioDE == nil {
		t.Errorf("stored: %+v", in)
	}
}

func TestJobSkipsUnusablePictures(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	// A picture on a host that isn't Wikimedia (or the configured mirror) is never fetched,
	// and a "picture" that isn't an image is dropped; the biography is kept.
	for _, src := range []string{"https://evil.example/x.png", "{host}/img/notimage"} {
		e.summaryOverride = `{"type":"standard","title":"Björk","extract":"An Icelandic singer.","thumbnail":{"source":"` + src + `","width":330,"height":300},
		  "content_urls":{"desktop":{"page":"https://en.wikipedia.org/wiki/Bj%C3%B6rk"}}}`
		if _, err := e.pool.Exec(context.Background(), `DELETE FROM artist_info`); err != nil {
			t.Fatal(err)
		}
		if err := e.run(t); err != nil {
			t.Fatal(err)
		}
		in := e.info(t, id)
		if !in.Found || str(in.BioEN) != "An Icelandic singer." || in.Path != nil {
			t.Errorf("%s: %+v", src, in)
		}
	}
	if entries, _ := os.ReadDir(e.dir); len(entries) != 0 {
		t.Errorf("files stored: %v", entries)
	}
}

func TestJobStopsWhenCancelled(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	ctx, cancel := context.WithCancel(context.Background())
	e.onMB = cancel
	err := e.svc.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run: %v", err)
	}
	if e.info(t, id).Found {
		t.Error("cancelled artist recorded")
	}
	if e.svc.runner.Running() {
		t.Error("still marked running")
	}
}

func TestOfflineAndRunningGuards(t *testing.T) {
	e := newEnv(t, "")
	off := New(Options{Pool: e.pool, Online: false, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := off.Start(context.Background()); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
	e.svc.runner.TryAcquire()
	if err := e.svc.Start(context.Background()); !errors.Is(err, ErrRunning) {
		t.Errorf("running: %v", err)
	}
}

func TestSweepRemovesUnusedPictures(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	used := str(e.info(t, id).Path)
	old := filepath.Join(e.dir, "old.png")
	fresh := filepath.Join(e.dir, "fresh.png")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, pngBytes(3), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	e.svc.sweep(context.Background())
	for p, want := range map[string]bool{old: false, fresh: true, e.svc.File(used): true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", filepath.Base(p), err == nil, want)
		}
	}
}

func TestDeletingArtistRemovesInfo(t *testing.T) {
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM albums`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM artists WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if e.info(t, id).Found {
		t.Error("info outlived the artist")
	}
}

// A picture from the artist folder (package artistfiles) is neither replaced
// nor downloaded over, also when it appears while the job runs.
func TestJobKeepsLocalPicture(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	id := e.artist(t, "Björk", mbBjork, false)
	local := `INSERT INTO artist_info (artist_id, image_source, image_path, image_rev, nfo_bio, checked_at)
		VALUES ($1, 'local', 'abc.jpg', 3, 'From the NFO', 'epoch')
		ON CONFLICT (artist_id) DO UPDATE SET image_source = 'local', image_path = 'abc.jpg', image_url = NULL, image_rev = 3`
	if _, err := e.pool.Exec(ctx, local, id); err != nil {
		t.Fatal(err)
	}
	ended := 0
	e.svc.OnFinish(func(context.Context) { ended++ })
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	in := e.info(t, id)
	if str(in.Source) != "local" || str(in.Path) != "abc.jpg" || in.URL != nil || in.Rev != 3 || in.BioEN == nil || e.count("/img/") != 0 {
		t.Errorf("stored: %+v, %d picture requests", in, e.count("/img/"))
	}
	if err := e.run(t); err != nil || ended != 2 { // nothing was due the second time
		t.Errorf("finish hook: %d %v", ended, err)
	}

	// Loaded before the local picture appeared.
	stale, err := e.svc.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	stale.imgSource, stale.imgPath, stale.imgURL = "wikipedia", "online.png", "u"
	if err := e.svc.save(ctx, id, stale); err != nil {
		t.Fatal(err)
	}
	if in = e.info(t, id); str(in.Path) != "abc.jpg" || str(in.Source) != "local" {
		t.Errorf("replaced by a later save: %+v", in)
	}
	// Loaded with a local picture that went away meanwhile.
	stale.imgSource, stale.imgPath, stale.imgURL = "local", "abc.jpg", ""
	if _, err := e.pool.Exec(ctx, `UPDATE artist_info SET image_source = NULL, image_path = NULL, checked_at = 'epoch'`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.save(ctx, id, stale); err != nil {
		t.Fatal(err)
	}
	if in = e.info(t, id); in.Path != nil || in.Checked.Year() != 1970 {
		t.Errorf("brought back: %+v", in)
	}
}
