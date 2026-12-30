package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

func TestParseRelDate(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		in                            string
		ok                            bool
		start, end                    string
		prec                          int
		released, upcoming, notBefore bool // notBefore: not before 2026-12-01
	}{
		{"2026-12-17", true, "2026-12-17", "2026-12-17", 3, true, false, true},
		{"2026-12-18", true, "2026-12-18", "2026-12-18", 3, false, true, true},
		{"2026-03", true, "2026-03-01", "2026-03-31", 2, true, false, false},
		{"2026-12", true, "2026-12-01", "2026-12-31", 2, true, false, true},
		{"2027-02", true, "2027-02-01", "2027-02-28", 2, false, true, true},
		{"2026", true, "2026-01-01", "2026-12-31", 1, true, false, true},
		{"2025", true, "2025-01-01", "2025-12-31", 1, true, false, false},
		{"2028", true, "2028-01-01", "2028-12-31", 1, false, true, true},
		{"2024-02-30", false, "", "", 0, false, false, false},
		{"2024-13", false, "", "", 0, false, false, false},
		{"", false, "", "", 0, false, false, false},
		{"26", false, "", "", 0, false, false, false},
	}
	for _, c := range cases {
		d, ok := parseRelDate(c.in)
		if ok != c.ok {
			t.Errorf("%q: ok = %v", c.in, ok)
			continue
		}
		if !ok {
			continue
		}
		if d.Start.Format("2006-01-02") != c.start || d.End.Format("2006-01-02") != c.end || d.Precision != c.prec {
			t.Errorf("%q: %v %v %d", c.in, d.Start, d.End, d.Precision)
		}
		if d.Released(now) != c.released || d.Upcoming(now) != c.upcoming || d.NotBefore(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) != c.notBefore {
			t.Errorf("%q: released %v upcoming %v notBefore %v", c.in, d.Released(now), d.Upcoming(now), d.NotBefore(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)))
		}
	}
}

func gref(id, primary, date string, secondary ...string) groupRef {
	return groupRef{MBID: id, Title: id, Primary: primary, Date: date, Secondary: secondary}
}

func ids(gs []groupRef) string {
	var out []string
	for _, g := range gs {
		out = append(out, g.MBID)
	}
	return strings.Join(out, ",")
}

func TestDetectReleases(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	added := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	groups := []groupRef{
		gref("old", "Album", "2001-06-05"),
		gref("future", "Album", "2027-03-01"),
		gref("future-year", "EP", "2027"),
		gref("live", "Album", "2027-01-01", "Live"),
		gref("single", "Single", "2027-01-01"),
		gref("undated", "Album", ""),
	}
	// First check: the catalogue is just recorded; what is still to come is news.
	d := detectReleases(groups, nil, true, added, now)
	if got := ids(d.Events); got != "future,future-year" {
		t.Errorf("first check events: %s", got)
	}
	if strings.Join(d.Known, ",") == "" || strings.Contains(strings.Join(d.Known, ","), "undated") {
		t.Errorf("known: %v", d.Known)
	}
	// Later: only groups that weren't known, dated no earlier than the day the artist was added.
	groups = append(groups,
		gref("new", "Album", "2026-12-05"),
		gref("new-month", "EP", "2026-12"),
		gref("new-year", "Album", "2026"),
		gref("late-old", "Album", "2019-04-12"),
		gref("old-year", "Album", "2025"),
		gref("before-add", "Album", "2026-05-31"),
		gref("same-month-before", "Album", "2026-06"), // the whole month ends after the artist was added
		gref("undated-now-dated", "Album", "2026-12-01"),
	)
	known := append([]string{}, d.Known...)
	d2 := detectReleases(groups, known, false, added, now)
	want := "new,new-month,new-year,same-month-before,undated-now-dated"
	if got := ids(d2.Events); got != want {
		t.Errorf("later events: %s, want %s", got, want)
	}
	// Known groups are never reported twice, and groups MusicBrainz dropped leave the list.
	d3 := detectReleases(groups[:2], d2.Known, false, added, now)
	if len(d3.Events) != 0 || len(d3.Known) != 2 {
		t.Errorf("repeat: %+v", d3)
	}
}

func (e *env) monitor(t *testing.T, mbid, name string, monitorNew bool) {
	t.Helper()
	e.exec(t, `INSERT INTO monitored_artists (artist_mbid, name, monitor_new, added_by, added_at) VALUES ($1, $2, $3, $4, $5)`, mbid, name, monitorNew, e.admin.ID, *e.now)
}

