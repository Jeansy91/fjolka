package acquisition

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Setting keys of the release check and of upgrades, see ReleaseSettings.
const (
	SettingReleaseHours   = "releases.check_hours"
	SettingReleaseEPs     = "releases.auto_eps"
	SettingUpgradeLibrary = "upgrades.library"
	SettingParallel       = "search.parallel"
	SettingSkipCoveredEPs = "releases.skip_covered_eps"

	DefaultReleaseHours = 24
	MinReleaseHours     = 6
	MaxReleaseHours     = 168

	DefaultParallelSearches = 3
	MaxParallelSearches     = 10
)

// ReleaseSettings are the admin's settings for new releases and upgrades.
type ReleaseSettings struct {
	// CheckHours is how often MusicBrainz is asked about each monitored artist.
	CheckHours int `json:"checkHours"`
	// AutoEPs makes new EPs of monitored artists wanted too, not just albums.
	AutoEPs bool `json:"autoEps"`
	// UpgradeLibrary also looks for better copies of albums that were in the
	// library before Fjolka imported anything (needs a profile with upgrades on).
	UpgradeLibrary bool `json:"upgradeLibrary"`
	// ParallelSearches is how many wanted albums are searched at Prowlarr at
	// the same time (1 to MaxParallelSearches).
	ParallelSearches int `json:"parallelSearches"`
	// SkipCoveredEPs keeps EPs whose songs are all on albums of the library
	// from being downloaded automatically.
	SkipCoveredEPs bool `json:"skipCoveredEps"`
}

// ReleaseSettings reads the settings; missing ones have their defaults.
func (s *Service) ReleaseSettings(ctx context.Context) (ReleaseSettings, error) {
	out := ReleaseSettings{CheckHours: DefaultReleaseHours, ParallelSearches: DefaultParallelSearches}
	h, err := s.settings.Get(ctx, SettingReleaseHours, strconv.Itoa(DefaultReleaseHours))
	if err != nil {
		return out, err
	}
	if n, err := strconv.Atoi(h); err == nil && n >= MinReleaseHours && n <= MaxReleaseHours {
		out.CheckHours = n
	}
	eps, err := s.settings.Get(ctx, SettingReleaseEPs, "0")
	if err != nil {
		return out, err
	}
	lib, err := s.settings.Get(ctx, SettingUpgradeLibrary, "0")
	if err != nil {
		return out, err
	}
	out.AutoEPs, out.UpgradeLibrary = eps == "1", lib == "1"
	skip, err := s.settings.Get(ctx, SettingSkipCoveredEPs, "1")
	if err != nil {
		return out, err
	}
	out.SkipCoveredEPs = skip == "1"
	par, err := s.settings.Get(ctx, SettingParallel, strconv.Itoa(DefaultParallelSearches))
	if err != nil {
		return out, err
	}
	if n, err := strconv.Atoi(par); err == nil && n >= 1 && n <= MaxParallelSearches {
		out.ParallelSearches = n
	}
	return out, nil
}

