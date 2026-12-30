package acquisition

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Request kinds and statuses.
const (
	KindAlbum  = "album"
	KindArtist = "artist"

	RequestPending   = "pending"
	RequestApproved  = "approved"
	RequestRejected  = "rejected"
	RequestCancelled = "cancelled"
)

// Person is a short reference to an account.
type Person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Request is a wish for an album or an artist.
type Request struct {
	ID               int64      `json:"id"`
	Kind             string     `json:"kind"`
	ReleaseGroupMBID *string    `json:"releaseGroupMbid"`
	ArtistMBID       *string    `json:"artistMbid"`
	Title            string     `json:"title"`
	Artist           string     `json:"artist"`
	Status           string     `json:"status"`
	User             Person     `json:"user"`
	DecidedBy        *Person    `json:"decidedBy"`
	DecidedAt        *time.Time `json:"decidedAt"`
	Note             string     `json:"note"`
	CreatedAt        time.Time  `json:"createdAt"`
	// Past is true when an artist request asks for the older albums too.
	Past bool `json:"past"`
}

const requestCols = `r.id, r.kind, r.release_group_mbid::text, r.artist_mbid::text, r.title, r.artist_name, r.status,
	u.id, u.display_name, d.id, d.display_name, r.decided_at, r.note, r.created_at, r.past`

const requestFrom = `requests r JOIN users u ON u.id = r.user_id LEFT JOIN users d ON d.id = r.decided_by`

func scanRequest(row pgx.Row) (Request, error) {
	var r Request
	var did *int64
	var dname *string
	err := row.Scan(&r.ID, &r.Kind, &r.ReleaseGroupMBID, &r.ArtistMBID, &r.Title, &r.Artist, &r.Status,
		&r.User.ID, &r.User.Name, &did, &dname, &r.DecidedAt, &r.Note, &r.CreatedAt, &r.Past)
	if did != nil && dname != nil {
		r.DecidedBy = &Person{ID: *did, Name: *dname}
	}
	return r, err
}

// ListOptions filter Requests.
type ListOptions struct {
	// UserID limits the list to one person's requests; 0 lists everybody's.
	UserID int64
	// Status limits the list to one status; empty lists all.
	Status string
	// Limit defaults to 100 and is at most 200.
	Limit int
	// Cursor continues after a page (Paged.Next of RequestsPage).
	Cursor string
}

// Requests lists requests, newest first.
func (s *Service) Requests(ctx context.Context, o ListOptions) ([]Request, error) {
	pg, err := s.RequestsPage(ctx, o)
	return pg.Items, err
}