func (e *env) wantedMBIDs(t *testing.T) string {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT release_group_mbid::text || ':' || source || ':' || coalesce(requested_by::text, '') FROM wanted_albums ORDER BY release_group_mbid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

const (
	newAlbum  = "11392450-e666-3926-a536-22c65f834433"
	newEP     = "12392450-e666-3926-a536-22c65f834433"
	futureAlb = "13392450-e666-3926-a536-22c65f834433"
	lateOld   = "14392450-e666-3926-a536-22c65f834433"
	newLive   = "15392450-e666-3926-a536-22c65f834433"
	newInLib  = "16392450-e666-3926-a536-22c65f834433"
	newSingle = "17392450-e666-3926-a536-22c65f834433"
	secondFut = "18392450-e666-3926-a536-22c65f834433"
	otherMBID = "99999999-e666-3926-a536-22c65f834433"
)

func TestCheckReleasesMakesNewAlbumsWanted(t *testing.T) {
	e := newEnv(t, true)
	e.svc.releasePause = 0
	ctx := context.Background()
	e.monitor(t, radiohead, "Radiohead", true)

	// First check: the seven old groups are only recorded.
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	if got := e.wantedMBIDs(t); got != "" {
		t.Errorf("the catalogue became wanted: %s", got)
	}
	var known int
	var last *time.Time
	if err := e.pool.QueryRow(ctx, `SELECT cardinality(known_groups), last_checked_at FROM monitored_artists`).Scan(&known, &last); err != nil || known != 6 || last == nil {
		t.Fatalf("known %d last %v %v", known, last, err) // the undated group isn't known yet
	}

	// A week later MusicBrainz lists new groups.
	*e.now = e.now.Add(7 * 24 * time.Hour) // 2026-12-24
	e.mb.addGroup(newAlbum, "Fresh Album", "Album", "", "2026-12-20")
	e.mb.addGroup(newEP, "Fresh EP", "EP", "", "2026-12-21")
	e.mb.addGroup(newLive, "Fresh Live", "Album", `["Live"]`, "2026-12-21")
	e.mb.addGroup(newSingle, "Fresh Single", "Single", "", "2026-12-21")
	e.mb.addGroup(futureAlb, "Next Spring", "Album", "", "2027-03-01")
	e.mb.addGroup(lateOld, "Archive Find", "Album", "", "2012-04-02") // dated long before the artist was added
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	// The album is wanted for whoever added the artist; the EP isn't (setting off); live and single never; the future one waits.
	if got, want := e.wantedMBIDs(t), newAlbum+":new_release:"+itoa(e.admin.ID); got != want {
		t.Errorf("wanted: %s, want %s", got, want)
	}
	list, err := e.svc.Releases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Upcoming) != 1 || list.Upcoming[0].MBID != futureAlb || !list.Upcoming[0].Upcoming {
		t.Errorf("upcoming: %+v", list.Upcoming)
	}
	var recent []string
	for _, r := range list.Recent {
		recent = append(recent, r.Title+"="+r.Status)
	}
	if got := strings.Join(recent, ","); got != "Fresh EP=none,Fresh Album=wanted" && got != "Fresh Album=wanted,Fresh EP=none" {
		t.Errorf("recent: %s", got)
	}
	// Nothing is reported twice.
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM release_events`).Scan(&events); err != nil || events != 3 {
		t.Errorf("events: %d %v", events, err)
	}

	// On release day the upcoming album becomes wanted, EPs with the setting on.
	*e.now = time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC)
	if n, err := e.svc.handleReleaseEvents(ctx); err != nil || n != 1 {
		t.Fatalf("release day: %d %v", n, err)
	}
	if got := e.wantedMBIDs(t); !strings.Contains(got, futureAlb) {
		t.Errorf("wanted: %s", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestAutoWantRules(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.monitor(t, radiohead, "Radiohead", true)
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(5 * 24 * time.Hour)
	e.mb.addGroup(newAlbum, "Fresh Album", "Album", "", "2026-12-18")
	e.mb.addGroup(newEP, "Fresh EP", "EP", "", "2026-12-19")
	e.mb.addGroup(newInLib, "Already Here", "Album", "", "2026-12-20")
	e.libraryAlbum(t, "Radiohead", radiohead, "Already Here", newInLib)

	// EPs follow the setting.
	if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{AutoEPs: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	got := e.wantedMBIDs(t)
	if !strings.Contains(got, newAlbum) || !strings.Contains(got, newEP) || strings.Contains(got, newInLib) {
		t.Errorf("wanted with EPs on: %s", got)
	}
	var auto int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM release_events WHERE auto_wanted`).Scan(&auto); err != nil || auto != 2 {
		t.Errorf("auto wanted events: %d %v", auto, err)
	}

	// monitor_new off: events are kept for the radar, nothing is wanted.
	e.exec(t, `DELETE FROM wanted_albums`)
	e.exec(t, `UPDATE monitored_artists SET monitor_new = false`)
	e.mb.addGroup(newSingle, "Fresh Album Two", "Album", "", "2026-12-21")
	if err := e.svc.CheckReleases(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	if got := e.wantedMBIDs(t); got != "" {
		t.Errorf("monitor_new off: %s", got)
	}
	l, _ := e.svc.Releases(ctx)
	found := false
	for _, r := range l.Recent {
		if r.MBID == newSingle {
			found = r.Status == StatusNone
		}
	}
	if !found {
		t.Errorf("event without auto-want missing: %+v", l.Recent)
	}

	// Settings are validated.
	if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{CheckHours: ptr(1)}); err == nil {
		t.Error("1 hour accepted")
	}
	if s, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{CheckHours: ptr(48)}); err != nil || s.CheckHours != 48 || !s.AutoEPs {
		t.Errorf("settings: %+v %v", s, err)
	}
}