// ReleaseInput changes the settings; nil fields stay as they are.
type ReleaseInput struct {
	CheckHours       *int  `json:"checkHours"`
	AutoEPs          *bool `json:"autoEps"`
	UpgradeLibrary   *bool `json:"upgradeLibrary"`
	ParallelSearches *int  `json:"parallelSearches"`
	SkipCoveredEPs   *bool `json:"skipCoveredEps"`
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// SetReleaseSettings validates and stores the settings.
func (s *Service) SetReleaseSettings(ctx context.Context, in ReleaseInput) (ReleaseSettings, error) {
	if in.CheckHours != nil && (*in.CheckHours < MinReleaseHours || *in.CheckHours > MaxReleaseHours) {
		return ReleaseSettings{}, ErrBadSettings
	}
	if in.ParallelSearches != nil && (*in.ParallelSearches < 1 || *in.ParallelSearches > MaxParallelSearches) {
		return ReleaseSettings{}, ErrBadSettings
	}
	var err error
	if in.CheckHours != nil {
		err = errors.Join(err, s.settings.Set(ctx, SettingReleaseHours, strconv.Itoa(*in.CheckHours)))
	}
	if in.AutoEPs != nil {
		err = errors.Join(err, s.settings.Set(ctx, SettingReleaseEPs, flag(*in.AutoEPs)))
	}
	if in.UpgradeLibrary != nil {
		err = errors.Join(err, s.settings.Set(ctx, SettingUpgradeLibrary, flag(*in.UpgradeLibrary)))
	}
	if in.ParallelSearches != nil {
		err = errors.Join(err, s.settings.Set(ctx, SettingParallel, strconv.Itoa(*in.ParallelSearches)))
	}
	if in.SkipCoveredEPs != nil {
		err = errors.Join(err, s.settings.Set(ctx, SettingSkipCoveredEPs, flag(*in.SkipCoveredEPs)))
	}
	if err != nil {
		return ReleaseSettings{}, err
	}
	s.wakeSearch()
	s.KickReleases()
	return s.ReleaseSettings(ctx)
}

// ---- detecting new releases -------------------------------------------------

// groupRef is a release group of an artist as the check sees it.
type groupRef struct {
	MBID      string
	Title     string
	Artist    string
	Primary   string
	Secondary []string
	Date      string
}

// watched reports whether the radar and the auto-want care about the group:
// albums and EPs without a secondary type (no live albums, compilations, remixes).
func (g groupRef) watched() bool {
	return (g.Primary == "Album" || g.Primary == "EP") && len(g.Secondary) == 0
}

// detection is what a check found.
type detection struct {
	// Events are the new (or upcoming) releases.
	Events []groupRef
	// Known is the list to store: every dated group that is still at MusicBrainz.
	Known []string
}

// detectReleases tells which release groups are new for a monitored artist.
//
// A group is new when it has a date, wasn't known at the last check and is
// an album or EP. The first check of an artist (known is empty and firstCheck
// is set) only records what is there and reports just the releases that are
// still to come, so adding an artist doesn't flood the radar with their
// catalogue. Later, a group counts when its date isn't before the day the
// artist was added: a late addition of an old record is no news. Partial dates
// give the benefit of the doubt ("2026" is new in 2026).
// Groups without a date stay unknown, so they are judged once MusicBrainz dates them.
func detectReleases(groups []groupRef, known []string, firstCheck bool, added, now time.Time) detection {
	have := make(map[string]bool, len(known))
	for _, k := range known {
		have[k] = true
	}
	var out detection
	for _, g := range groups {
		d, ok := parseRelDate(g.Date)
		if !ok {
			continue
		}
		out.Known = append(out.Known, g.MBID)
		if have[g.MBID] || !g.watched() {
			continue
		}
		if firstCheck {
			if d.Upcoming(now) {
				out.Events = append(out.Events, g)
			}
			continue
		}
		if d.NotBefore(added) {
			out.Events = append(out.Events, g)
		}
	}
	sort.Strings(out.Known)
	return out
}

// monitoredRow is a monitored artist as the check needs it.
type monitoredRow struct {
	MBID       string
	Name       string
	Added      time.Time
	Known      []string
	LastCheck  *time.Time
	MonitorNew bool
}

func (s *Service) monitoredRow(ctx context.Context, mbid string) (monitoredRow, error) {
	var m monitoredRow
	err := s.pool.QueryRow(ctx, `
		SELECT artist_mbid::text, name, added_at, known_groups::text[], last_checked_at, monitor_new
		  FROM monitored_artists WHERE artist_mbid = $1`, mbid).
		Scan(&m.MBID, &m.Name, &m.Added, &m.Known, &m.LastCheck, &m.MonitorNew)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// groupsOf reads the cached release groups of an artist.
func (s *Service) groupsOf(ctx context.Context, mbid string) ([]groupRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT mbid::text, title, artist_name, primary_type, secondary_types, first_release_date
		  FROM catalog_release_groups WHERE artist_mbids @> ARRAY[$1::uuid] ORDER BY first_release_date, mbid`, mbid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []groupRef
	for rows.Next() {
		var g groupRef
		if err := rows.Scan(&g.MBID, &g.Title, &g.Artist, &g.Primary, &g.Secondary, &g.Date); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CheckReleases asks MusicBrainz for the discography of a monitored artist,
// records new and upcoming releases and makes due ones wanted, and with
// monitor_past the older albums too. The artist must be monitored (ErrNotFound
// otherwise).
func (s *Service) CheckReleases(ctx context.Context, mbid string) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	m, err := s.monitoredRow(ctx, mbid)
	if err != nil {
		return err
	}
	if err := s.refreshDiscography(ctx, mbid, true); err != nil {
		return err
	}
	groups, err := s.groupsOf(ctx, mbid)
	if err != nil {
		return err
	}
	det := detectReleases(groups, m.Known, m.LastCheck == nil && len(m.Known) == 0, m.Added, s.now())
	cfg, err := s.ReleaseSettings(ctx)
	if err != nil {
		return err
	}
	titles, err := s.libraryTitles(ctx, mbid)
	if err != nil {
		return err
	}
	inLibrary := make(map[string]bool, len(titles))
	for _, t := range titles {
		inLibrary[t.key] = true
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	for _, g := range det.Events {
		if _, err := tx.Exec(ctx, `
			INSERT INTO release_events (release_group_mbid, artist_mbid, artist_name, title, primary_type, first_release_date, detected_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7) ON CONFLICT (release_group_mbid) DO NOTHING`,
			g.MBID, mbid, g.Artist, g.Title, g.Primary, g.Date, s.now()); err != nil {
			return err
		}
	}
	// Title, type and date of events that are still waiting follow MusicBrainz.
	if _, err := tx.Exec(ctx, `
		UPDATE release_events e SET title = c.title, primary_type = c.primary_type, first_release_date = c.first_release_date
		  FROM catalog_release_groups c
		 WHERE c.mbid = e.release_group_mbid AND e.artist_mbid = $1 AND e.handled_at IS NULL
		   AND (e.title, e.primary_type, e.first_release_date) IS DISTINCT FROM (c.title, c.primary_type, c.first_release_date)`, mbid); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE monitored_artists SET known_groups = $2::uuid[], last_checked_at = $3 WHERE artist_mbid = $1`,
		mbid, nonNil(det.Known), s.now()); err != nil {
		return err
	}
	older, err := s.queuePast(ctx, tx, mbid, pastCheck{groups: groups, known: m.Known, events: det.Events, inLibrary: inLibrary, eps: cfg.AutoEPs})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if older > 0 {
		s.log.Info("older albums of a monitored artist are wanted", "artist", m.Name, "count", older)
		s.Kick()
	}
	if len(det.Events) > 0 {
		s.log.Info("new releases of a monitored artist", "artist", m.Name, "count", len(det.Events))
	}
	_, err = s.handleReleaseEvents(ctx)
	return err
}

// handleReleaseEvents makes the releases wanted whose day has come: albums of
// monitored artists with monitor_new on, and EPs when the setting allows. The
// albums are wanted on behalf of whoever added the artist (an admin, or a
// member whose request was approved), without a request of their own, so no quota is used.
// Events that need nothing are marked handled too. It returns how many albums became wanted.
func (s *Service) handleReleaseEvents(ctx context.Context) (int, error) {
	cfg, err := s.ReleaseSettings(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT e.release_group_mbid::text, e.title, e.artist_mbid::text, e.artist_name, e.primary_type, e.first_release_date, m.monitor_new, m.added_by
		  FROM release_events e JOIN monitored_artists m ON m.artist_mbid = e.artist_mbid
		 WHERE e.handled_at IS NULL ORDER BY e.first_release_date, e.release_group_mbid`)
	if err != nil {
		return 0, err
	}
	type due struct {
		g       groupRef
		artist  string
		monitor bool
		by      *int64
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.g.MBID, &d.g.Title, &d.artist, &d.g.Artist, &d.g.Primary, &d.g.Date, &d.monitor, &d.by); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, d := range list {
		rd, ok := parseRelDate(d.g.Date)
		if !ok || rd.Upcoming(s.now()) {
			continue
		}
		wanted := false
		if d.monitor && (d.g.Primary == "Album" || (d.g.Primary == "EP" && cfg.AutoEPs)) {
			tag, err := s.pool.Exec(ctx, `
				INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source, added_at, status_changed_at)
				SELECT $1::uuid, $2, $3::uuid, $4, $5, $6, $7::bigint, 'new_release', $8::timestamptz, $8::timestamptz
				 WHERE NOT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid)
				   AND NOT EXISTS (SELECT 1 FROM deleted_albums WHERE release_group_mbid = $1::uuid)
				   AND NOT EXISTS (SELECT 1 FROM skipped_eps WHERE release_group_mbid = $1::uuid)
				ON CONFLICT DO NOTHING`, d.g.MBID, d.g.Title, d.artist, d.g.Artist, d.g.Primary, d.g.Date, d.by, s.now())
			if err != nil {
				return n, err
			}
			wanted = tag.RowsAffected() > 0
		}
		if _, err := s.pool.Exec(ctx, `UPDATE release_events SET handled_at = $2, auto_wanted = $3 WHERE release_group_mbid = $1`, d.g.MBID, s.now(), wanted); err != nil {
			return n, err
		}
		if wanted {
			n++
			s.log.Info("new release is wanted", "album", d.g.Title, "artist", d.g.Artist)
		}
	}
	if n > 0 {
		s.Kick()
	}
	return n, nil
}

// ---- listing -----------------------------------------------------------------

// ReleaseEvent is a new or upcoming release of a monitored artist.
type ReleaseEvent struct {
	Album
	DetectedAt time.Time `json:"detectedAt"`
	// Upcoming is true while the release date is in the future.
	Upcoming bool `json:"upcoming"`
	// AutoWanted is true when Fjolka made the album wanted by itself.
	AutoWanted bool `json:"autoWanted"`
}

// ReleaseList is what the wishes page shows about monitored artists.
type ReleaseList struct {
	// Upcoming are releases dated in the future, soonest first.
	Upcoming []ReleaseEvent `json:"upcoming"`
	// Recent are releases found in the last eight weeks, newest first.
	Recent []ReleaseEvent `json:"recent"`
}

// recentWindow is how long a release counts as "new".
const recentWindow = 56 * 24 * time.Hour

// Releases lists upcoming and recent releases of the monitored artists.
func (s *Service) Releases(ctx context.Context) (ReleaseList, error) {
	return s.releaseLists(ctx, true)
}

// ReleasesPage pages one of the lists of Releases: kind is "upcoming" or
// "recent" (not capped here, the eight weeks bound it); the limit defaults to 50.
func (s *Service) ReleasesPage(ctx context.Context, kind string, limit int, cursor string) (Paged[ReleaseEvent], error) {
	if kind != "upcoming" && kind != "recent" {
		return Paged[ReleaseEvent]{}, ErrBadFilter
	}
	p, err := newPageSpec(limit, cursor, 50, 200)
	if err != nil {
		return Paged[ReleaseEvent]{}, err
	}
	l, err := s.releaseLists(ctx, false)
	if err != nil {
		return Paged[ReleaseEvent]{}, err
	}
	if kind == "upcoming" {
		return slice(p, l.Upcoming), nil
	}
	return slice(p, l.Recent), nil
}

func (s *Service) releaseLists(ctx context.Context, capRecent bool) (ReleaseList, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.release_group_mbid::text, e.title, e.artist_name, e.artist_mbid::text, e.primary_type, e.first_release_date, e.detected_at, e.auto_wanted
		  FROM release_events e JOIN monitored_artists m ON m.artist_mbid = e.artist_mbid
		 WHERE e.handled_at IS NULL OR e.detected_at > $1 ORDER BY e.detected_at DESC, e.release_group_mbid`, s.now().Add(-recentWindow))
	if err != nil {
		return ReleaseList{}, err
	}
	var all []ReleaseEvent
	for rows.Next() {
		var ev ReleaseEvent
		a := &ev.Album
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.ArtistMBID, &a.PrimaryType, &a.FirstReleaseDate, &ev.DetectedAt, &ev.AutoWanted); err != nil {
			rows.Close()
			return ReleaseList{}, err
		}
		a.SecondaryTypes, a.Status = []string{}, StatusNone
		if len(a.FirstReleaseDate) >= 4 {
			if y, ok := atoi(a.FirstReleaseDate[:4]); ok {
				a.Year = &y
			}
		}
		if d, ok := parseRelDate(a.FirstReleaseDate); ok {
			ev.Upcoming = d.Upcoming(s.now())
		}
		all = append(all, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ReleaseList{}, err
	}
	albums := make([]Album, len(all))
	for i := range all {
		albums[i] = all[i].Album
	}
	if err := s.markAlbums(ctx, albums, nil); err != nil {
		return ReleaseList{}, err
	}
	out := ReleaseList{Upcoming: []ReleaseEvent{}, Recent: []ReleaseEvent{}}
	for i, ev := range all {
		ev.Album = albums[i]
		if ev.Upcoming {
			out.Upcoming = append(out.Upcoming, ev)
		} else if ev.DetectedAt.After(s.now().Add(-recentWindow)) {
			out.Recent = append(out.Recent, ev)
		}
	}
	sort.SliceStable(out.Upcoming, func(i, j int) bool { return out.Upcoming[i].FirstReleaseDate < out.Upcoming[j].FirstReleaseDate })
	if capRecent && len(out.Recent) > 30 {
		out.Recent = out.Recent[:30]
	}
	return out, nil
}

