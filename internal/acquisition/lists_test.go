package acquisition

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
)

// wantedCases are wanted albums in every state: the status of the album, those
// of its downloads (oldest first) and where it belongs for admins and members
// ("" = in neither list).
var wantedCases = []struct {
	name, status  string
	downloads     []string
	admin, member string
}{
	{"new", "wanted", nil, "searching", "searching"},
	{"search", "searching", nil, "searching", "searching"},
	{"grabbing", "downloading", nil, "loading", "loading"},
	{"queued", "downloading", []string{"queued"}, "loading", "loading"},
	{"running", "downloading", []string{"downloading"}, "loading", "loading"},
	{"completed", "downloading", []string{"completed"}, "loading", "loading"},
	{"importing", "downloading", []string{"importing"}, "loading", "loading"},
	{"upgrading", "wanted", []string{"imported", "downloading"}, "loading", "loading"},
	{"blocked", "downloading", []string{"import_blocked"}, "", "loading"},
	{"blocked-wanted", "wanted", []string{"import_blocked"}, "", "loading"},
	{"aside", "wanted", []string{"set_aside"}, "searching", "searching"},
	{"aside-downloading", "downloading", []string{"set_aside"}, "searching", "searching"},
	{"aside-then-next", "downloading", []string{"set_aside", "queued"}, "loading", "loading"},
	{"after-failure", "wanted", []string{"failed"}, "searching", "searching"},
	{"upgrade-search", "wanted", []string{"imported"}, "searching", "searching"},
	{"gave-up", "failed", []string{"failed"}, "", ""},
	{"done", "imported", []string{"imported"}, "", ""},
}

// addWantedCases inserts wantedCases; the album titles are the case names.
func addWantedCases(t *testing.T, e *env) {
	t.Helper()
	for i, c := range wantedCases {
		mbid := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, status, requested_by) VALUES ($1, $2, $3, $4)`, mbid, c.name, c.status, e.anna.ID)
		for j, st := range c.downloads {
			e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, indexer, client_name, protocol, size, status, error)
				VALUES ($1, 'Release', $2, 'Indexer', 'Client', 'torrent', 1234, $3, 'misfit')`, mbid, fmt.Sprintf("%d-%d", i, j), st)
		}
	}
}

func wantedTitles(t *testing.T, e *env, filter string, admin bool) []string {
	t.Helper()
	pg, err := e.svc.WantedPage(context.Background(), WantedOptions{Filter: filter, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, w := range pg.Items {
		out = append(out, w.Title)
	}
	if pg.Total != len(out) {
		t.Errorf("%s: total %d, %d items", filter, pg.Total, len(out))
	}
	slices.Sort(out)
	return out
}

func TestWantedLoadingAndSearching(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	addWantedCases(t, e)
	for _, admin := range []bool{true, false} {
		want := map[string][]string{}
		var active []string
		for _, c := range wantedCases {
			group := c.member
			if admin {
				group = c.admin
			}
			if group != "" {
				want[group] = append(want[group], c.name)
			}
			if c.status != "failed" && c.status != "imported" {
				active = append(active, c.name)
			}
		}
		for _, l := range want {
			slices.Sort(l)
		}
		slices.Sort(active)
		got := map[string][]string{"loading": wantedTitles(t, e, "loading", admin), "searching": wantedTitles(t, e, "searching", admin)}
		if !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("admin=%v:\n got %v\nwant %v", admin, got, want)
		}
		all := slices.Concat(got["loading"], got["searching"])
		if admin {
			all = append(all, "blocked", "blocked-wanted")
		}
		slices.Sort(all)
		if !slices.Equal(all, active) || !slices.Equal(wantedTitles(t, e, "active", admin), active) {
			t.Errorf("admin=%v: groups don't add up to active: %v, want %v", admin, all, active)
		}

		// Pages keep the total of the whole group.
		for _, filter := range []string{"loading", "searching"} {
			seen := map[string]bool{}
			cursor := ""
			for {
				pg, err := e.svc.WantedPage(ctx, WantedOptions{Filter: filter, Admin: admin, Limit: 3, Cursor: cursor})
				if err != nil {
					t.Fatal(err)
				}
				if pg.Total != len(want[filter]) || len(pg.Items) > 3 {
					t.Errorf("admin=%v %s: total %d (want %d), %d items", admin, filter, pg.Total, len(want[filter]), len(pg.Items))
				}
				for _, w := range pg.Items {
					if seen[w.MBID] {
						t.Errorf("%s: %s twice", filter, w.Title)
					}
					seen[w.MBID] = true
				}
				if cursor = pg.Next; cursor == "" {
					break
				}
			}
			if len(seen) != len(want[filter]) {
				t.Errorf("admin=%v %s: paged %d, want %d", admin, filter, len(seen), len(want[filter]))
			}
		}
	}
	if _, err := e.svc.WantedPage(ctx, WantedOptions{Filter: "blocked"}); !errors.Is(err, ErrBadFilter) {
		t.Errorf("bad filter: %v", err)
	}
}

func TestWantedDownloadAdminFields(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	addWantedCases(t, e)
	for _, admin := range []bool{true, false} {
		pg, err := e.svc.WantedPage(ctx, WantedOptions{Admin: admin})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, w := range pg.Items {
			d := w.Download
			if d == nil {
				continue
			}
			n++
			got := WantedDownload{Title: d.Title, Indexer: d.Indexer, Client: d.Client, Size: d.Size, Error: d.Error}
			var want WantedDownload
			if admin {
				want = WantedDownload{Title: "Release", Indexer: "Indexer", Client: "Client", Size: 1234, Error: "misfit"}
			}
			if got != want {
				t.Errorf("admin=%v %s: %+v", admin, w.Title, got)
			}
		}
		if n == 0 {
			t.Fatal("no downloads")
		}
	}
}

func TestDownloadsPastAndFailedCount(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	addWantedCases(t, e)
	e.exec(t, `UPDATE downloads SET updated_at = $1`, *e.now)
	// Imported and failed ones leave the list after a week, set aside ones stay.
	e.exec(t, `UPDATE downloads SET updated_at = $1 WHERE release_group_mbid IN
		(SELECT release_group_mbid FROM wanted_albums WHERE title IN ('done', 'gave-up', 'aside'))`, e.now.AddDate(0, 0, -8))
	pg, err := e.svc.DownloadsPage(ctx, DownloadOptions{Filter: "past"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range pg.Items {
		got = append(got, d.Album+":"+d.Status)
	}
	slices.Sort(got)
	want := []string{"after-failure:failed", "aside-downloading:set_aside", "aside-then-next:set_aside", "aside:set_aside",
		"upgrade-search:imported", "upgrading:imported"}
	if !slices.Equal(got, want) || pg.Total != len(want) {
		t.Errorf("past: %v (total %d), want %v", got, pg.Total, want)
	}

	c, err := e.svc.Counts(ctx, e.admin.ID, true)
	if err != nil || c.Failed != 1 {
		t.Errorf("admin failed count: %d %v", c.Failed, err)
	}
	c, err = e.svc.Counts(ctx, e.anna.ID, false)
	if err != nil || c.Failed != 0 {
		t.Errorf("member failed count: %d %v", c.Failed, err)
	}
}