func TestReleaseJobSpreadsAndSurvivesFailures(t *testing.T) {
	e := newEnv(t, true)
	e.svc.releasePause = 0
	ctx := context.Background()
	e.monitor(t, radiohead, "Radiohead", true)
	// One artist is due: the pass checks it and asks for the next round soon.
	e.mb.setDown(true)
	e.svc.releasePass(ctx)
	if got := e.svc.failedRecently(); len(got) != 1 {
		t.Fatalf("failure not remembered: %v", got)
	}
	// While MusicBrainz is down the artist is left alone for an hour instead of being asked in a loop.
	calls := e.mb.count("artist")
	e.svc.releasePass(ctx)
	if e.mb.count("artist") != calls {
		t.Error("asked again at once")
	}
	e.mb.setDown(false)
	*e.now = e.now.Add(2 * time.Hour)
	e.svc.releasePass(ctx)
	var last *time.Time
	if err := e.pool.QueryRow(ctx, `SELECT last_checked_at FROM monitored_artists`).Scan(&last); err != nil || last == nil {
		t.Errorf("checked: %v %v", last, err)
	}
	// Not due again within the interval; the job rests until then.
	if wait := e.svc.releasePass(ctx); wait < time.Minute || wait > releaseIdle {
		t.Errorf("wait %v", wait)
	}
}

func TestUpgradeFormats(t *testing.T) {
	cases := []struct {
		ext, codec string
		br, depth  int
		want       string
	}{
		{"flac", "FLAC", 900, 16, release.FLAC},
		{"flac", "FLAC", 2000, 24, release.FLAC24},
		{"mp3", "MP3", 320, 0, release.MP3320},
		{"mp3", "MP3", 245, 0, release.MP3V0},
		{"mp3", "MP3", 190, 0, release.MP3},
		{"m4a", "ALAC", 900, 16, release.ALAC},
		{"m4a", "AAC", 256, 0, release.AAC256},
		{"m4a", "AAC", 128, 0, release.AAC},
		{"opus", "Opus", 128, 0, release.OGG},
		{"wav", "", 1411, 16, ""},
	}
	for _, c := range cases {
		if got := release.FormatOf(c.ext, c.codec, c.br, c.depth); got != c.want {
			t.Errorf("%s %s %d: %q, want %q", c.ext, c.codec, c.br, got, c.want)
		}
	}
	p := Profile{Formats: []string{release.FLAC24, release.FLAC, release.MP3320}, Cutoff: release.FLAC, Upgrade: true}
	for have, want := range map[string]bool{release.MP3320: true, release.MP3: true, release.FLAC: false, release.FLAC24: false, "": false, release.OGG: true} {
		if upgradeEligible(have, p) != want {
			t.Errorf("eligible(%s) = %v", have, !want)
		}
	}
	p.Upgrade = false
	if upgradeEligible(release.MP3, p) {
		t.Error("profile without upgrades")
	}
	if worstFormat([]fileGroup{{Ext: "flac", BitDepth: 16}, {Ext: "mp3", Bitrate: 320}, {Ext: "wav"}}) != release.MP3320 {
		t.Error("worst format")
	}
}

// libraryTracks gives a library album tracks of a format (without files).
func (e *env) libraryTracks(t *testing.T, albumID int64, format string, bitrate int) {
	t.Helper()
	e.exec(t, `
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, track_no, format, codec, bitrate, search_key)
		SELECT '/music/' || al.id || '/' || n || '.' || $2::text, 1, 1, 't' || n, al.id, al.artist_id, n, $2, upper($2), $3, 't' || n
		  FROM albums al, generate_series(1, 3) n WHERE al.id = $1::bigint`, albumID, format, bitrate)
}

