package acquisition

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/release"
)

var (
	// ErrNotBelowCutoff means the album in the library meets the cutoff of its profile.
	ErrNotBelowCutoff = errors.New("the album already meets the cutoff of its quality profile")
	// ErrUnknownQuality means the format of the album's files isn't one a profile knows (WAV, APE ...).
	ErrUnknownQuality = errors.New("the quality of the album's files is unknown")
)

const (
	// upgradeScanEvery is how often the job looks for albums to upgrade.
	upgradeScanEvery = time.Hour
	// maxActiveUpgrades limits upgrades searched or downloaded at the same time.
	maxActiveUpgrades = 5
	// upgradesPerScan limits how many upgrades one scan starts.
	upgradesPerScan = 3
	// maxUpgradeAttempts is the number of fruitless searches after which an
	// album rests until upgradeRest has passed.
	maxUpgradeAttempts = 4
	upgradeRest        = 30 * 24 * time.Hour
)

// upgradeBackoff is the wait after a fruitless search for an upgrade: better
// copies don't appear within hours, and the album is in the library anyway.
func upgradeBackoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 24 * time.Hour
	case attempts == 2:
		return 3 * 24 * time.Hour
	}
	return 7 * 24 * time.Hour
}

// fileGroup is the aggregate of the tracks of one album that share a file format.
type fileGroup struct {
	Ext, Codec string
	Bitrate    int
	BitDepth   int
}

// worstFormat is the lowest quality among the groups (by the global order).
// Groups of formats no profile knows are ignored; "" when nothing is left.
func worstFormat(groups []fileGroup) string {
	worst, rank := "", -1
	for _, g := range groups {
		f := release.FormatOf(g.Ext, g.Codec, g.Bitrate, g.BitDepth)
		if r := release.Rank(f); r > rank {
			worst, rank = f, r
		}
	}
	return worst
}

// albumFormat is the format of the library album of a release group: the
// worst of its files, so a mixed album counts as the lower quality.
func (s *Service) albumFormat(ctx context.Context, group string) (string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.format, coalesce(t.codec, ''), coalesce(round(avg(t.bitrate))::int, 0), coalesce(max(t.bit_depth), 0)
		  FROM tracks t JOIN albums a ON a.id = t.album_id WHERE a.release_group_mbid = $1
		 GROUP BY t.format, coalesce(t.codec, '')`, group)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var gs []fileGroup
	for rows.Next() {
		var g fileGroup
		if err := rows.Scan(&g.Ext, &g.Codec, &g.Bitrate, &g.BitDepth); err != nil {
			return "", err
		}
		gs = append(gs, g)
	}
	return worstFormat(gs), rows.Err()
}

// upgradeEligible says whether an album of this format should be searched
// again with this profile: the profile allows upgrades and the album is below its cutoff.
func upgradeEligible(have string, p Profile) bool {
	return p.Upgrade && release.BelowCutoff(have, p.release())
}

// albumClean says whether the album of a release group in the library is a
// clean, edited or censored edition, judged by its title ("Album (Clean
// Version)"). The scanner doesn't keep the MusicBrainz release or tags like
// ITUNESADVISORY, so an edition that isn't named in the title isn't noticed.
func (s *Service) albumClean(ctx context.Context, group string) (bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.title, ar.name FROM albums a JOIN artists ar ON ar.id = coalesce(a.credited_artist_id, a.artist_id) WHERE a.release_group_mbid = $1`, group)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var title, artist string
		if err := rows.Scan(&title, &artist); err != nil {
			return false, err
		}
		if edition.OfAlbumTitle(title, artist) == edition.Clean {
			return true, nil
		}
	}
	return false, rows.Err()
}

// editionUpgrade says whether a download of the given edition replaces a clean
// album of the library: it has to be marked explicit and not be worse in format.
func editionUpgrade(haveClean bool, haveFormat, newFormat string, newEdition edition.Kind) bool {
	return haveClean && newEdition == edition.Explicit && !release.Better(haveFormat, newFormat)
}

// defaultProfileOf returns the profile an album uses: its own, else the default.
func (s *Service) defaultProfileOf(ctx context.Context, id *int64) (Profile, error) {
	return s.profileFor(ctx, wantedRow{ProfileID: id})
}

// maybeQueueUpgrades runs queueUpgrades at most once an hour.
func (s *Service) maybeQueueUpgrades(ctx context.Context) {
	s.mu.Lock()
	due := s.now().Sub(s.lastUpgradeScan) >= upgradeScanEvery
	if due {
		s.lastUpgradeScan = s.now()
	}
	s.mu.Unlock()
	if !due {
		return
	}
	if n, err := s.queueUpgrades(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("look for albums to upgrade", "err", err)
	} else if n > 0 {
		s.Kick()
	}
}