// ---- the job -------------------------------------------------------------------

const (
	// releaseIdle is how long the release job rests when nothing is due.
	releaseIdle = 30 * time.Minute
	// releasePause separates two artists, on top of the MusicBrainz rate limit,
	// so a long list is spread out instead of asked in one burst.
	releasePause = 10 * time.Second
	// releaseRetry is how long an artist is left alone after a failed check.
	releaseRetry = time.Hour
)

// KickReleases wakes the release job, for example after an artist was added.
func (s *Service) KickReleases() {
	select {
	case s.releaseWake <- struct{}{}:
	default:
	}
}

// RunReleases is the job that watches monitored artists: each is checked once
// per interval (a new artist, or one whose older albums are to be loaded,
// right away), one at a time. Between checks it
// refreshes the discographies of artists people listen to (once a week each),
// which feeds the release radar. It returns when ctx ends.
func (s *Service) RunReleases(ctx context.Context) {
	for {
		wait := s.releasePass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.releaseWake:
		case <-time.After(wait):
		}
	}
}

// failedRecently lists the artists whose check failed less than releaseRetry ago.
func (s *Service) failedRecently() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for k, at := range s.releaseFail {
		if s.now().Sub(at) < releaseRetry {
			out = append(out, k)
		} else {
			delete(s.releaseFail, k)
		}
	}
	return out
}