func TestQueueUpgrades(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	mp3 := e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.libraryTracks(t, mp3, "mp3", 320)
	flac := e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	e.libraryTracks(t, flac, "flac", 900)
	old := e.libraryAlbum(t, "Radiohead", radiohead, "Amnesiac", amnesiac)
	e.libraryTracks(t, old, "mp3", 128)
	// OK Computer was imported by Fjolka; Amnesiac was in the library before.
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'OK Computer', 'Radiohead', 'imported', $2)`, okc, e.anna.ID)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'Kid A', 'Radiohead', 'imported', $2)`, kidA, e.anna.ID)

	// Profiles don't allow upgrades by default.
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 0 {
		t.Fatalf("without the flag: %d %v", n, err)
	}
	def, err := e.svc.profile(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateProfile(ctx, def.ID, ProfileInput{Upgrade: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// Only the imported mp3 album is searched again; the FLAC one meets the cutoff and the old one isn't asked for.
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 1 {
		t.Fatalf("with the flag: %d %v", n, err)
	}
	w := func(mbid string) (status string, up bool) {
		_ = e.pool.QueryRow(ctx, `SELECT status, upgrade FROM wanted_albums WHERE release_group_mbid = $1`, mbid).Scan(&status, &up)
		return
	}
	if st, up := w(okc); st != "wanted" || !up {
		t.Errorf("OK Computer: %s %v", st, up)
	}
	if st, up := w(kidA); st != "imported" || up {
		t.Errorf("Kid A: %s %v", st, up)
	}
	if st, _ := w(amnesiac); st != "" {
		t.Errorf("Amnesiac was queued without the library setting: %q", st)
	}
	if n, _ := e.svc.queueUpgrades(ctx); n != 0 {
		t.Errorf("queued again: %d", n)
	}

	// With "upgrades for the whole library" the old album is queued, as an upgrade of something not imported by us.
	if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{UpgradeLibrary: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.queueUpgrades(ctx); err != nil || n != 1 {
		t.Fatalf("library setting: %d %v", n, err)
	}
	var src string
	if err := e.pool.QueryRow(ctx, `SELECT source FROM wanted_albums WHERE release_group_mbid = $1 AND upgrade AND status = 'wanted'`, amnesiac).Scan(&src); err != nil || src != "upgrade" {
		t.Errorf("amnesiac: %q %v", src, err)
	}

	// An admin can ask for one album explicitly, whatever the setting.
	e2 := newEnv(t, true)
	a := e2.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e2.libraryTracks(t, a, "mp3", 320)
	if err := e2.svc.RequestUpgrade(ctx, e2.admin, a); err != nil {
		t.Fatal(err)
	}
	if err := e2.svc.RequestUpgrade(ctx, e2.admin, a); !errors.Is(err, ErrWanted) {
		t.Errorf("second request: %v", err)
	}
	f := e2.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	e2.libraryTracks(t, f, "flac", 900)
	if err := e2.svc.RequestUpgrade(ctx, e2.admin, f); !errors.Is(err, ErrNotBelowCutoff) {
		t.Errorf("flac album: %v", err)
	}
	if err := e2.svc.RequestUpgrade(ctx, e2.admin, 99999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown album: %v", err)
	}
	if st, err := e2.svc.AlbumUpgrade(ctx, a); err != nil || st.Possible || !st.Searching || st.Format != release.MP3320 {
		t.Errorf("state: %+v %v", st, err)
	}
}

func TestUpgradeSearchNeedsABetterRelease(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	a := d.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okcMBID)
	d.libraryTracks(t, a, "mp3", 320)
	d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, primary_type, first_release_date, status, upgrade, source, requested_by)
		VALUES ($1, 'OK Computer', 'Radiohead', 'Album', '1997-05-21', 'wanted', true, 'upgrade_manual', $2)`, okcMBID, d.admin.ID)
	// Only an MP3 320 is on offer: not better than what the library has, so it isn't grabbed.
	r := d.prowlarr.rel(1, "Radiohead - OK Computer (1997) [MP3 320]", "torrent", "a.torrent", 130*mb, 30)
	d.prowlarr.set("radiohead ok computer", r)
	d.prowlarr.set("ok computer", r)
	d.run(t)
	w := d.wanted(t, okcMBID)
	if w.Status != "wanted" || w.Download != nil || w.Detail != "only_rejected" && w.Detail != "no_results" {
		t.Errorf("after the search: %+v", w)
	}
	// Fruitless searches back off for days and finally let the album rest, still in the library.
	if w.NextSearchAt == nil || w.NextSearchAt.Sub(*d.now) < 23*time.Hour {
		t.Errorf("next search: %v", w.NextSearchAt)
	}
	for i := 0; i < maxUpgradeAttempts; i++ {
		d.advance(8 * 24 * time.Hour)
		d.run(t)
	}
	w = d.wanted(t, okcMBID)
	if w.Status != "imported" || w.Upgrade || w.Detail != "upgrade_none" {
		t.Errorf("after giving up: %+v", w)
	}
	var retry *time.Time
	if err := d.pool.QueryRow(ctx, `SELECT upgrade_retry_at FROM wanted_albums`).Scan(&retry); err != nil || retry == nil || !retry.After(*d.now) {
		t.Errorf("rest until: %v %v", retry, err)
	}
}

func TestUpgradeSearchHonoursTheSizeLimit(t *testing.T) {
	d := newDLEnv(t)
	d.configure(t)
	ctx := context.Background()
	a := d.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okcMBID)
	d.libraryTracks(t, a, "mp3", 320)
	d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, primary_type, first_release_date, status, upgrade, source, requested_by)
		VALUES ($1, 'OK Computer', 'Radiohead', 'Album', '1997-05-21', 'wanted', true, 'upgrade_manual', $2)`, okcMBID, d.admin.ID)
	// A FLAC above the usual bound of an album.
	r := d.prowlarr.rel(1, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "a.torrent", 3000*mb, 30)
	d.prowlarr.set("radiohead ok computer", r)
	d.prowlarr.set("ok computer", r)
	def, err := d.svc.profile(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		percent  int
		tooLarge bool
	}{{100, true}, {50, true}, {0, false}, {200, false}} {
		if _, err := d.svc.UpdateProfile(ctx, def.ID, ProfileInput{MaxSizePercent: ptr(c.percent)}); err != nil {
			t.Fatal(err)
		}
		res, err := d.svc.SearchAlbum(ctx, okcMBID)
		if err != nil || len(res.Results) != 1 {
			t.Fatalf("search at %d: %+v %v", c.percent, res, err)
		}
		rej := res.Results[0].Rejections
		if got := len(rej) == 1 && rej[0].Code == release.TooLarge; got != c.tooLarge || !c.tooLarge && len(rej) != 0 {
			t.Errorf("at %d percent: %+v", c.percent, rej)
		}
	}
	// The job takes it with the raised limit.
	d.run(t)
	if w := d.wanted(t, okcMBID); w.Download == nil {
		t.Errorf("not grabbed: %+v", w)
	}
}

func mp3Opts() []string { return []string{"-b:a", "320k"} }

