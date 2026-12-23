package covercheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// rg is a release group MBID made from n.
func rg(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// released gives the album a release group, a cover path and a creation time.
func (e *env) released(t *testing.T, title string, n int, created time.Time) int64 {
	t.Helper()
	id := e.insert(t, title, "/music/"+title+".jpg")
	e.exec(t, `UPDATE albums SET release_group_mbid = $2, created_at = $3 WHERE id = $1`, id, rg(n), created)
	return id
}

// download records a finished download of release group n.
func (e *env) download(t *testing.T, n int, at time.Time, summary string) {
	t.Helper()
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, source) VALUES ($1, 'x', 'x', 'request')
		ON CONFLICT DO NOTHING`, rg(n))
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, imported_at, import_summary)
		VALUES ($1, 'x', 'x', 'torrent', 'imported', $2, nullif($3, '')::jsonb)`, rg(n), at, summary)
}

// folder records an imported leftover item of release group n.
func (e *env) folder(t *testing.T, n int, at time.Time) {
	t.Helper()
	e.n++
	e.exec(t, `INSERT INTO leftover_items (root, dir, item_key, status, release_group_mbid, updated_at)
		VALUES ('/d', '/d/x', $3::text, 'imported', $1, $2)`, rg(n), at, fmt.Sprint(e.n))
}

