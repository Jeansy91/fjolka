package artwork

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type env struct {
	*fakes
	pool *pgxpool.Pool
	svc  *Service
	dir  string
	// music is the library root; local covers must lie inside.
	music string
}

func newEnv(t *testing.T, key string) *env {
	t.Helper()
	pool := testdb.New(t)
	f := newFakes(t)
	dir := filepath.Join(t.TempDir(), "artwork")
	music := t.TempDir()
	svc := New(Options{
		Pool: pool, Finder: f.finder(key), Settings: settings.New(pool), Dir: dir, MusicDir: music, Online: true,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test",
	})
	return &env{fakes: f, pool: pool, svc: svc, dir: dir, music: music}
}

// album inserts an album; rg and local may be empty.
func (e *env) album(t *testing.T, title, rg, release, local string) int64 {
	t.Helper()
	ctx := context.Background()
	var artist int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('Artist '||$1::text, 'artist '||$1::text, $1::text, $1::text)
		ON CONFLICT (name_key) DO UPDATE SET name = excluded.name RETURNING id`, title).Scan(&artist); err != nil {
		t.Fatal(err)
	}
	var id int64
	err := e.pool.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, release_group_mbid, mbid, cover_path)
		VALUES ($1, $2, $1, $1, $1, nullif($3, '')::uuid, nullif($4, '')::uuid, nullif($5, '')) RETURNING id`,
		title, artist, rg, release, local).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type art struct {
	Source    *string
	Manual    bool
	Path, URL *string
	Release   *string
	Clean     *bool
	Checked   bool
	Rev       int
	HasLocal  bool
	DueInDays *float64
}