// oldMP3Library puts a scanned MP3 copy of OK Computer in the library and returns its folder and one liked track.
func (e *importEnv) oldMP3Library(t *testing.T) (dir string, likedTrack int64) {
	t.Helper()
	dir = filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	for i, title := range []string{"Airbag", "Paranoid Android", "Karma Police"} {
		testaudio.WriteWith(t, filepath.Join(dir, "0"+string(rune('1'+i))+" - "+title+".mp3"),
			map[string]string{"title": title, "artist": "Radiohead", "album": "OK Computer", "track": string(rune('1' + i))}, mp3Opts()...)
	}
	if err := e.sc.RunPath(context.Background(), e.lib); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE albums SET release_group_mbid = $1`, okcMBID)
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM tracks WHERE path LIKE '%Karma Police.mp3'`).Scan(&likedTrack); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.anna.ID, likedTrack)
	e.exec(t, `INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 'Karma Police', 'Radiohead', 'OK Computer', now(), 1000, 1000, false)`, e.anna.ID, likedTrack)
	return dir, likedTrack
}

func TestImportUpgradeReplacesFilesAndKeepsWhatPeopleDid(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	album, liked := e.oldMP3Library(t)
	e.exec(t, `INSERT INTO dislikes (user_id, track_id) SELECT $1, id FROM tracks WHERE path LIKE '%Airbag.mp3'`, e.anna.ID)
	// The wish was imported earlier, now a better copy is searched.
	e.exec(t, `UPDATE wanted_albums SET upgrade = true, source = 'upgrade_manual'`)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" || code != "" {
		d, _ := e.svc.ImportReview(ctx)
		t.Fatalf("download: %s %q %+v", st, code, d)
	}
	names := listing(album)
	if got := strings.Join(names, ","); got != "01 Airbag.flac,02 Paranoid Android.flac,03 Karma Police.flac,cover.jpg" && !strings.HasPrefix(got, "01 Airbag.flac") {
		t.Errorf("album folder: %s", got)
	}
	for _, f := range listing(album) {
		if strings.HasSuffix(f, ".mp3") {
			t.Errorf("old file left: %s", f)
		}
	}
	if left := listing(e.lib); len(left) > 0 {
		for _, f := range left {
			if strings.Contains(f, ".fjolka-backup") {
				t.Errorf("backup was not removed: %s", f)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(e.lib, ".fjolka-backup-"+itoa(id))); err == nil {
		t.Error("backup folder still there")
	}
	// The library now has the FLAC tracks only, and the like and the play moved to the new track.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE path LIKE '%.mp3'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("mp3 tracks left: %d %v", n, err)
	}
	var likedPath string
	if err := e.pool.QueryRow(ctx, `SELECT t.path FROM likes l JOIN tracks t ON t.id = l.track_id WHERE l.user_id = $1`, e.anna.ID).Scan(&likedPath); err != nil || !strings.HasSuffix(likedPath, "03 Karma Police.flac") {
		t.Errorf("like moved to %q %v", likedPath, err)
	}
	var dislikedPath string
	if err := e.pool.QueryRow(ctx, `SELECT t.path FROM dislikes d JOIN tracks t ON t.id = d.track_id WHERE d.user_id = $1`, e.anna.ID).Scan(&dislikedPath); err != nil || !strings.HasSuffix(dislikedPath, "01 Airbag.flac") {
		t.Errorf("dislike moved to %q %v", dislikedPath, err)
	}
	var playPath string
	if err := e.pool.QueryRow(ctx, `SELECT t.path FROM plays p JOIN tracks t ON t.id = p.track_id`).Scan(&playPath); err != nil || !strings.HasSuffix(playPath, "03 Karma Police.flac") {
		t.Errorf("play moved to %q %v", playPath, err)
	}
	_ = liked
	w := e.wanted(t, okcMBID)
	if w.Status != "imported" || w.Upgrade {
		t.Errorf("wanted: %+v", w)
	}
	ds, _ := e.svc.Downloads(ctx, 0)
	if len(ds) != 1 || ds[0].Summary == nil || ds[0].Summary.Upgrade == nil || ds[0].Summary.Upgrade.From != release.MP3320 || ds[0].Summary.Upgrade.To != release.FLAC || ds[0].Summary.Upgrade.Replaced != 3 {
		t.Errorf("summary: %+v", ds)
	}
}

