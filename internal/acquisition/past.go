package acquisition

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SourceCatalog marks wanted albums that are older albums of a monitored
// artist (monitor_past). Like new releases they have no request row, and they
// are searched only when no other wanted album is due.
const SourceCatalog = "catalog"

// pastAlbums chooses the older releases of a monitored artist to make wanted:
// albums without a secondary type (EPs too when eps is set) that have a date,
// are out and whose title isn't among inLibrary (title keys of the artist's
// library albums without a release group ID).
//
// The first time (first) all of them are chosen. Later only those that were
// not known before this check and are not reported as release events, which
// leaves the late additions of old records: an album somebody removed from the
// wanted list is not added again.
func pastAlbums(groups []groupRef, known []string, events []groupRef, first, eps bool, inLibrary map[string]bool, now time.Time) []groupRef {
	old := map[string]bool{}
	if !first {
		for _, k := range known {
			old[k] = true
		}
		for _, e := range events {
			old[e.MBID] = true
		}
	}
	var out []groupRef
	for _, g := range groups {
		if !g.watched() || (g.Primary == "EP" && !eps) || old[g.MBID] || inLibrary[titleKey(g.Title)] {
			continue
		}
		if d, ok := parseRelDate(g.Date); !ok || d.Upcoming(now) {
			continue
		}
		out = append(out, g)
	}
	return out
}

// pastCheck is what queuePast needs to know about a release check.
type pastCheck struct {
	groups    []groupRef
	known     []string // known before the check
	events    []groupRef
	inLibrary map[string]bool
	eps       bool
}

// queuePast makes the older albums of an artist wanted when monitor_past is on.
// It locks the monitored row, so switching it off at the same moment wins. It
// returns how many albums were added.
func (s *Service) queuePast(ctx context.Context, tx pgx.Tx, mbid string, c pastCheck) (int, error) {
	var on bool
	var loaded *time.Time
	var by *int64
	err := tx.QueryRow(ctx, `SELECT monitor_past, past_loaded_at, added_by FROM monitored_artists WHERE artist_mbid = $1 FOR UPDATE`, mbid).
		Scan(&on, &loaded, &by)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !on) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, g := range pastAlbums(c.groups, c.known, c.events, loaded == nil, c.eps, c.inLibrary, s.now()) {
		tag, err := tx.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source, added_at, status_changed_at)
			SELECT $1::uuid, $2, $3::uuid, $4, $5, $6, $7::bigint, $8, $9::timestamptz, $9::timestamptz
			 WHERE NOT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid)
			   AND NOT EXISTS (SELECT 1 FROM deleted_albums WHERE release_group_mbid = $1::uuid)
			   AND NOT EXISTS (SELECT 1 FROM skipped_eps WHERE release_group_mbid = $1::uuid)
			ON CONFLICT DO NOTHING`, g.MBID, g.Title, mbid, g.Artist, g.Primary, g.Date, by, SourceCatalog, s.now())
		if err != nil {
			return 0, err
		}
		n += int(tag.RowsAffected())
	}
	_, err = tx.Exec(ctx, `UPDATE monitored_artists SET past_loaded_at = $2 WHERE artist_mbid = $1`, mbid, s.now())
	return n, err
}

// dropWaitingCatalog deletes the older albums of an artist that nothing has
// happened to yet. Running downloads, imported albums, upgrades and albums
// somebody has an approved request for stay. Albums that credit another
// monitored artist with monitor_past are handed over to that artist first, so
// switching that one off removes them. It returns the releases set aside for the
// deleted albums; the caller removes them from their clients (removeDropped)
// after the transaction is committed.
func dropWaitingCatalog(ctx context.Context, tx pgx.Tx, mbid string) ([]clientItem, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE wanted_albums w SET artist_mbid = o.artist_mbid, requested_by = o.added_by
		  FROM (SELECT DISTINCT ON (c.mbid) c.mbid, m.artist_mbid, m.added_by
		          FROM catalog_release_groups c JOIN monitored_artists m ON m.artist_mbid = ANY(c.artist_mbids)
		         WHERE m.monitor_past AND m.artist_mbid <> $1::uuid
		         ORDER BY c.mbid, m.added_at, m.artist_mbid) o
		 WHERE o.mbid = w.release_group_mbid AND w.artist_mbid = $1::uuid AND w.source = $2
		   AND NOT w.upgrade AND w.status <> 'imported'`, mbid, SourceCatalog); err != nil {
		return nil, err
	}
	return clientItems(tx.Query(ctx, `
		WITH gone AS (DELETE FROM wanted_albums w
		 WHERE w.artist_mbid = $1::uuid AND w.source = $2 AND NOT w.upgrade
		   AND w.status IN ('wanted', 'searching', 'failed')
		   AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.kind = 'album' AND r.status = 'approved'
		                    AND r.removed_at IS NULL AND r.release_group_mbid = w.release_group_mbid)
		 RETURNING w.release_group_mbid)
		SELECT d.id, d.protocol, d.client_id, d.client_ref, d.client_path, d.title FROM downloads d JOIN gone USING (release_group_mbid) WHERE d.status = 'set_aside'`, mbid, SourceCatalog))
}

// SetMonitorPast switches loading the older albums of a monitored artist.
// Switching it on queues them with the next release check, which is woken.
// Switching it off takes those off the wanted list that are still waiting.
func (s *Service) SetMonitorPast(ctx context.Context, mbid string, on bool) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var was bool
	err = tx.QueryRow(ctx, `SELECT monitor_past FROM monitored_artists WHERE artist_mbid = $1 FOR UPDATE`, mbid).Scan(&was)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if on && was {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE monitored_artists SET monitor_past = $2, past_loaded_at = NULL WHERE artist_mbid = $1`, mbid, on); err != nil {
		return err
	}
	var aside []clientItem
	if !on {
		if aside, err = dropWaitingCatalog(ctx, tx, mbid); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, aside)
	if on {
		s.KickReleases()
	}
	return nil
}