func (e *env) art(t *testing.T, id int64) art {
	t.Helper()
	var a art
	err := e.pool.QueryRow(context.Background(), `
		SELECT art_source, art_manual, art_path, art_url, art_release_mbid::text, art_clean, art_checked_at IS NOT NULL, art_rev, cover_path IS NOT NULL
		  FROM albums WHERE id = $1`, id).Scan(&a.Source, &a.Manual, &a.Path, &a.URL, &a.Release, &a.Clean, &a.Checked, &a.Rev, &a.HasLocal)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (a art) source() string {
	if a.Source == nil {
		return ""
	}
	return *a.Source
}

func (e *env) prefer(t *testing.T, p Preference) {
	t.Helper()
	if err := e.svc.set.Set(context.Background(), preferenceKey, string(p)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) run(t *testing.T) {
	t.Helper()
	if err := e.svc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (e *env) age(t *testing.T, id int64) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE albums SET art_checked_at = now() - interval '40 days' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, dir string) int {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	return len(es)
}

func TestDefaultPreferenceIsClean(t *testing.T) {
	e := newEnv(t, "")
	p, err := e.svc.Preference(context.Background())
	if err != nil || p != PrefClean {
		t.Errorf("%v %v", p, err)
	}
}

func TestJobCleanPreference(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	withLocal := e.album(t, "Damn With Local", rgDamn, relExplicit, "/music/a/cover.jpg")
	noLocal := e.album(t, "Damn Without Local", rgDamn, "", "")
	onlyLocal := e.album(t, "Plain With Local", rgOnlyPlain, "", "/music/b/cover.jpg")
	onlyOnline := e.album(t, "Plain Without Local", rgOnlyPlain, "", "")
	nothing := e.album(t, "Nothing", rgNothing, "", "")
	noGroup := e.album(t, "No Group", "", "", "")
	e.run(t)

	// A logo-free cover exists: it replaces the local cover and is stored.
	for _, id := range []int64{withLocal, noLocal} {
		a := e.art(t, id)
		if a.source() != "caa" || a.Clean == nil || !*a.Clean || a.Path == nil || a.Release == nil || *a.Release != relClean || a.Rev != 1 || a.Manual {
			t.Errorf("album %d: %+v", id, a)
		}
		if _, err := os.Stat(filepath.Join(e.dir, *a.Path)); err != nil {
			t.Errorf("album %d: stored file: %v", id, err)
		}
	}
	// Nothing known to be logo-free: keep local.
	if a := e.art(t, onlyLocal); a.source() != "local" || a.Path != nil || a.Clean != nil || !a.Checked || a.Rev != 0 {
		t.Errorf("local kept: %+v", a)
	}
	// No local cover: the best online one, logo unknown.
	if a := e.art(t, onlyOnline); a.source() != "caa" || a.Path == nil || a.Clean != nil {
		t.Errorf("best online: %+v", a)
	}
	// No art anywhere: remembered as checked.
	if a := e.art(t, nothing); a.source() != "" || !a.Checked {
		t.Errorf("nothing: %+v", a)
	}
	if a := e.art(t, noGroup); a.Checked {
		t.Errorf("album without release group was looked at: %+v", a)
	}
	// The same file serves both albums with the same image.
	if n := files(t, e.dir); n != 2 {
		t.Errorf("stored files: %d", n)
	}

	st, err := e.svc.Status(ctx)
	if err != nil || st.Albums.Eligible != 5 || st.Albums.Online != 3 || st.Albums.Clean != 2 || st.Albums.Pending != 0 || st.Preference != PrefClean || st.Processed != 5 || st.Chosen != 3 || st.Clean != 2 {
		t.Errorf("status: %+v %v", st, err)
	}

	// A second run finds nothing to do and asks nobody.
	before := e.count("/")
	e.run(t)
	if e.count("/") != before {
		t.Error("second run made requests")
	}

	// Unknown results are checked again after 30 days, clean ones never.
	e.age(t, onlyLocal)
	e.age(t, withLocal)
	e.run(t)
	if e.count("/") == before {
		t.Error("aged unknown album not rechecked")
	}
	if a := e.art(t, withLocal); a.Rev != 1 {
		t.Errorf("unchanged art bumped its revision: %+v", a)
	}
	st, _ = e.svc.Status(ctx)
	if st.Processed != 1 {
		t.Errorf("only the unknown one is due: %+v", st)
	}
}

// An online cover the job chose earlier stays on the next look, instead of the
// local one (which may carry the logo) coming back.
func TestJobKeepsChosenCover(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	id := e.album(t, "A", rgOnlyPlain, "", "")
	e.run(t)
	chosen := e.art(t, id)
	if chosen.source() != "caa" || chosen.URL == nil || chosen.Clean != nil {
		t.Fatalf("first look: %+v", chosen)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET cover_path = '/music/a/cover.jpg' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	e.age(t, id)
	before := e.count("/release/")
	e.run(t)
	if a := e.art(t, id); e.count("/release/") == before || a.source() != "caa" || a.Rev != chosen.Rev || a.URL == nil || *a.URL != *chosen.URL {
		t.Errorf("second look: %+v", a)
	}
	// Handing a manual pick back to the job decides afresh: the local cover.
	if err := e.svc.ChooseLocal(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_url = $2 WHERE id = $1`, id, *chosen.URL); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Auto(ctx, id); err != nil {
		t.Fatal(err)
	}
	if a := e.art(t, id); a.source() != "local" {
		t.Errorf("auto after a pick: %+v", a)
	}
}

func TestJobFillPreference(t *testing.T) {
	e := newEnv(t, "")
	e.prefer(t, PrefFill)
	withLocal := e.album(t, "A", rgDamn, "", "/music/a/cover.jpg")
	without := e.album(t, "B", rgDamn, "", "")
	e.run(t)
	if a := e.art(t, withLocal); a.Checked || a.source() != "" || a.Path != nil {
		t.Errorf("local cover must be left alone: %+v", a)
	}
	// Without a local cover the best one is taken: the clean edition.
	if a := e.art(t, without); a.source() != "caa" || a.Clean == nil || !*a.Clean {
		t.Errorf("fill: %+v", a)
	}
}

func TestJobLocalPreference(t *testing.T) {
	e := newEnv(t, "")
	e.prefer(t, PrefLocal)
	id := e.album(t, "A", rgDamn, "", "")
	e.run(t)
	if a := e.art(t, id); a.Checked || e.count("/") != 0 {
		t.Errorf("local-only must not go online: %+v, %d requests", a, e.count("/"))
	}
}

func TestJobUsesFanartWhenNothingElse(t *testing.T) {
	e := newEnv(t, fanartKey)
	// rgNothing has neither CAA nor fanart.tv images.
	id := e.album(t, "A", rgDamn, "", "")
	e.run(t)
	a := e.art(t, id)
	// The clean CAA cover still wins over fanart.tv's neutral one.
	if a.source() != "caa" || a.Clean == nil || !*a.Clean {
		t.Errorf("%+v", a)
	}
	if e.count("/v3/music/albums/") != 1 {
		t.Error("fanart.tv not asked")
	}
}

func TestJobFailureLeavesAlbumDue(t *testing.T) {
	e := newEnv(t, "")
	e.failCAA = true
	id := e.album(t, "A", rgDamn, "", "")
	e.run(t)
	if a := e.art(t, id); a.Checked {
		t.Errorf("failed lookup must not be remembered: %+v", a)
	}
	st, _ := e.svc.Status(context.Background())
	if st.Failed != 1 || st.Albums.Pending != 1 {
		t.Errorf("status: %+v", st)
	}
	e.failCAA = false
	e.run(t)
	if a := e.art(t, id); a.source() != "caa" {
		t.Errorf("retry: %+v", a)
	}
}

func TestManualPickIsNeverReplaced(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	id := e.album(t, "A", rgDamn, relExplicit, "/music/a/cover.jpg")

	list, err := e.svc.Candidates(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var explicit Candidate
	for _, c := range list.Candidates {
		if c.ReleaseMBID == relExplicit {
			explicit = c
		}
	}
	if explicit.ID == "" {
		t.Fatalf("no explicit candidate: %+v", list)
	}
	if err := e.svc.Choose(ctx, id, explicit.ID); err != nil {
		t.Fatal(err)
	}
	a := e.art(t, id)
	if !a.Manual || a.source() != "caa" || a.Clean == nil || *a.Clean || a.Path == nil || a.Rev != 1 {
		t.Fatalf("pick: %+v", a)
	}
	e.run(t)
	e.age(t, id)
	e.run(t)
	if b := e.art(t, id); b.Rev != 1 || b.Release == nil || *b.Release != relExplicit || !b.Manual {
		t.Errorf("job replaced a manual pick: %+v", b)
	}
	// Changing the preference keeps it too.
	if err := e.svc.SetPreference(ctx, ctx, PrefFill); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e.svc)
	if b := e.art(t, id); !b.Manual || b.Path == nil || b.Rev != 1 {
		t.Errorf("preference change dropped a manual pick: %+v", b)
	}

	// Local on purpose.
	if err := e.svc.ChooseLocal(ctx, id); err != nil {
		t.Fatal(err)
	}
	if b := e.art(t, id); !b.Manual || b.source() != "local" || b.Path != nil || b.Rev != 2 {
		t.Errorf("local pick: %+v", b)
	}
	list, _ = e.svc.Candidates(ctx, id)
	if list.Mode != ModeManual || !currentIs(list, LocalID) {
		t.Errorf("list after local pick: %+v", list)
	}

	// Back to automatic: with "fill" the local cover stays, the pick is gone.
	if err := e.svc.Auto(ctx, id); err != nil {
		t.Fatal(err)
	}
	if b := e.art(t, id); b.Manual || b.source() != "local" {
		t.Errorf("auto (fill): %+v", b)
	}
	e.prefer(t, PrefClean)
	if err := e.svc.Auto(ctx, id); err != nil {
		t.Fatal(err)
	}
	if b := e.art(t, id); b.Manual || b.source() != "caa" || b.Clean == nil || !*b.Clean {
		t.Errorf("auto (clean): %+v", b)
	}

	// Albums without a local cover can't pick it.
	none := e.album(t, "B", rgDamn, "", "")
	if err := e.svc.ChooseLocal(ctx, none); !errors.Is(err, ErrNoLocal) {
		t.Errorf("choose local without cover: %v", err)
	}
	if err := e.svc.Choose(ctx, none, "nope"); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("unknown candidate: %v", err)
	}
	if err := e.svc.Choose(ctx, 99999, "nope"); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
}

func currentIs(l List, id string) bool {
	n := 0
	cur := ""
	for _, c := range l.Candidates {
		if c.Current {
			n++
			cur = c.ID
		}
	}
	return n == 1 && cur == id
}

func TestPreferenceChangeResetsAutomaticDecisions(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	id := e.album(t, "A", rgDamn, "", "/music/a/cover.jpg")
	e.run(t)
	if a := e.art(t, id); a.source() != "caa" {
		t.Fatalf("setup: %+v", a)
	}
	// To "local": the online cover is dropped at once. (The job has nothing to do.)
	if err := e.svc.SetPreference(ctx, ctx, PrefLocal); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e.svc)
	a := e.art(t, id)
	if a.source() != "" || a.Path != nil || a.Rev != 2 || a.Checked {
		t.Errorf("after switching to local: %+v", a)
	}
	// Orphaned file is swept once it is an hour old.
	e.svc.sweep(ctx)
	if files(t, e.dir) != 1 {
		t.Error("a fresh file must survive the sweep")
	}
	old := filepath.Join(e.dir, mustFile(t, e.dir))
	past := timeHourAgo()
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	e.svc.sweep(ctx)
	if files(t, e.dir) != 0 {
		t.Error("orphan not removed")
	}

	// Back to "clean": the job runs on its own and finds the clean cover again.
	if err := e.svc.SetPreference(ctx, ctx, PrefClean); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e.svc)
	if a := e.art(t, id); a.source() != "caa" || a.Rev != 3 {
		t.Errorf("after switching back: %+v", a)
	}
}

func TestCandidatesList(t *testing.T) {
	e := newEnv(t, fanartKey)
	ctx := context.Background()
	local := filepath.Join(e.music, "cover.png")
	if err := os.WriteFile(local, pngBytes(3), 0o600); err != nil {
		t.Fatal(err)
	}
	id := e.album(t, "A", rgDamn, relExplicit, local)

	l, err := e.svc.Candidates(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if l.Mode != ModeAuto || !l.Online || !l.Fanart {
		t.Errorf("list: %+v", l)
	}
	// clean edition, local cover, plain, fanart.tv, explicit edition.
	var order []string
	for _, c := range l.Candidates {
		switch c.Source {
		case SourceLocal:
			order = append(order, "local")
		case SourceFanart:
			order = append(order, "fanart")
		default:
			order = append(order, c.Disambiguation+"/"+c.Country)
		}
	}
	want := []string{"clean, no Parental Advisory/US", "local", "/GB", "fanart", "explicit, with Parental Advisory/US"}
	if len(order) != len(want) {
		t.Fatalf("order %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
	if !currentIs(l, LocalID) {
		t.Errorf("local is current by default: %+v", l.Candidates)
	}
	if lc := l.Candidates[1]; lc.Width != 8 || lc.Height != 8 {
		t.Errorf("local size: %+v", lc)
	}

	// The second call comes from the cache.
	n := e.count("/")
	if _, err := e.svc.Candidates(ctx, id); err != nil || e.count("/") != n {
		t.Errorf("not cached: %v", err)
	}

	// Picking marks it current; the list reflects it.
	if err := e.svc.Choose(ctx, id, l.Candidates[0].ID); err != nil {
		t.Fatal(err)
	}
	l, _ = e.svc.Candidates(ctx, id)
	if l.Mode != ModeManual || !currentIs(l, l.Candidates[0].ID) {
		t.Errorf("after pick: %+v", l)
	}

	b, ct, err := e.svc.Preview(ctx, id, l.Candidates[0].ID)
	if err != nil || ct != "image/png" || len(b) == 0 {
		t.Errorf("preview: %d %q %v", len(b), ct, err)
	}
	if _, _, err := e.svc.Preview(ctx, id, "nope"); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("preview of unknown candidate: %v", err)
	}
}

func TestCandidatesOffline(t *testing.T) {
	e := newEnv(t, "")
	e.svc.online = false
	id := e.album(t, "A", rgDamn, "", "/nonexistent/cover.jpg")
	l, err := e.svc.Candidates(context.Background(), id)
	if err != nil || l.Online || len(l.Candidates) != 1 || l.Candidates[0].Source != SourceLocal {
		t.Errorf("%+v %v", l, err)
	}
	if e.count("/") != 0 {
		t.Error("went online")
	}
	if err := e.svc.Run(context.Background()); !errors.Is(err, ErrOffline) {
		t.Errorf("run offline: %v", err)
	}
}

func TestDownloadRejectsNonImages(t *testing.T) {
	e := newEnv(t, "")
	// The fake answers unknown paths with 404; a JSON document is no image either.
	if _, err := e.svc.download(context.Background(), e.URL+"/ws/2/release?release-group="+rgNothing, 0); !errors.Is(err, ErrNotImage) {
		t.Errorf("json as image: %v", err)
	}
	if _, err := e.svc.download(context.Background(), e.URL+"/missing.png", 0); err == nil {
		t.Error("404 accepted")
	}
	if files(t, e.dir) != 0 {
		t.Error("files left behind")
	}
}

func waitIdle(t *testing.T, s *Service) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if !s.runner.Running() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
}

func mustFile(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil || len(es) != 1 {
		t.Fatalf("want one file in %s: %v %v", dir, es, err)
	}
	return es[0].Name()
}

func timeHourAgo() time.Time { return time.Now().Add(-2 * time.Hour) }

func TestOnFinishRunsAfterTheJob(t *testing.T) {
	e := newEnv(t, "")
	done := make(chan struct{})
	e.svc.OnFinish(func(context.Context) { close(done) })
	if err := e.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("follow-up job not started")
	}
}

func TestSweepKeepsRetouchFiles(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	id := e.album(t, "Retouched", "", "", "")
	if err := os.MkdirAll(e.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, n := range []string{"proposal.jpg", "original.jpg", "retouched.jpg", "orphan.jpg"} {
		p := filepath.Join(e.dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	// An accepted retouch (the original must stay restorable) and a ready one.
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_source = 'retouch', art_path = 'retouched.jpg' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO cover_retouch (album_id, status, base_source, base_path, base_rev, image_path)
		VALUES ($1, 'accepted', 'caa', 'original.jpg', 1, 'retouched.jpg')`, id); err != nil {
		t.Fatal(err)
	}
	id2 := e.album(t, "Proposal", "", "", "")
	if _, err := e.pool.Exec(ctx, `INSERT INTO cover_retouch (album_id, status, base_rev, image_path) VALUES ($1, 'ready', 0, 'proposal.jpg')`, id2); err != nil {
		t.Fatal(err)
	}
	e.svc.sweep(ctx)
	for _, n := range []string{"proposal.jpg", "original.jpg", "retouched.jpg"} {
		if _, err := os.Stat(filepath.Join(e.dir, n)); err != nil {
			t.Errorf("%s was swept: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(e.dir, "orphan.jpg")); err == nil {
		t.Error("orphan survived the sweep")
	}
}

func TestPickCover(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()

	// A clean edition is found online and replaces the local cover.
	local := filepath.Join(e.music, "cover.jpg")
	if err := os.WriteFile(local, pngBytes(9), 0o644); err != nil {
		t.Fatal(err)
	}
	withLocal := e.album(t, "With Local", rgDamn, relExplicit, local)
	got, err := e.svc.Pick(ctx, withLocal)
	if err != nil || got == "" || got == local || filepath.Dir(got) != e.dir {
		t.Fatalf("online pick: %q %v", got, err)
	}
	// Asking again changes nothing and makes no request.
	n := e.count("/")
	if again, err := e.svc.Pick(ctx, withLocal); err != nil || again != got || e.count("/") != n {
		t.Errorf("second pick: %q %v", again, err)
	}

	// Nothing online: the local cover stays.
	onlyLocal := e.album(t, "Only Local", rgNothing, "", local)
	if got, err := e.svc.Pick(ctx, onlyLocal); err != nil || got != local {
		t.Errorf("local pick: %q %v", got, err)
	}
	// Nothing anywhere.
	none := e.album(t, "None", rgNothing, "", "")
	if got, err := e.svc.Pick(ctx, none); err != nil || got != "" {
		t.Errorf("no cover: %q %v", got, err)
	}
	// A manual pick of the local cover is respected.
	manual := e.album(t, "Manual", rgDamn, relExplicit, local)
	if err := e.svc.ChooseLocal(ctx, manual); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.Pick(ctx, manual); err != nil || got != local {
		t.Errorf("manual local: %q %v", got, err)
	}
	if _, err := e.svc.Pick(ctx, 999999); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
}

func TestSourceCandidates(t *testing.T) {
	e := newEnv(t, fanartKey)
	e.svc.finder.Apple = NewApple(e.URL, "", "test")
	ctx := context.Background()
	id := e.album(t, "A", rgDamn, relExplicit, "")
	noRG := e.album(t, "B", "", "", "")

	// Each source answers on its own.
	caa, err := e.svc.SourceCandidates(ctx, id, SourceCAA)
	if err != nil || !caa.Available || len(caa.Candidates) != 3 || caa.Source != SourceCAA {
		t.Fatalf("caa: %+v %v", caa, err)
	}
	if e.count("/search") != 0 || e.count("/v3/") != 0 {
		t.Error("other sources were asked")
	}
	apple, err := e.svc.SourceCandidates(ctx, id, SourceApple)
	if err != nil || !apple.Available || len(apple.Candidates) != 2 || !apple.Apple {
		t.Fatalf("apple: %+v %v", apple, err)
	}
	for _, c := range apple.Candidates {
		if c.Source != SourceApple || SourceOfID(c.ID) != SourceApple {
			t.Errorf("apple candidate: %+v", c)
		}
	}
	if l, err := e.svc.SourceCandidates(ctx, id, SourceFanart); err != nil || len(l.Candidates) != 1 {
		t.Errorf("fanart: %+v %v", l, err)
	}
	if l, err := e.svc.SourceCandidates(ctx, id, SourceLocal); err != nil || !l.Available || len(l.Candidates) != 0 {
		t.Errorf("local without cover: %+v %v", l, err)
	}
	if _, err := e.svc.SourceCandidates(ctx, id, "bogus"); !errors.Is(err, ErrBadSource) {
		t.Errorf("bogus: %v", err)
	}

	// Unavailable sources say why, without asking anyone.
	n := e.count("/")
	for src, reason := range map[string]string{SourceCAA: ReasonNoReleaseGroup, SourceFanart: ReasonNoReleaseGroup} {
		if l, err := e.svc.SourceCandidates(ctx, noRG, src); err != nil || l.Available || l.Reason != reason {
			t.Errorf("%s without group: %+v %v", src, l, err)
		}
	}
	if l, err := e.svc.SourceCandidates(ctx, noRG, SourceApple); err != nil || !l.Available {
		t.Errorf("apple needs no group: %+v %v", l, err)
	}
	if e.count("/") > n+maxAppleRequests {
		t.Errorf("requests for unavailable sources: %d", e.count("/")-n)
	}
	e.svc.finder.Fanart = NewFanart(e.URL, "", "test")
	if l, _ := e.svc.SourceCandidates(ctx, id, SourceFanart); l.Available || l.Reason != ReasonNoKey || l.Fanart {
		t.Errorf("fanart without key: %+v", l)
	}
	e.svc.online = false
	for _, src := range []string{SourceCAA, SourceApple, SourceFanart} {
		if l, _ := e.svc.SourceCandidates(ctx, id, src); l.Available || l.Reason != ReasonOffline {
			t.Errorf("%s offline: %+v", src, l)
		}
	}
	if l, _ := e.svc.SourceCandidates(ctx, id, SourceLocal); !l.Available {
		t.Error("local is always available")
	}
}

func TestFailingSourceDoesNotHideTheOthers(t *testing.T) {
	e := newEnv(t, fanartKey)
	e.svc.finder.Apple = NewApple(e.URL, "", "test")
	ctx := context.Background()
	local := filepath.Join(e.music, "cover.png")
	if err := os.WriteFile(local, pngBytes(3), 0o600); err != nil {
		t.Fatal(err)
	}
	id := e.album(t, "A", rgDamn, relExplicit, local)

	// MusicBrainz busy: the Cover Art Archive answers for the release group.
	e.failMB = true
	if l, err := e.svc.SourceCandidates(ctx, id, SourceCAA); err != nil || len(l.Candidates) != 1 || l.Candidates[0].ReleaseMBID != "" {
		t.Fatalf("caa fallback: %+v %v", l, err)
	}
	e.svc.mu.Lock()
	e.svc.cache = map[cacheKey]cached{}
	e.svc.mu.Unlock()
	// ... and when that fails too, the source errors; nothing is cached.
	e.failCAA = true
	if _, err := e.svc.SourceCandidates(ctx, id, SourceCAA); !errors.Is(err, musicbrainz.ErrUnavailable) {
		t.Fatalf("caa must fail with ErrUnavailable, got %v", err)
	}
	if l, err := e.svc.SourceCandidates(ctx, id, SourceLocal); err != nil || len(l.Candidates) != 1 {
		t.Errorf("local: %+v %v", l, err)
	}

	// The combined list returns what worked and names the failed source.
	l, err := e.svc.Candidates(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Failed) != 1 || l.Failed[0].Source != SourceCAA || !errors.Is(l.Failed[0].Err, musicbrainz.ErrUnavailable) {
		t.Errorf("failed: %+v", l.Failed)
	}
	var sources []string
	for _, c := range l.Candidates {
		sources = append(sources, c.Source)
	}
	if !slices.Contains(sources, SourceLocal) || !slices.Contains(sources, SourceApple) || !slices.Contains(sources, SourceFanart) || slices.Contains(sources, SourceCAA) {
		t.Errorf("sources: %v", sources)
	}

	// Apple failing leaves caa alone.
	e.failMB, e.failCAA, e.failApple = false, false, true
	e.svc.mu.Lock()
	e.svc.cache = map[cacheKey]cached{}
	e.svc.mu.Unlock()
	if _, err := e.svc.SourceCandidates(ctx, id, SourceApple); err == nil {
		t.Error("apple must fail")
	}
	if l, err := e.svc.SourceCandidates(ctx, id, SourceCAA); err != nil || len(l.Candidates) != 3 {
		t.Errorf("caa: %+v %v", l, err)
	}
}

func TestPickAppleCover(t *testing.T) {
	e := newEnv(t, "")
	e.svc.finder.Apple = NewApple(e.URL, "", "test")
	ctx := context.Background()
	id := e.album(t, "A", "", "", "") // no release group: only Apple works
	l, err := e.svc.SourceCandidates(ctx, id, SourceApple)
	if err != nil || len(l.Candidates) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	// Preview and pick refresh only the Apple source.
	e.svc.mu.Lock()
	e.svc.cache = map[cacheKey]cached{}
	e.svc.mu.Unlock()
	cid := l.Candidates[0].ID
	if _, ct, err := e.svc.Preview(ctx, id, cid); err != nil || ct != "image/png" {
		t.Fatalf("preview: %q %v", ct, err)
	}
	if e.count("/ws/") != 0 || e.count("/v3/") != 0 {
		t.Error("other sources were asked")
	}
	if err := e.svc.Choose(ctx, id, cid); err != nil {
		t.Fatal(err)
	}
	if a := e.art(t, id); a.source() != SourceApple || !a.Manual {
		t.Errorf("after pick: %+v", a)
	}
	l, _ = e.svc.SourceCandidates(ctx, id, SourceApple)
	if !currentIs(l, cid) {
		t.Errorf("not current: %+v", l.Candidates)
	}
}

// A cover file that is a symlink to somewhere outside the music folder is not
// read, a link that stays inside is.
func TestLocalCoverSymlinks(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "secret.png")
	inside := filepath.Join(e.music, "real.png")
	for _, p := range []string{outside, inside} {
		if err := os.WriteFile(p, pngBytes(3), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// An audio file with embedded art, outside as well.
	audio := filepath.Join(t.TempDir(), "secret.mp3")
	if err := os.WriteFile(audio, silentMP3, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteImage(audio, testJPEG(70, 50)); err != nil {
		t.Fatal(err)
	}
	link := func(target, name string) string {
		t.Helper()
		p := filepath.Join(e.music, name)
		if err := os.Symlink(target, p); err != nil {
			t.Skip("symlinks unsupported")
		}
		return p
	}
	for _, c := range []struct {
		title, path string
		read        bool
	}{
		{"Escaping", link(outside, "escaping.png"), false},
		{"Embedded", link(audio, "escaping.mp3"), false},
		{"Outside", outside, false},
		{"Inside", link(inside, "inside.png"), true},
	} {
		id := e.album(t, c.title, "", "", c.path)
		want := ""
		if c.read {
			want = c.path
		}
		if got, err := e.svc.Pick(ctx, id); err != nil || got != want {
			t.Errorf("%s: picked %q %v, want %q", c.title, got, err, want)
		}
		l, err := e.svc.SourceCandidates(ctx, id, SourceLocal)
		if err != nil || len(l.Candidates) != 1 {
			t.Fatalf("%s: %+v %v", c.title, l, err)
		}
		if got := l.Candidates[0]; (got.Width > 0) != c.read {
			t.Errorf("%s: size %dx%d", c.title, got.Width, got.Height)
		}
	}
}

// The cover of a deleted album is kept while the album can be restored.
func TestSweepKeepsCoversOfDeletedAlbums(t *testing.T) {
	pool := testdb.New(t)
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	for _, name := range []string{"art.jpg", "retouched.jpg", "base.jpg", "unused.jpg"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	var run int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO cleanup_runs (kind, category) VALUES ('delete', 'album') RETURNING id`).Scan(&run); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO cleanup_undo (run_id, op, data) VALUES ($1, 'album', $2)`, run,
		`{"albums": [{"art_path": "art.jpg"}], "rows": {"cover_retouch": [{"image_path": "retouched.jpg", "base_path": "base.jpg"}]}}`); err != nil {
		t.Fatal(err)
	}
	(&Service{pool: pool, dir: dir}).sweep(context.Background())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"art.jpg", "base.jpg", "retouched.jpg"}; !slices.Equal(names, want) {
		t.Errorf("left: %v, want %v", names, want)
	}
}