func TestImportUpgradeFailureKeepsTheOldFiles(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	id := e.completed(t, "torrent", dir)
	album, _ := e.oldMP3Library(t)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	// A file in the way of the temporary name makes writing the second file fail, after the first was copied.
	block := filepath.Join(album, ".fjolka-"+itoa(id)+"-02 Paranoid Android.flac")
	if err := os.MkdirAll(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if st, _ := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s", st)
	}
	rev, _ := e.svc.ImportReview(context.Background())
	if len(rev) != 1 || rev[0].Report.Reasons[0].Code != ReasonWriteFailed {
		t.Errorf("reasons: %+v", rev)
	}
	var mp3s, flacs []string
	for _, f := range listing(album) {
		switch {
		case strings.HasSuffix(f, ".mp3"):
			mp3s = append(mp3s, f)
		case strings.HasSuffix(f, ".flac") && !strings.HasPrefix(f, ".fjolka"):
			flacs = append(flacs, f)
		}
	}
	if len(mp3s) != 3 || len(flacs) != 0 {
		t.Errorf("library after the failure: %v", listing(album))
	}
	if _, err := os.Stat(filepath.Join(e.lib, ".fjolka-backup-"+itoa(id))); err == nil {
		t.Error("an empty backup folder is left")
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM likes`).Scan(&n); err != nil || n != 1 {
		t.Errorf("likes: %d %v", n, err)
	}
}

func TestImportUpgradeNeedsABetterCopy(t *testing.T) {
	e := newImportEnv(t)
	// A FLAC album in the library, an MP3 download: refused unless an admin picked it by hand.
	dir := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	for i, title := range []string{"Airbag", "Paranoid Android", "Karma Police"} {
		testaudio.Write(t, filepath.Join(dir, "0"+string(rune('1'+i))+" - "+title+".flac"), map[string]string{"title": title, "artist": "Radiohead", "album": "OK Computer"})
	}
	if err := e.sc.RunPath(context.Background(), e.lib); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE albums SET release_group_mbid = $1`, okcMBID)
	rip := filepath.Join(e.dl, "mp3")
	for f, title := range map[string]string{"01 airbag.mp3": "Airbag", "02 paranoid android.mp3": "Paranoid Android", "03 karma police.mp3": "Karma Police"} {
		testaudio.WriteWith(t, filepath.Join(rip, f), map[string]string{"title": title, "artist": "radiohead", "album": "ok computer"}, mp3Opts()...)
	}
	id := e.completed(t, "torrent", rip)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	e.run(t)
	// The job chose it, so it doesn't fit and no admin is asked: nothing else is
	// found, the upgrade is given up and the library keeps what it has.
	if st, code := e.status(t, id); st != "failed" || code != "misfit" {
		t.Fatalf("status %s %q", st, code)
	}
	var raw []byte
	var rep ImportReport
	if err := e.pool.QueryRow(context.Background(), `SELECT import_report FROM downloads WHERE id = $1`, id).Scan(&raw); err != nil || json.Unmarshal(raw, &rep) != nil {
		t.Fatalf("report: %s %v", raw, err)
	}
	if len(rep.Reasons) == 0 || rep.Reasons[0].Code != ReasonNotBetter || rep.Reasons[0].Detail != "flac>mp3_320" {
		t.Errorf("reasons: %+v", rep.Reasons)
	}
	if w := e.wanted(t, okcMBID); w.Status != "imported" || w.Upgrade || w.Detail != "upgrade_none" {
		t.Errorf("wanted: %+v", w)
	}
	for _, f := range listing(dir) {
		if strings.HasSuffix(f, ".mp3") {
			t.Errorf("library touched: %s", f)
		}
	}
}

func (e *env) catalogGroup(t *testing.T, mbid, artistMBID, artist, title, primary, date string, rating *float64, votes int, secondary ...string) {
	t.Helper()
	if secondary == nil {
		secondary = []string{}
	}
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_mbids, artist_name, primary_type, secondary_types, first_release_date, rating, rating_votes)
		VALUES ($1, $2, ARRAY[$3::uuid], $4, $5, $6, $7, $8, $9)`, mbid, title, artistMBID, artist, primary, secondary, date, rating, votes)
}

func TestRadarPerPerson(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	const (
		listened = radiohead
		libOnly  = "22222222-2222-4222-8222-222222222222"
		watched  = "33333333-3333-4333-8333-333333333333"
		unknown  = "44444444-4444-4444-8444-444444444444"
	)
	a := e.libraryAlbum(t, "Radiohead", listened, "OK Computer", okc)
	e.libraryTracks(t, a, "flac", 900)
	b := e.libraryAlbum(t, "Library Only", libOnly, "Old Record", "55555555-5555-4555-8555-555555555555")
	e.libraryTracks(t, b, "flac", 900)
	var tid int64
	if err := e.pool.QueryRow(ctx, `SELECT t.id FROM tracks t WHERE t.album_id = $1 LIMIT 1`, a).Scan(&tid); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'Radiohead', 'x', $3, 1, 1, false)`, e.anna.ID, tid, *e.now)
	e.monitor(t, watched, "Watched Artist", true)

	rows := []struct{ id, artist, name, title, primary, date string }{
		{"a0000000-0000-4000-8000-000000000001", listened, "Radiohead", "Fresh Radiohead", "Album", "2026-11-20"},
		{"a0000000-0000-4000-8000-000000000002", listened, "Radiohead", "Next Month EP", "EP", "2027-01-15"},
		{"a0000000-0000-4000-8000-000000000003", listened, "Radiohead", "Too Old", "Album", "2026-09-01"},
		{"a0000000-0000-4000-8000-000000000004", listened, "Radiohead", "Only A Year", "Album", "2026"},
		{"a0000000-0000-4000-8000-000000000005", listened, "Radiohead", "A Single", "Single", "2026-12-01"},
		{"a0000000-0000-4000-8000-000000000006", listened, "Radiohead", "Far Future", "Album", "2028-05-01"},
		{"a0000000-0000-4000-8000-000000000007", libOnly, "Library Only", "Library News", "Album", "2026-12-10"},
		{"a0000000-0000-4000-8000-000000000008", watched, "Watched Artist", "Watched News", "Album", "2026-12-12"},
		{"a0000000-0000-4000-8000-000000000009", unknown, "Unknown Band", "Nobody Knows", "Album", "2026-12-12"},
	}
	for _, r := range rows {
		e.catalogGroup(t, r.id, r.artist, r.name, r.title, r.primary, r.date, nil, 0)
	}
	e.catalogGroup(t, "a0000000-0000-4000-8000-00000000000a", listened, "Radiohead", "Live Thing", "Album", "2026-12-02", nil, 0, "Live")
	// The listened album is wanted already, the library one is in the library.
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ('a0000000-0000-4000-8000-000000000001', 'Fresh Radiohead', 'Radiohead')`)

	items, err := e.svc.Radar(ctx, e.anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Title+"/"+it.Reason+"/"+it.Status)
	}
	// Newest first: the EP of next month, then December, then November.
	want := "Next Month EP/listen/none,Watched News/monitored/none,Library News/library/none,Fresh Radiohead/listen/wanted"
	if strings.Join(got, ",") != want {
		t.Errorf("radar:\n got %v\nwant %s", got, want)
	}
	var radioheadID int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM artists WHERE mbid = $1`, listened).Scan(&radioheadID); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Reason == RadarListen && (it.ArtistLibraryID == nil || *it.ArtistLibraryID != radioheadID) {
			t.Errorf("library artist of %q: %v, want %d", it.Title, it.ArtistLibraryID, radioheadID)
		}
	}
	if !items[0].Upcoming || items[1].Upcoming {
		t.Errorf("upcoming flags: %+v", items)
	}
	// Somebody who listens to nothing still sees the library and the monitored artists, not the listened one's reason.
	items, err = e.svc.Radar(ctx, e.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Reason == RadarListen {
			t.Errorf("admin listens to nothing: %+v", it)
		}
	}
	if len(items) != 4 {
		t.Errorf("admin radar: %d", len(items))
	}
	// The radar is cached for six hours, then rebuilt.
	e.exec(t, `DELETE FROM catalog_release_groups`)
	if items, _ := e.svc.Radar(ctx, e.anna.ID); len(items) != 4 {
		t.Errorf("cache: %d", len(items))
	}
	*e.now = e.now.Add(7 * time.Hour)
	if items, _ := e.svc.Radar(ctx, e.anna.ID); len(items) != 0 {
		t.Errorf("rebuilt: %d", len(items))
	}
}