// RequestsPage lists requests, newest first, one page at a time.
func (s *Service) RequestsPage(ctx context.Context, o ListOptions) (Paged[Request], error) {
	p, err := newPageSpec(o.Limit, o.Cursor, 100, 200)
	if err != nil {
		return Paged[Request]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+requestCols+`, count(*) OVER() FROM `+requestFrom+`
		 WHERE r.removed_at IS NULL AND ($1 = 0 OR r.user_id = $1) AND ($2 = '' OR r.status = $2)
		 ORDER BY r.created_at DESC, r.id DESC LIMIT $3 OFFSET $4`, o.UserID, o.Status, p.sqlLimit(), p.offset)
	if err != nil {
		return Paged[Request]{}, err
	}
	defer rows.Close()
	out := []Request{}
	total := 0
	for rows.Next() {
		var r Request
		var did *int64
		var dname *string
		if err := rows.Scan(&r.ID, &r.Kind, &r.ReleaseGroupMBID, &r.ArtistMBID, &r.Title, &r.Artist, &r.Status,
			&r.User.ID, &r.User.Name, &did, &dname, &r.DecidedAt, &r.Note, &r.CreatedAt, &r.Past, &total); err != nil {
			return Paged[Request]{}, err
		}
		if did != nil && dname != nil {
			r.DecidedBy = &Person{ID: *did, Name: *dname}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return Paged[Request]{}, err
	}
	out, next := cut(p, out)
	return Paged[Request]{Items: out, Next: next, Total: total}, nil
}

func (s *Service) request(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int64) (Request, error) {
	r, err := scanRequest(q.QueryRow(ctx, `SELECT `+requestCols+` FROM `+requestFrom+` WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// target is what a request is for, as shown to people.
type target struct {
	title, artist string
	artistMBID    *string
}

// resolveGroup finds title and artist of a release group in the catalog or,
// failing that, at MusicBrainz.
func (s *Service) resolveGroup(ctx context.Context, mbid string) (target, error) {
	var t target
	err := s.pool.QueryRow(ctx, `
		SELECT title, artist_name, artist_mbids[1]::text FROM catalog_release_groups WHERE mbid = $1`, mbid).
		Scan(&t.title, &t.artist, &t.artistMBID)
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	if !s.online {
		return t, ErrOffline
	}
	g, err := s.mb.ReleaseGroupByID(ctx, mbid)
	if err != nil {
		return t, s.mbError(ctx, err)
	}
	if err := s.cacheGroups(ctx, []musicbrainz.ReleaseGroup{*g}); err != nil {
		return t, err
	}
	a := albumFromGroup(*g)
	return target{title: a.Title, artist: a.Artist, artistMBID: a.ArtistMBID}, nil
}

// resolveArtist finds the name of an artist in the catalog or at MusicBrainz.
func (s *Service) resolveArtist(ctx context.Context, mbid string) (target, error) {
	var t target
	err := s.pool.QueryRow(ctx, `SELECT name FROM catalog_artists WHERE mbid = $1`, mbid).Scan(&t.title)
	if err == nil {
		t.artist = t.title
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	// Library artists are known without MusicBrainz.
	err = s.pool.QueryRow(ctx, `SELECT ar.name FROM artists ar WHERE ar.mbid = $1 ORDER BY `+mainFirst+` LIMIT 1`, mbid).Scan(&t.title)
	if err == nil {
		t.artist = t.title
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	if !s.online {
		return t, ErrOffline
	}
	a, err := s.mb.ArtistByID(ctx, mbid)
	if err != nil {
		return t, s.mbError(ctx, err)
	}
	if err := s.cacheArtists(ctx, []musicbrainz.Artist{*a}); err != nil {
		return t, err
	}
	return target{title: a.Name, artist: a.Name}, nil
}

// CreateRequest records a wish for an album (release group) or an artist.
//
// Requests of admins are approved right away, so are those of members whose
// effective approval rule is "never" (their own override, else the server
// default); otherwise they wait for an admin. An approved
// album request makes the album wanted, an approved artist request makes the
// artist monitored. past asks for the older albums of an artist too (ignored
// for albums); a member with a weekly quota who asks for that always waits for
// an admin, because one wish would otherwise buy a whole discography around
// the quota. Refused with ErrInLibrary, ErrWanted, ErrMonitored or
// ErrRequested for things that are there or asked for already, and with a
// *QuotaError (ErrQuota) when a member has used up their weekly quota (own override, else default).
func (s *Service) CreateRequest(ctx context.Context, who Actor, kind, mbid string, past bool) (Request, error) {
	if kind != KindAlbum && kind != KindArtist {
		return Request{}, ErrBadKind
	}
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return Request{}, err
	}
	var t target
	if kind == KindAlbum {
		t, err = s.resolveGroup(ctx, mbid)
	} else {
		t, err = s.resolveArtist(ctx, mbid)
	}
	if err != nil {
		return Request{}, err
	}
	rules, err := s.rulesFor(ctx, s.pool, who)
	if err != nil {
		return Request{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Request{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// One request at a time per person, so the quota can't be beaten by
	// sending several at once.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, db.RequestLockClass, who.ID); err != nil {
		return Request{}, err
	}

	if err := s.checkDuplicate(ctx, tx, kind, mbid); err != nil {
		return Request{}, err
	}
	if rules.WeeklyQuota > 0 {
		var used int
		var oldest *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT count(*), min(created_at) FROM requests
			 WHERE user_id = $1 AND status <> 'cancelled' AND created_at > $2`, who.ID, s.now().Add(-QuotaWindow)).Scan(&used, &oldest); err != nil {
			return Request{}, err
		}
		if used >= rules.WeeklyQuota {
			qe := &QuotaError{Limit: rules.WeeklyQuota, Used: used}
			if oldest != nil {
				qe.ResetsAt = oldest.Add(QuotaWindow)
			}
			return Request{}, qe
		}
	}

	past = past && kind == KindArtist
	status := RequestPending
	quotaDodge := past && rules.WeeklyQuota > 0 // a discography around the quota
	if who.Admin || (rules.Approval == ApprovalNever && !quotaDodge) {
		status = RequestApproved
	}
	var rg, am *string
	if kind == KindAlbum {
		rg, am = &mbid, t.artistMBID
	} else {
		am = &mbid
	}
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO requests (user_id, kind, release_group_mbid, artist_mbid, title, artist_name, status, decided_by, decided_at, created_at, past)
		VALUES ($1::bigint, $2, $3::uuid, $4::uuid, $5, $6, $7::text,
		        CASE WHEN $7::text = 'approved' AND $8::boolean THEN $1::bigint END,
		        CASE WHEN $7::text = 'approved' THEN $9::timestamptz END, $9::timestamptz, $10)
		RETURNING id`, who.ID, kind, rg, am, t.title, t.artist, status, who.Admin, s.now(), past).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation: somebody asked just now
		return Request{}, ErrRequested
	}
	if err != nil {
		return Request{}, err
	}
	if status == RequestApproved {
		if err := apply(ctx, tx, id); err != nil {
			return Request{}, err
		}
	}
	req, err := s.request(ctx, tx, id)
	if err != nil {
		return Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, err
	}
	if status == RequestApproved {
		s.Kick()
	}
	return req, nil
}

// checkDuplicate refuses requests for what is in the library, wanted,
// monitored or already requested.
func (s *Service) checkDuplicate(ctx context.Context, tx pgx.Tx, kind, mbid string) error {
	var hit bool
	if kind == KindAlbum {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1)`, mbid).Scan(&hit); err != nil {
			return err
		}
		if hit {
			return ErrInLibrary
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM wanted_albums WHERE release_group_mbid = $1 AND status <> 'imported')`, mbid).Scan(&hit); err != nil {
			return err
		}
		if hit {
			return ErrWanted
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE kind = 'album' AND status = 'pending' AND release_group_mbid = $1)`, mbid).Scan(&hit); err != nil {
			return err
		}
	} else {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM monitored_artists WHERE artist_mbid = $1)`, mbid).Scan(&hit); err != nil {
			return err
		}
		if hit {
			return ErrMonitored
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE kind = 'artist' AND status = 'pending' AND artist_mbid = $1)`, mbid).Scan(&hit); err != nil {
			return err
		}
	}
	if hit {
		return ErrRequested
	}
	return nil
}