// queueUpgrades makes albums wanted again that are below the cutoff of a
// profile with upgrades on. Candidates are albums Fjolka imported (whose profile
// is the album's own or the default), albums an admin asked to upgrade, and,
// with the setting "upgrades for the whole library", albums that were there
// before (judged by the default profile). At most upgradesPerScan start at a
// time, and never more than maxActiveUpgrades are under way. It returns how many started.
func (s *Service) queueUpgrades(ctx context.Context) (int, error) {
	profiles, err := s.Profiles(ctx)
	if err != nil {
		return 0, err
	}
	var def *Profile
	anyUp := false
	byID := map[int64]Profile{}
	for i, p := range profiles {
		byID[p.ID] = p
		if p.Default {
			def = &profiles[i]
		}
		anyUp = anyUp || p.Upgrade
	}
	if !anyUp {
		return 0, nil
	}
	cfg, err := s.ReleaseSettings(ctx)
	if err != nil {
		return 0, err
	}
	var active int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM wanted_albums WHERE upgrade AND status IN `+ActiveWantedSQL).Scan(&active); err != nil {
		return 0, err
	}
	budget := min(upgradesPerScan, maxActiveUpgrades-active)
	if budget <= 0 {
		return 0, nil
	}
	profileOf := func(id *int64) *Profile {
		if id != nil {
			if p, ok := byID[*id]; ok {
				return &p
			}
		}
		return def
	}

	started := 0
	// Albums Fjolka imported (or an admin marked for an upgrade).
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text, quality_profile_id FROM wanted_albums
		 WHERE status = 'imported' AND NOT upgrade AND (upgrade_retry_at IS NULL OR upgrade_retry_at <= $1)
		   AND (source <> 'upgrade' OR $2::boolean)
		 ORDER BY upgrade_retry_at NULLS FIRST, status_changed_at LIMIT 200`, s.now(), cfg.UpgradeLibrary)
	if err != nil {
		return 0, err
	}
	type cand struct {
		mbid    string
		profile *int64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.mbid, &c.profile); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, c := range cands {
		if started >= budget {
			return started, nil
		}
		p := profileOf(c.profile)
		if p == nil || !p.Upgrade {
			continue
		}
		have, err := s.albumFormat(ctx, c.mbid)
		if err != nil {
			return started, err
		}
		if !upgradeEligible(have, *p) {
			if !p.PreferExplicit {
				continue
			}
			if clean, err := s.albumClean(ctx, c.mbid); err != nil {
				return started, err
			} else if !clean {
				continue
			}
		}
		tag, err := s.pool.Exec(ctx, `
			UPDATE wanted_albums SET status = 'wanted', upgrade = true, status_detail = '', search_attempts = 0, next_search_at = NULL,
			       upgrade_retry_at = NULL, status_changed_at = $2
			 WHERE release_group_mbid = $1 AND status = 'imported' AND NOT upgrade`, c.mbid, s.now())
		if err != nil {
			return started, err
		}
		if tag.RowsAffected() > 0 {
			started++
			s.log.Info("looking for a better copy", "album", c.mbid, "have", have)
		}
	}
	if !cfg.UpgradeLibrary || def == nil || !def.Upgrade || started >= budget {
		return started, nil
	}

	// Albums that were in the library before: all of them, judged by the default profile.
	grows, err := s.pool.Query(ctx, `
		SELECT a.release_group_mbid::text, t.format, coalesce(t.codec, ''), coalesce(round(avg(t.bitrate))::int, 0), coalesce(max(t.bit_depth), 0)
		  FROM tracks t JOIN albums a ON a.id = t.album_id
		 WHERE a.release_group_mbid IS NOT NULL AND NOT EXISTS (SELECT 1 FROM wanted_albums w WHERE w.release_group_mbid = a.release_group_mbid)
		 GROUP BY a.release_group_mbid, t.format, coalesce(t.codec, '')`)
	if err != nil {
		return started, err
	}
	byGroup := map[string][]fileGroup{}
	for grows.Next() {
		var id string
		var g fileGroup
		if err := grows.Scan(&id, &g.Ext, &g.Codec, &g.Bitrate, &g.BitDepth); err != nil {
			grows.Close()
			return started, err
		}
		byGroup[id] = append(byGroup[id], g)
	}
	grows.Close()
	if err := grows.Err(); err != nil {
		return started, err
	}
	var ids []string
	for id, gs := range byGroup {
		if upgradeEligible(worstFormat(gs), *def) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if started >= budget {
			break
		}
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, source, upgrade, added_at, status_changed_at)
			SELECT $1::uuid, al.title, ar.mbid, ar.name, coalesce(c.primary_type, ''), coalesce(c.first_release_date, ''), 'upgrade', true, $2::timestamptz, $2::timestamptz
			  FROM albums al JOIN artists ar ON ar.id = coalesce(al.credited_artist_id, al.artist_id) LEFT JOIN catalog_release_groups c ON c.mbid = al.release_group_mbid
			 WHERE al.release_group_mbid = $1::uuid ORDER BY al.id LIMIT 1
			ON CONFLICT DO NOTHING`, id, s.now())
		if err != nil {
			return started, err
		}
		if tag.RowsAffected() > 0 {
			started++
			s.log.Info("looking for a better copy of an album in the library", "album", id, "have", worstFormat(byGroup[id]))
		}
	}
	return started, nil
}

// RequestUpgrade lets an admin ask for a better copy of an album in the
// library. It works whether or not the profile has upgrades on, as long as the
// album is below the profile's cutoff. ErrNotFound for unknown albums, ErrNoMBID
// for albums without a release group, ErrNotBelowCutoff and ErrUnknownQuality,
// ErrWanted while the album is being searched or downloaded.
func (s *Service) RequestUpgrade(ctx context.Context, who Actor, albumID int64) error {
	var group *string
	var title, artist string
	var artistMBID *string
	err := s.pool.QueryRow(ctx, `
		SELECT al.release_group_mbid::text, al.title, ar.name, ar.mbid::text FROM albums al JOIN artists ar ON ar.id = coalesce(al.credited_artist_id, al.artist_id) WHERE al.id = $1`, albumID).
		Scan(&group, &title, &artist, &artistMBID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if group == nil {
		return ErrNoMBID
	}
	have, err := s.albumFormat(ctx, *group)
	if err != nil {
		return err
	}
	if have == "" {
		return ErrUnknownQuality
	}
	var profileID *int64
	var status string
	err = s.pool.QueryRow(ctx, `SELECT quality_profile_id, status FROM wanted_albums WHERE release_group_mbid = $1`, *group).Scan(&profileID, &status)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	p, err := s.defaultProfileOf(ctx, profileID)
	if err != nil {
		return err
	}
	if !release.BelowCutoff(have, p.release()) {
		clean := false
		if p.PreferExplicit {
			if clean, err = s.albumClean(ctx, *group); err != nil {
				return err
			}
		}
		if !clean {
			return ErrNotBelowCutoff
		}
	}
	if exists {
		if status != "imported" {
			return ErrWanted
		}
		_, err = s.pool.Exec(ctx, `
			UPDATE wanted_albums SET status = 'wanted', upgrade = true, status_detail = '', search_attempts = 0, next_search_at = NULL,
			       upgrade_retry_at = NULL, status_changed_at = $2 WHERE release_group_mbid = $1`, *group, s.now())
	} else {
		_, err = s.pool.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source, upgrade, added_at, status_changed_at)
			SELECT $1::uuid, $2, $3::uuid, $4, coalesce(c.primary_type, ''), coalesce(c.first_release_date, ''), $5::bigint, 'upgrade_manual', true, $6::timestamptz, $6::timestamptz
			  FROM (SELECT 1) x LEFT JOIN catalog_release_groups c ON c.mbid = $1::uuid`, *group, title, artistMBID, artist, who.ID, s.now())
	}
	if err != nil {
		return err
	}
	s.Kick()
	return nil
}