func TestPickBest(t *testing.T) {
	rg := func(id, primary, date string, rating float64, votes int, sec ...string) ratedGroup {
		g := ratedGroup{groupRef: gref(id, primary, date, sec...), Votes: votes}
		if votes > 0 {
			g.Rating = &rating
		}
		return g
	}
	// Nothing rated: the earliest studio album.
	g, ok := pickBest([]ratedGroup{rg("late", "Album", "2010", 0, 0), rg("first", "Album", "1999-05", 0, 0), rg("live", "Album", "1990", 0, 0, "Live"), rg("ep", "EP", "1980", 0, 0), rg("undated", "Album", "", 0, 0)})
	if !ok || g.MBID != "first" {
		t.Errorf("unrated: %+v", g)
	}
	// A well rated album beats the earlier one; one vote of five stars doesn't beat three well rated votes.
	g, _ = pickBest([]ratedGroup{rg("first", "Album", "1999", 3.2, 20), rg("best", "Album", "2004", 4.6, 40)})
	if g.MBID != "best" {
		t.Errorf("rated: %s", g.MBID)
	}
	g, _ = pickBest([]ratedGroup{rg("one-vote", "Album", "2004", 5, 1), rg("solid", "Album", "2006", 4.4, 30)})
	if g.MBID != "solid" {
		t.Errorf("few votes: %s", g.MBID)
	}
	// Badly rated albums lose against unrated ones.
	g, _ = pickBest([]ratedGroup{rg("bad", "Album", "1990", 2.0, 30), rg("unrated", "Album", "2000", 0, 0)})
	if g.MBID != "unrated" {
		t.Errorf("bad: %s", g.MBID)
	}
	if _, ok := pickBest([]ratedGroup{rg("ep", "EP", "2000", 0, 0), rg("single", "Single", "2001", 0, 0)}); ok {
		t.Error("no studio album")
	}
	if _, ok := pickBest(nil); ok {
		t.Error("nothing")
	}
}