// apply carries out an approved request: the album becomes wanted (unless it
// has reached the library meanwhile), the artist is monitored. An album that
// is waiting as an older album of a monitored artist becomes this wish, so it
// isn't searched last and the person hears of its arrival. An imported album
// that has left the library is wanted again.
func apply(ctx context.Context, tx pgx.Tx, id int64) error {
	// A person asks for it: an album an admin deleted may come back.
	if _, err := tx.Exec(ctx, `
		DELETE FROM deleted_albums d USING requests r
		 WHERE r.id = $1 AND r.kind = 'album' AND d.release_group_mbid = r.release_group_mbid`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM skipped_eps e USING requests r
		 WHERE r.id = $1 AND r.kind = 'album' AND e.release_group_mbid = r.release_group_mbid`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE wanted_albums w SET status = 'wanted', source = 'request', requested_by = r.user_id, upgrade = false, status_detail = '',
		       search_attempts = 0, next_search_at = NULL, last_searched_at = NULL, upgrade_retry_at = NULL, status_changed_at = now()
		  FROM requests r
		 WHERE r.id = $1 AND r.kind = 'album' AND w.release_group_mbid = r.release_group_mbid AND w.status = 'imported'
		   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = r.release_group_mbid)`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by)
		SELECT r.release_group_mbid, r.title, r.artist_mbid, r.artist_name, coalesce(c.primary_type, ''), coalesce(c.first_release_date, ''), r.user_id
		  FROM requests r LEFT JOIN catalog_release_groups c ON c.mbid = r.release_group_mbid
		 WHERE r.id = $1 AND r.kind = 'album'
		   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = r.release_group_mbid)
		ON CONFLICT (release_group_mbid) DO UPDATE SET source = 'request', requested_by = excluded.requested_by
		 WHERE `+takenOver+` AND wanted_albums.status <> 'imported'`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO monitored_artists (artist_mbid, name, added_by, monitor_past)
		SELECT r.artist_mbid, r.title, r.user_id, r.past FROM requests r WHERE r.id = $1 AND r.kind = 'artist'
		ON CONFLICT DO NOTHING`, id)
	return err
}