// UpgradeState tells an admin whether an album of the library could be upgraded.
type UpgradeState struct {
	// Format is the album's quality as a format code, "" when unknown.
	Format      string `json:"format"`
	FormatLabel string `json:"formatLabel"`
	// Cutoff is the target of the album's profile, as a format code.
	Cutoff string `json:"cutoff"`
	// Possible is true when RequestUpgrade would start a search.
	Possible bool `json:"possible"`
	// Clean is true when the album is a clean, edited or censored edition and
	// the profile prefers explicit ones: an upgrade looks for the explicit edition.
	Clean bool `json:"clean"`
	// Searching is true while a better copy is searched or downloaded.
	Searching bool `json:"searching"`
}

// AlbumUpgrade reports the quality state of a library album.
func (s *Service) AlbumUpgrade(ctx context.Context, albumID int64) (UpgradeState, error) {
	var st UpgradeState
	var group *string
	err := s.pool.QueryRow(ctx, `SELECT release_group_mbid::text FROM albums WHERE id = $1`, albumID).Scan(&group)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil || group == nil {
		return st, err
	}
	if st.Format, err = s.albumFormat(ctx, *group); err != nil {
		return st, err
	}
	var profileID *int64
	var status string
	var upgrade bool
	err = s.pool.QueryRow(ctx, `SELECT quality_profile_id, status, upgrade FROM wanted_albums WHERE release_group_mbid = $1`, *group).Scan(&profileID, &status, &upgrade)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return st, err
	}
	p, err := s.defaultProfileOf(ctx, profileID)
	if err != nil {
		return st, err
	}
	st.Cutoff = p.Cutoff
	if st.Cutoff == "" && len(p.Formats) > 0 {
		st.Cutoff = p.Formats[0]
	}
	if st.Format != "" {
		st.FormatLabel = release.Label(st.Format)
	}
	if p.PreferExplicit {
		if st.Clean, err = s.albumClean(ctx, *group); err != nil {
			return st, err
		}
	}
	st.Searching = exists && upgrade && status != "imported"
	st.Possible = st.Format != "" && (release.BelowCutoff(st.Format, p.release()) || st.Clean) && (!exists || status == "imported")
	return st, nil
}