func TestWeekStart(t *testing.T) {
	for in, want := range map[string]string{"2026-12-17": "2026-12-14", "2026-12-14": "2026-12-14", "2026-12-20": "2026-12-14", "2026-12-21": "2026-12-21", "2027-01-01": "2026-12-28"} {
		d, _ := time.Parse("2006-01-02", in)
		if got := weekStart(d.Add(15 * time.Hour)).Format("2006-01-02"); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if minSimilarity(0) <= minSimilarity(2) || minSimilarity(2) <= minSimilarity(4) {
		t.Error("a wider range lowers the threshold")
	}
}

func TestWeeklyDiscovery(t *testing.T) {
	e := newEnv(t, false) // offline: only cached discographies count
	ctx := context.Background()
	a := e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.libraryTracks(t, a, "flac", 900)
	var tid, arID int64
	if err := e.pool.QueryRow(ctx, `SELECT t.id, t.artist_id FROM tracks t WHERE t.album_id = $1 LIMIT 1`, a).Scan(&tid, &arID); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'Radiohead', 'x', $3, 1, 1, false)`, e.anna.ID, tid, *e.now)
	const (
		strong  = "61111111-1111-4111-8111-111111111111"
		weak    = "62222222-2222-4222-8222-222222222222"
		owned   = "63333333-3333-4333-8333-333333333333"
		nocache = "64444444-4444-4444-8444-444444444444"
	)
	own := e.libraryAlbum(t, "Owned Artist", owned, "Owned Album", "65555555-5555-4555-8555-555555555555")
	_ = own
	sim := func(mbid, name string, score float64) {
		e.exec(t, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_mbid, similar_name, score) VALUES ($1, 'listenbrainz', $2::text, $2::uuid, $3, $4)`, arID, mbid, name, score)
	}
	sim(strong, "Strong Match", 0.9)
	sim(weak, "Weak Match", 0.2)
	sim(owned, "Owned Artist", 0.8)
	sim(nocache, "Not Cached", 0.7)
	for _, id := range []string{strong, weak, owned} {
		e.exec(t, `INSERT INTO catalog_artists (mbid, name, discography_fetched_at) VALUES ($1::uuid, $1::text, now()) ON CONFLICT DO NOTHING`, id)
	}
	four, three := 4.6, 3.1
	e.catalogGroup(t, "b0000000-0000-4000-8000-000000000001", strong, "Strong Match", "Debut", "Album", "2001", &three, 10)
	e.catalogGroup(t, "b0000000-0000-4000-8000-000000000002", strong, "Strong Match", "Masterpiece", "Album", "2005", &four, 50)
	e.catalogGroup(t, "b0000000-0000-4000-8000-000000000003", weak, "Weak Match", "Weak Album", "Album", "2003", nil, 0)

	// Default range 2 (threshold 0.3): the weak match and the owned artist are out, the uncached one needs MusicBrainz (offline).
	if err := e.svc.BuildWeekly(ctx, e.anna.ID); err != nil {
		t.Fatal(err)
	}
	w, err := e.svc.Weekly(ctx, e.anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w.Pending || len(w.Items) != 1 || w.Items[0].Title != "Masterpiece" || w.Items[0].Via != "Radiohead" || w.Items[0].Artist != "Strong Match" || w.Items[0].Status != StatusNone {
		t.Fatalf("weekly: %+v", w)
	}
	if w.Week != weekStart(*e.now).Format("2006-01-02") {
		t.Errorf("week: %s", w.Week)
	}
	// A wider range lets the weak match in, but this week's list is not repeated for the artist already picked.
	e.exec(t, `UPDATE users SET discovery_range = 4 WHERE id = $1`, e.anna.ID)
	if err := e.svc.BuildWeekly(ctx, e.anna.ID); err != nil {
		t.Fatal(err)
	}
	w, _ = e.svc.Weekly(ctx, e.anna.ID)
	if len(w.Items) != 2 {
		t.Errorf("wider range: %+v", w.Items)
	}
	// Next week: those two were suggested a week ago and rest; the list is empty but made.
	*e.now = e.now.Add(7 * 24 * time.Hour)
	if got, _ := e.svc.Weekly(ctx, e.anna.ID); !got.Pending {
		t.Error("a new week should be pending")
	}
	if err := e.svc.BuildWeekly(ctx, e.anna.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.Weekly(ctx, e.anna.ID)
	if got.Pending || len(got.Items) != 0 {
		t.Errorf("next week: %+v", got)
	}
	// Someone without history gets an empty list, not an error.
	if err := e.svc.BuildWeekly(ctx, e.admin.ID); err != nil {
		t.Fatal(err)
	}
	// A wished-for album shows its status (the page then offers no button).
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ('b0000000-0000-4000-8000-000000000002', 'Masterpiece', 'Strong Match')`)
	e.exec(t, `INSERT INTO weekly_picks (user_id, week, position, artist_mbid, artist_name, release_group_mbid, title) VALUES ($1, $2, 0, $3, 'Strong Match', 'b0000000-0000-4000-8000-000000000002', 'Masterpiece')`, e.anna.ID, weekStart(*e.now), strong)
	if w, _ := e.svc.Weekly(ctx, e.anna.ID); len(w.Items) != 1 || w.Items[0].Status != StatusWanted {
		t.Errorf("status: %+v", w.Items)
	}
}

func TestArrivals(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	a := e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'OK Computer', 'Radiohead', 'imported', $2)`, okc, e.anna.ID)
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, imported_at) VALUES ($1, 'x', 'g', 'torrent', 'imported', $2)`, okc, e.now.Add(-24*time.Hour))
	// An old arrival, one of somebody else's, and an upgrade don't count.
	e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'Kid A', 'Radiohead', 'imported', $2)`, kidA, e.anna.ID)
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, imported_at) VALUES ($1, 'x', 'g2', 'torrent', 'imported', $2)`, kidA, e.now.Add(-45*24*time.Hour))
	got, err := e.svc.Arrivals(ctx, e.anna.ID)
	if err != nil || len(got) != 1 || got[0].MBID != okc || got[0].Library == nil || got[0].Library.ID != a {
		t.Errorf("arrivals: %+v %v", got, err)
	}
	if got, _ := e.svc.Arrivals(ctx, e.admin.ID); len(got) != 0 {
		t.Errorf("somebody else's: %+v", got)
	}
}