func (e *env) history(t *testing.T, f HistoryFilter) HistoryPage {
	t.Helper()
	p, err := e.svc.History(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func historyIDs(p HistoryPage) []int64 {
	ids := []int64{}
	for _, it := range p.Items {
		ids = append(ids, it.AlbumID)
	}
	return ids
}

func (e *env) review(t *testing.T, reviewed bool, items ...Review) []int64 {
	t.Helper()
	var user int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a', 'a', 'a', 'x', 'admin')
		ON CONFLICT (username_key) DO UPDATE SET role = 'admin' RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	applied, err := e.svc.SetReviewed(context.Background(), user, items, reviewed)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(applied)
	return applied
}

func TestHistoryKindsAndFilters(t *testing.T) {
	e := newEnv(t, nil)
	now := time.Now().Truncate(time.Microsecond)
	day := 24 * time.Hour
	dl := e.released(t, "Download", 1, now.Add(-100*day))
	up := e.released(t, "Upgrade", 2, now.Add(-100*day))
	folder := e.released(t, "Folder", 3, now.Add(-100*day))
	added := e.released(t, "Added", 4, now.Add(-2*day))
	old := e.released(t, "Old", 5, now.Add(-90*day))
	bare := e.insert(t, "Bare", "")
	e.exec(t, `UPDATE albums SET created_at = $2 WHERE id = $1`, bare, now.Add(-3*day))

	e.download(t, 1, now.Add(-4*day), `{"cover":true}`)
	// The latest import wins, whatever the source.
	e.download(t, 2, now.Add(-20*day), "")
	e.download(t, 2, now.Add(-5*day), `{"upgrade":{}}`)
	e.folder(t, 2, now.Add(-10*day))
	e.download(t, 3, now.Add(-8*day), "")
	e.folder(t, 3, now.Add(-6*day))
	e.download(t, 5, now.Add(-60*day), "")
	// Not imported: no history.
	e.exec(t, `UPDATE downloads SET status = 'failed' WHERE imported_at < $1`, now.Add(-70*day))

	p := e.history(t, HistoryFilter{Days: 30})
	if got := historyIDs(p); !slices.Equal(got, []int64{dl, up, folder}) || p.Total != 3 || p.Counts != (HistoryCounts{Open: 3}) || p.Next != "" {
		t.Fatalf("open: %v %+v", got, p)
	}
	for i, want := range []string{KindDownload, KindUpgrade, KindFolder} {
		if p.Items[i].Kind != want {
			t.Errorf("kind %d: %+v", i, p.Items[i])
		}
	}
	it := p.Items[1]
	if it.Title != "Upgrade" || it.Artist != "Artist Upgrade" || it.ArtistID == 0 || !it.HasCover || !it.HasRelease || it.Reviewed ||
		!it.ImportedAt.Equal(now.Add(-5*day)) || it.Issues == nil || it.Width != 0 {
		t.Errorf("item: %+v", it)
	}
	p = e.history(t, HistoryFilter{Days: 30, Added: true})
	if got := historyIDs(p); !slices.Equal(got, []int64{added, bare, dl, up, folder}) {
		t.Errorf("with added: %v", got)
	}
	if p.Items[0].Kind != KindAdded || !p.Items[0].ImportedAt.Equal(now.Add(-2*day)) || p.Items[1].HasCover || p.Items[1].HasRelease {
		t.Errorf("added: %+v", p.Items[:2])
	}
	if got := historyIDs(e.history(t, HistoryFilter{})); !slices.Equal(got, []int64{dl, up, folder, old}) {
		t.Errorf("no limit: %v", got)
	}
}

func TestHistoryPaging(t *testing.T) {
	e := newEnv(t, nil)
	// Equal timestamps with microseconds, so that the id breaks the tie.
	at := time.Now().Add(-time.Hour).Truncate(time.Second).Add(123456 * time.Microsecond)
	want := []int64{}
	for i := 1; i <= 7; i++ {
		id := e.released(t, fmt.Sprintf("Album%d", i), i, at)
		when := at
		if i > 5 {
			when = at.Add(-time.Duration(i) * time.Microsecond)
		}
		e.download(t, i, when, "")
		want = append(want, id)
	}
	slices.Reverse(want[:5])

	got := []int64{}
	f := HistoryFilter{Limit: 2}
	for range 10 {
		p := e.history(t, f)
		got = append(got, historyIDs(p)...)
		if p.Total != 7 {
			t.Errorf("total %d", p.Total)
		}
		if f.Cursor = p.Next; f.Cursor == "" {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("pages: %v, want %v", got, want)
	}
	for _, c := range []string{"!!", "e30", "bm90IGpzb24"} {
		if _, err := e.svc.History(context.Background(), HistoryFilter{Cursor: c}); !errors.Is(err, ErrBadCursor) {
			t.Errorf("cursor %q: %v", c, err)
		}
	}
}

func TestHistoryReview(t *testing.T) {
	e := newEnv(t, nil)
	now := time.Now()
	a := e.released(t, "A", 1, now.Add(-time.Hour))
	b := e.released(t, "B", 2, now.Add(-time.Hour))
	added := e.released(t, "C", 3, now.Add(-time.Hour))
	e.download(t, 1, now.Add(-time.Minute), "")
	e.download(t, 2, now.Add(-2*time.Minute), "")

	// A stale revision and an unknown album are not applied.
	if got := e.review(t, true, Review{a, 0}, Review{a, 0}, Review{b, 5}, Review{added, 0}, Review{9999, 0}); !slices.Equal(got, []int64{a, added}) {
		t.Fatalf("applied: %v", got)
	}
	p := e.history(t, HistoryFilter{Added: true})
	if got := historyIDs(p); !slices.Equal(got, []int64{b}) || p.Total != 1 || p.Counts != (HistoryCounts{Open: 1, Done: 2}) {
		t.Errorf("open: %v %+v", got, p.Counts)
	}
	p = e.history(t, HistoryFilter{Added: true, State: HistoryDone})
	if got := historyIDs(p); !slices.Equal(got, []int64{a, added}) || p.Total != 2 || !p.Items[0].Reviewed {
		t.Errorf("done: %v %+v", got, p)
	}
	if p = e.history(t, HistoryFilter{Added: true, State: HistoryAll}); p.Total != 3 || len(p.Items) != 3 {
		t.Errorf("all: %+v", p)
	}

	open := func() []int64 { return historyIDs(e.history(t, HistoryFilter{})) }
	// A changed cover opens the album again.
	e.exec(t, `UPDATE albums SET art_rev = art_rev + 1 WHERE id = $1`, a)
	if got := open(); !slices.Equal(got, []int64{a, b}) {
		t.Errorf("after a new cover: %v", got)
	}
	e.review(t, true, Review{a, 1})
	if got := open(); !slices.Equal(got, []int64{b}) {
		t.Errorf("ticked again: %v", got)
	}
	// So does a newer import.
	e.folder(t, 1, time.Now().Add(time.Second))
	if got := open(); !slices.Equal(got, []int64{a, b}) {
		t.Errorf("after a newer import: %v", got)
	}

	if got := e.review(t, false, Review{added, 99}); !slices.Equal(got, []int64{added}) {
		t.Errorf("un-review: %v", got)
	}
	if p = e.history(t, HistoryFilter{Added: true, State: HistoryDone}); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("after un-review: %+v", p)
	}
}

func TestHistoryCheckResult(t *testing.T) {
	e := newEnv(t, nil)
	id := e.album(t, "Small", encodeJPEG(t, artwork(300, 300, 3), 95), ".jpg")
	e.exec(t, `UPDATE albums SET release_group_mbid = $2 WHERE id = $1`, id, rg(1))
	e.download(t, 1, time.Now(), "")
	if _, err := e.svc.Check(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	it := e.history(t, HistoryFilter{}).Items[0]
	if it.Width != 300 || it.Height != 300 || it.Format != "jpeg" || it.Source != "local" || len(it.Issues) != 1 || it.Issues[0].Code != CodeLowResolution {
		t.Errorf("checked: %+v", it)
	}
	if _, err := e.svc.Ignore(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if it = e.history(t, HistoryFilter{}).Items[0]; it.Width != 300 || it.Issues == nil || len(it.Issues) != 0 {
		t.Errorf("ignored: %+v", it)
	}
	// A result of an older cover is not shown.
	e.exec(t, `UPDATE albums SET art_rev = art_rev + 1 WHERE id = $1`, id)
	if it = e.history(t, HistoryFilter{}).Items[0]; it.Width != 0 || it.Format != "" || len(it.Issues) != 0 {
		t.Errorf("stale: %+v", it)
	}
}