// Remove takes a wish off the list: the owner's own, or anybody's for an admin
// (who.Admin). ErrNotFound for wishes that don't exist (or were removed
// already) and, for members, those of somebody else.
//
// Pending (withdrawing) and cancelled wishes are deleted. Approved and
// rejected ones are hidden but kept until they leave the quota window, so
// removing them doesn't give the quota back. Removing an approved album wish
// also drops the album from the wanted list when nobody else's approved wish
// holds it and it was added for this wish only (not by monitoring or an
// upgrade) and has not reached the library or a download client (status
// wanted, searching or failed). A running download is left alone, an imported
// album stays in the library, and artist monitoring stays as it is.
func (s *Service) Remove(ctx context.Context, who Actor, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var owner int64
	var kind, status string
	var group *string
	err = tx.QueryRow(ctx, `
		SELECT user_id, kind, status, release_group_mbid::text FROM requests
		 WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, id).Scan(&owner, &kind, &status, &group)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != who.ID && !who.Admin) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == RequestPending || status == RequestCancelled {
		if _, err := tx.Exec(ctx, `DELETE FROM requests WHERE id = $1`, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE requests SET removed_at = $2 WHERE id = $1`, id, s.now()); err != nil {
			return err
		}
	}
	var aside []clientItem
	if status == RequestApproved && kind == KindAlbum && group != nil {
		// Releases set aside go with the album, out of their clients too.
		items, err := clientItems(tx.Query(ctx, `SELECT client_id, client_ref FROM downloads WHERE release_group_mbid = $1::uuid AND status = 'set_aside'`, *group))
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM wanted_albums w
			 WHERE w.release_group_mbid = $1::uuid AND w.source = 'request' AND NOT w.upgrade
			   AND w.status IN ('wanted', 'searching', 'failed') AND w.requested_by = $2
			   AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.kind = 'album' AND r.status = 'approved'
			                    AND r.removed_at IS NULL AND r.release_group_mbid = w.release_group_mbid)`, *group, owner)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			aside = items
		}
	}
	// Hidden wishes that no longer count towards any quota can go.
	if _, err := tx.Exec(ctx, `DELETE FROM requests WHERE removed_at IS NOT NULL AND created_at <= $1`, s.now().Add(-QuotaWindow)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, aside)
	return nil
}

// RemoveDone removes the person's finished wishes: rejected and cancelled
// ones, approved artists and approved albums that are in the library or not
// on the wanted list any more. It returns how many there were. Wishes of
// albums still wanted or downloading stay.
func (s *Service) RemoveDone(ctx context.Context, userID int64) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	const done = `
		user_id = $1 AND removed_at IS NULL AND (
		  status IN ('rejected', 'cancelled')
		  OR (status = 'approved' AND kind = 'artist')
		  OR (status = 'approved' AND kind = 'album' AND NOT EXISTS (
		        SELECT 1 FROM wanted_albums w WHERE w.release_group_mbid = requests.release_group_mbid AND w.status <> 'imported')))`
	tag, err := tx.Exec(ctx, `UPDATE requests SET removed_at = $2 WHERE status IN ('approved', 'rejected') AND `+done, userID, s.now())
	if err != nil {
		return 0, err
	}
	n := int(tag.RowsAffected())
	tag, err = tx.Exec(ctx, `DELETE FROM requests WHERE status = 'cancelled' AND `+done, userID)
	if err != nil {
		return 0, err
	}
	n += int(tag.RowsAffected())
	if _, err := tx.Exec(ctx, `DELETE FROM requests WHERE removed_at IS NOT NULL AND created_at <= $1`, s.now().Add(-QuotaWindow)); err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}

// Decide approves or rejects a pending request (admins only; the caller
// checks). Approving makes the album wanted or the artist monitored. The
// note is shown to the person who asked.
func (s *Service) Decide(ctx context.Context, adminID, id int64, approve bool, note string) (Request, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 500 {
		note = string([]rune(note)[:500])
	}
	status := RequestRejected
	if approve {
		status = RequestApproved
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Request{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	tag, err := tx.Exec(ctx, `
		UPDATE requests SET status = $2, decided_by = $3, decided_at = $5, note = $4
		 WHERE id = $1 AND status = 'pending'`, id, status, adminID, note, s.now())
	if err != nil {
		return Request{}, err
	}
	if tag.RowsAffected() == 0 {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM requests WHERE id = $1`, id).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return Request{}, ErrNotFound
		}
		if err != nil {
			return Request{}, err
		}
		return Request{}, ErrNotPending
	}
	if approve {
		if err := apply(ctx, tx, id); err != nil {
			return Request{}, err
		}
	}
	req, err := s.request(ctx, tx, id)
	if err != nil {
		return Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, err
	}
	if approve {
		s.Kick()
	}
	return req, nil
}