func (s *Service) noteReleaseFail(mbid string, err error) {
	if err == nil {
		s.mu.Lock()
		delete(s.releaseFail, mbid)
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	if s.releaseFail == nil {
		s.releaseFail = map[string]time.Time{}
	}
	s.releaseFail[mbid] = s.now()
	s.mu.Unlock()
}

// releasePass does one step of the job and returns how long to wait before the next.
func (s *Service) releasePass(ctx context.Context) time.Duration {
	if _, err := s.handleReleaseEvents(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("handle new releases", "err", err)
	}
	if !s.online || s.mb == nil {
		return releaseIdle
	}
	cfg, err := s.ReleaseSettings(ctx)
	if err != nil {
		return releaseIdle
	}
	interval := time.Duration(cfg.CheckHours) * time.Hour
	skip := nonNil(s.failedRecently())

	var mbid string
	err = s.pool.QueryRow(ctx, `
		SELECT artist_mbid::text FROM monitored_artists
		 WHERE (last_checked_at IS NULL OR last_checked_at < $1 OR (monitor_past AND past_loaded_at IS NULL))
		   AND artist_mbid <> ALL($2::uuid[])
		 ORDER BY (last_checked_at IS NULL) DESC, (monitor_past AND past_loaded_at IS NULL) DESC, last_checked_at, added_at LIMIT 1`, s.now().Add(-interval), skip).Scan(&mbid)
	switch {
	case err == nil:
		cerr := s.CheckReleases(ctx, mbid)
		s.noteReleaseFail(mbid, cerr)
		if cerr != nil && ctx.Err() == nil {
			s.log.Warn("check for new releases failed", "artist", mbid, "err", cerr)
		}
		return s.releasePause
	case !errors.Is(err, pgx.ErrNoRows):
		return releaseIdle
	}

	// Nothing monitored is due: keep the discographies of the artists people listen to fresh.
	err = s.pool.QueryRow(ctx, `
		SELECT ar.mbid::text FROM artists ar LEFT JOIN catalog_artists c ON c.mbid = ar.mbid
		 WHERE ar.mbid IS NOT NULL AND ar.mbid <> $4::uuid AND ar.mbid <> ALL($2::uuid[])
		   AND (c.discography_fetched_at IS NULL OR c.discography_fetched_at < $1)
		   AND NOT EXISTS (SELECT 1 FROM monitored_artists m WHERE m.artist_mbid = ar.mbid)
		   AND (EXISTS (SELECT 1 FROM tracks t JOIN plays p ON p.track_id = t.id WHERE t.artist_id = ar.id AND NOT p.skipped AND p.started_at > $3)
		        OR EXISTS (SELECT 1 FROM tracks t JOIN likes l ON l.track_id = t.id WHERE t.artist_id = ar.id))
		 ORDER BY c.discography_fetched_at NULLS FIRST, ar.id LIMIT 1`,
		s.now().Add(-DiscographyTTL), skip, s.now().AddDate(-1, 0, 0), musicbrainz.VariousArtistsID).Scan(&mbid)
	if err == nil {
		rerr := s.refreshDiscography(ctx, mbid, false)
		s.noteReleaseFail(mbid, rerr)
		if rerr != nil && ctx.Err() == nil {
			s.log.Warn("refresh discography for the radar failed", "artist", mbid, "err", rerr)
		}
		return s.releasePause
	}
	var next *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT min(last_checked_at) FROM monitored_artists WHERE last_checked_at IS NOT NULL`).Scan(&next); err == nil && next != nil {
		return min(max(next.Add(interval).Sub(s.now()), time.Minute), releaseIdle)
	}
	return releaseIdle
}
