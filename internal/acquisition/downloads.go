package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/release"
)

// Download statuses.
const (
	DownloadQueued      = "queued"
	DownloadDownloading = "downloading"
	DownloadCompleted   = "completed"
	DownloadFailed      = "failed"
	DownloadImported    = "imported"
)

// Download is a release sent to a download client.
type Download struct {
	ID     int64  `json:"id"`
	MBID   string `json:"mbid"`
	Album  string `json:"album"`
	Artist string `json:"artist"`
	// Title is the release title; Indexer, Client and Error are for admins.
	Title    string `json:"title,omitempty"`
	Indexer  string `json:"indexer,omitempty"`
	Protocol string `json:"protocol"`
	Format   string `json:"format"`
	// FormatLabel is the display name of the format.
	FormatLabel string  `json:"formatLabel"`
	Score       int     `json:"score,omitempty"`
	Size        int64   `json:"size"`
	Client      string  `json:"client,omitempty"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"`
	Speed       int64   `json:"speed"`
	// ETA in seconds, -1 when unknown.
	ETA    int    `json:"eta"`
	Error  string `json:"error,omitempty"`
	Manual bool   `json:"manual"`
	// AlbumID is the album of the release group in the library; set once imported.
	AlbumID     int64      `json:"albumId,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	CompletedAt *time.Time `json:"completedAt"`
	// Path is where the client keeps the finished download; admins only.
	Path string `json:"path,omitempty"`
	// Summary tells what the import did besides placing files; admins only.
	Summary *ImportSummary `json:"summary,omitempty"`
}

// Redact removes what only admins may see.
func (d Download) Redact() Download {
	d.Title, d.Indexer, d.Client, d.Error, d.Path, d.Score, d.Summary = "", "", "", "", "", 0, nil
	return d
}

const downloadCols = `d.id, d.release_group_mbid::text, w.title, w.artist_name, d.title, d.indexer, d.protocol, d.format, d.score, d.size,
	d.client_name, d.status, d.progress, d.speed, d.eta, d.error, d.manual, d.created_at, d.updated_at, d.completed_at, d.client_path, d.import_summary,
	CASE WHEN d.status = 'imported' THEN coalesce((SELECT a.id FROM albums a WHERE a.release_group_mbid = d.release_group_mbid
		 ORDER BY EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = a.id AND d.import_dir <> '' AND starts_with(t.path, d.import_dir || '/')) DESC, a.id LIMIT 1), 0) ELSE 0 END`

const downloadFrom = `downloads d JOIN wanted_albums w ON w.release_group_mbid = d.release_group_mbid`

func scanDownload(row pgx.Row) (Download, error) { return scanDownloadWith(row) }

// scanDownloadCount scans a row of downloadCols followed by a count.
func scanDownloadCount(row pgx.Row, total *int) (Download, error) {
	return scanDownloadWith(row, total)
}

func scanDownloadWith(row pgx.Row, extra ...any) (Download, error) {
	var d Download
	var summary []byte
	err := row.Scan(append([]any{&d.ID, &d.MBID, &d.Album, &d.Artist, &d.Title, &d.Indexer, &d.Protocol, &d.Format, &d.Score, &d.Size,
		&d.Client, &d.Status, &d.Progress, &d.Speed, &d.ETA, &d.Error, &d.Manual, &d.CreatedAt, &d.UpdatedAt, &d.CompletedAt, &d.Path, &summary, &d.AlbumID}, extra...)...)
	if len(summary) > 0 {
		d.Summary = &ImportSummary{}
		if json.Unmarshal(summary, d.Summary) != nil {
			d.Summary = nil
		} else {
			d.Summary.Placed = nil
			d.Summary.done()
		}
	}
	d.FormatLabel = release.Label(d.Format)
	if d.Format == "" {
		d.FormatLabel = ""
	}
	return d, err
}

func (s *Service) download(ctx context.Context, id int64) (Download, error) {
	d, err := scanDownload(s.pool.QueryRow(ctx, `SELECT `+downloadCols+` FROM `+downloadFrom+` WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// Downloads lists the downloads that are active or finished lately, active
// first. userID limits the list to the wishes of one person (0 = all).
func (s *Service) Downloads(ctx context.Context, userID int64) ([]Download, error) {
	pg, err := s.DownloadsPage(ctx, DownloadOptions{UserID: userID})
	return pg.Items, err
}

// DownloadOptions page and filter DownloadsPage.
type DownloadOptions struct {
	// UserID limits the list to the wishes of one person (0 = all).
	UserID int64
	// Limit defaults to 100 and is at most 500.
	Limit  int
	Cursor string
	// Filter is "" (all), "active" (not yet in the library), "failed", "done"
	// (imported) or "past" (imported, failed or set aside).
	Filter string
}

func downloadStatuses(filter string) ([]string, bool) {
	switch filter {
	case "":
		return nil, true
	case "active":
		return []string{"queued", "downloading", "completed", "importing", "import_blocked", "set_aside"}, true
	case "failed":
		return []string{"failed"}, true
	case "done":
		return []string{"imported"}, true
	case "past":
		return []string{"imported", "failed", "set_aside"}, true
	}
	return nil, false
}

// DownloadsPage lists the downloads that are active or finished lately, active
// first, one page at a time.
func (s *Service) DownloadsPage(ctx context.Context, o DownloadOptions) (Paged[Download], error) {
	statuses, ok := downloadStatuses(o.Filter)
	if !ok {
		return Paged[Download]{}, ErrBadFilter
	}
	p, err := newPageSpec(o.Limit, o.Cursor, 100, maxPage)
	if err != nil {
		return Paged[Download]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+downloadCols+`, count(*) OVER() FROM `+downloadFrom+`
		 WHERE ($1 = 0 OR w.requested_by = $1)
		   AND (d.status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside') OR d.updated_at > $2)
		   AND ($5::text[] IS NULL OR d.status = ANY($5))
		 ORDER BY (d.status IN ('queued', 'downloading')) DESC, (d.status IN ('completed', 'importing', 'import_blocked', 'set_aside')) DESC, d.updated_at DESC, d.id DESC
		 LIMIT $3 OFFSET $4`, o.UserID, s.now().Add(-7*24*time.Hour), p.sqlLimit(), p.offset, statuses)
	if err != nil {
		return Paged[Download]{}, err
	}
	defer rows.Close()
	out := []Download{}
	total := 0
	for rows.Next() {
		d, err := scanDownloadCount(rows, &total)
		if err != nil {
			return Paged[Download]{}, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return Paged[Download]{}, err
	}
	out, next := cut(p, out)
	return Paged[Download]{Items: out, Next: next, Total: total}, nil
}

// maxFailures is how many failed downloads an album may have before it
// stops being searched, until an admin retries.
const maxFailures = 3

// CancelDownload stops a download: it is removed from its client (with the files
// if deleteFiles is set, the folder of a finished Usenet job included), the release is blocklisted for the album and the
// album waits (status failed) until an admin retries; releases set aside for it
// are dropped. Cancelling a set aside release only drops that one.
func (s *Service) CancelDownload(ctx context.Context, id int64, deleteFiles bool) error {
	d, ref, clientID, err := s.downloadRef(ctx, id)
	if err != nil {
		return err
	}
	if d.Status == DownloadImported || d.Status == DownloadImporting {
		return ErrNotCancellable
	}
	if d.Status == DownloadFailed {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	aside := d.Status == DownloadSetAside
	reason, from := "cancelled", []string{DownloadQueued, DownloadDownloading, DownloadCompleted, DownloadImportBlocked}
	if aside {
		reason, from = errMisfit, []string{DownloadSetAside}
	}
	// A set aside release whose files are kept forgets its path, so that nothing
	// deletes them later: its reason is the one of those Fjolka gave up.
	tag, err := tx.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $3, speed = 0, eta = -1, updated_at = $2,
		       client_path = CASE WHEN $5 THEN '' ELSE client_path END WHERE id = $1 AND status = ANY($4)`,
		id, s.now(), reason, from, aside && !deleteFiles)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 { // it moved on meanwhile
		return ErrNotCancellable
	}
	var dropped []clientItem
	if !aside {
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = 'failed', status_detail = 'cancelled', status_changed_at = $2
			 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, d.MBID, s.now()); err != nil {
			return err
		}
		if dropped, err = s.dropSetAside(ctx, tx, d.MBID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeItem(ctx, clientItem{id: id, protocol: d.Protocol, client: clientID, ref: ref, path: d.Path, title: d.Title},
		downloadclient.RemoveOptions{DeleteFiles: deleteFiles, PurgeHistory: true})
	s.removeDropped(ctx, dropped)
	return nil
}

// downloadRef loads a download with its client reference.
func (s *Service) downloadRef(ctx context.Context, id int64) (Download, string, *int64, error) {
	d, err := s.download(ctx, id)
	if err != nil {
		return d, "", nil, err
	}
	var ref string
	var clientID *int64
	err = s.pool.QueryRow(ctx, `SELECT client_ref, client_id FROM downloads WHERE id = $1`, id).Scan(&ref, &clientID)
	return d, ref, clientID, err
}

// removeFromClient deletes a download at its client and reports success; there
// is nothing to do without a client or reference. A failed or imported usenet
// download that couldn't be removed is noted (purge_pending), so it is tried
// again.
func (s *Service) removeFromClient(ctx context.Context, clientID *int64, ref string, opts downloadclient.RemoveOptions) bool {
	err := s.removeAtClient(ctx, clientID, ref, opts)
	if err == nil {
		return true
	}
	if errors.Is(err, downloadclient.ErrStillThere) {
		s.log.Info("the job is still being processed, removing it later", "client", *clientID)
	} else {
		s.log.Warn("could not remove the download from the client", "client", *clientID, "err", err)
	}
	if _, err := s.pool.Exec(context.WithoutCancel(ctx), `
		UPDATE downloads SET purge_pending = true WHERE client_id = $1 AND client_ref = $2 AND status IN ('failed', 'imported') AND protocol = 'usenet'`,
		*clientID, ref); err != nil {
		s.log.Warn("note a download to remove later", "err", err)
	}
	return false
}

// removeAtClient deletes a download at its client. A client that no longer
// exists has nothing left to delete.
func (s *Service) removeAtClient(ctx context.Context, clientID *int64, ref string, opts downloadclient.RemoveOptions) error {
	if clientID == nil || ref == "" {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	row, err := s.clientRow(ctx, *clientID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	cl, err := s.connect(row)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return cl.Remove(rctx, ref, opts)
}

// purgeBatch is how many left over downloads are removed in one round.
const purgeBatch = 20

// purgeBudget ends a round of removals early, so that a slow client doesn't
// hold up the imports. A variable for the tests.
var purgeBudget = 10 * time.Second

// purgePending removes downloads from their clients where that failed before,
// with the folders of finished Usenet jobs. Of imported downloads only the
// client's entry goes, never a folder.
// After an error of a client its other downloads wait for the next round. It
// reports whether there are some left.
func (s *Service) purgePending(ctx context.Context) (bool, error) {
	// The clients take turns, so one that is down doesn't hold up the others. A
	// job another download still uses is left alone. Per client the failed
	// downloads, which may block new ones, go before the imported ones.
	rows, err := s.pool.Query(ctx, `
		SELECT `+clientItemCols+`, error, status FROM downloads d
		 WHERE purge_pending AND status IN ('failed', 'imported')
		   AND NOT EXISTS (SELECT 1 FROM downloads o WHERE o.id <> d.id AND o.client_id = d.client_id AND lower(o.client_ref) = lower(d.client_ref)
		                      AND o.status NOT IN ('failed', 'set_aside') AND NOT (d.status = 'imported' AND o.status = 'imported'))
		 ORDER BY row_number() OVER (PARTITION BY client_id ORDER BY status = 'imported', id), status = 'imported', id LIMIT $1`, purgeBatch)
	if err != nil {
		return false, err
	}
	type pending struct {
		clientItem
		reason, status string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pending, error) {
		var p pending
		err := row.Scan(&p.id, &p.protocol, &p.client, &p.ref, &p.path, &p.title, &p.reason, &p.status)
		return p, err
	})
	if err != nil {
		return false, err
	}
	down := map[int64]bool{}
	left := len(list) == purgeBatch
	start := time.Now()
	for i, p := range list {
		if i > 0 && time.Since(start) >= purgeBudget {
			return true, nil
		}
		if ctx.Err() != nil {
			return true, nil
		}
		if p.client != nil && down[*p.client] {
			continue
		}
		// A cancel may have kept the files on purpose.
		opts := downloadclient.RemoveOptions{DeleteFiles: p.status == DownloadFailed && p.reason != "cancelled", PurgeHistory: true}
		if err := s.removeAtClient(ctx, p.client, p.ref, opts); errors.Is(err, downloadclient.ErrStillThere) {
			s.log.Debug("the job is still being processed, removing it later", "client", *p.client, "id", p.id)
			left = true
			continue
		} else if err != nil {
			s.log.Debug("could not remove the download from the client", "client", *p.client, "err", err)
			down[*p.client], left = true, true
			continue
		}
		if opts.DeleteFiles {
			s.deleteJobFolder(ctx, p.clientItem)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE downloads SET purge_pending = false WHERE id = $1`, p.id); err != nil {
			return true, err
		}
	}
	return left, nil
}

// Retry searches a wanted album again right away. With clearBlocklist the
// releases that failed before may be picked again; those that didn't fit, were
// singles or incomplete, were discarded or are broken (the client couldn't
// complete them) stay blocked (an admin can still take them by hand).
func (s *Service) Retry(ctx context.Context, mbid string, clearBlocklist bool) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM wanted_albums WHERE release_group_mbid = $1 FOR UPDATE`, mbid).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM downloads WHERE release_group_mbid = $1 AND status IN `+ActiveDownloadSQL+`)`, mbid).Scan(&active); err != nil {
		return err
	}
	if active || status == "imported" {
		return ErrActiveDownload
	}
	if clearBlocklist {
		if _, err := tx.Exec(ctx, `DELETE FROM downloads WHERE release_group_mbid = $1 AND status = 'failed' AND error <> ALL($2) AND NOT broken`, mbid, keptErrors); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'wanted', status_detail = '', search_attempts = 0, next_search_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1`, mbid, s.now()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Kick()
	return nil
}

// activeRef is an unfinished download as the job sees it.
type activeRef struct {
	id        int64
	mbid      string
	clientID  *int64
	ref       string
	status    string
	title     string
	createdAt time.Time
	// broken: the client couldn't complete the release (set when it fails).
	broken bool
}

// pollDownloads asks the clients about unfinished downloads and records
// progress, completion and failure. It returns how many are still unfinished.
func (s *Service) pollDownloads(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, release_group_mbid::text, client_id, client_ref, status, title, created_at FROM downloads WHERE status IN ('queued', 'downloading') ORDER BY id`)
	if err != nil {
		return 0, err
	}
	var list []activeRef
	for rows.Next() {
		var a activeRef
		if err := rows.Scan(&a.id, &a.mbid, &a.clientID, &a.ref, &a.status, &a.title, &a.createdAt); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}

	byClient := map[int64][]activeRef{}
	for _, a := range list {
		if a.clientID == nil {
			if a.createdAt.Before(s.now().Add(-time.Minute)) { // the client was deleted, or sending never finished
				s.downloadFailed(ctx, a, "the download client was removed")
			}
			continue
		}
		byClient[*a.clientID] = append(byClient[*a.clientID], a)
	}
	open := 0
	for clientID, items := range byClient {
		n, err := s.pollClient(ctx, clientID, items)
		if err != nil && ctx.Err() == nil {
			s.noteClientDown(clientID, err)
		} else {
			s.noteClientUp(clientID)
		}
		open += n
	}
	return max(open, 0), nil
}

// pollClient updates the downloads of one client; it returns how many stay unfinished.
func (s *Service) pollClient(ctx context.Context, clientID int64, items []activeRef) (int, error) {
	row, err := s.clientRow(ctx, clientID)
	if err != nil {
		return len(items), err
	}
	cl, err := s.connect(row)
	if err != nil {
		return len(items), err
	}
	var refs []string
	for _, a := range items {
		if a.ref != "" {
			refs = append(refs, a.ref)
		}
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	got, err := cl.List(pctx, downloadclient.Query{Category: row.Category, Refs: refs})
	if errors.Is(err, downloadclient.ErrAddOnly) {
		// An NZB key can't ask: finished downloads are found in the completed folder.
		return s.pollFolder(ctx, row, items)
	}
	if err != nil {
		return len(items), err
	}
	byRef := map[string]downloadclient.Item{}
	byTag := map[string]downloadclient.Item{}
	for _, it := range got {
		byRef[it.Ref] = it
		for _, t := range it.Tags {
			byTag[t] = it
		}
	}
	open := 0
	for _, a := range items {
		it, ok := byRef[a.ref]
		if !ok && a.ref == "" {
			it, ok = byTag[tagFor(a.id)]
		}
		if !ok {
			// Not there (yet). Give a fresh one time to show up.
			if a.createdAt.Before(s.now().Add(-3 * time.Minute)) {
				s.downloadFailed(ctx, a, "the download is gone from the client")
			} else {
				open++
			}
			continue
		}
		switch it.State {
		case downloadclient.Completed:
			s.downloadCompleted(ctx, a, it)
		case downloadclient.Failed:
			msg := it.Error
			if msg == "" {
				msg = "failed"
			}
			// A Usenet release that can't be completed is broken; a torrent error
			// (a full disk, say) is the client's problem.
			a.broken = downloadclient.Protocol(row.Kind) == "usenet" && !it.Duplicate
			s.downloadFailed(ctx, a, msg)
			s.removeFromClient(ctx, a.clientID, it.Ref, downloadclient.RemoveOptions{DeleteFiles: true, PurgeHistory: true})
		default:
			open++
			if r, ok := cl.(downloadclient.Resumer); ok && it.Duplicate {
				// Paused as a duplicate of an earlier job; Fjolka wants this one.
				s.log.Info("resuming a download paused as a duplicate", "id", a.id)
				if err := r.Resume(pctx, it.Ref); err != nil {
					s.log.Warn("could not resume the download", "id", a.id, "err", err)
				}
			}
			status := DownloadDownloading
			if it.State == downloadclient.Queued {
				status = DownloadQueued
			}
			eta := int(min(it.ETA, 1<<30))
			if _, err := s.pool.Exec(ctx, `
				UPDATE downloads SET status = $2, progress = $3, speed = $4, eta = $5, client_ref = CASE WHEN client_ref = '' THEN $6 ELSE client_ref END, updated_at = $7
				 WHERE id = $1 AND status IN ('queued', 'downloading')`, a.id, status, float32(it.Progress), it.Speed, eta, it.Ref, s.now()); err != nil {
				return open, err
			}
		}
	}
	return open, nil
}

func tagFor(id int64) string { return "fjolka-" + strconv.FormatInt(id, 10) }

func (s *Service) downloadCompleted(ctx context.Context, a activeRef, it downloadclient.Item) {
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'completed', progress = 1, speed = 0, eta = 0, client_path = $2,
		       client_ref = CASE WHEN client_ref = '' THEN $3 ELSE client_ref END, completed_at = $4, updated_at = $4 WHERE id = $1 AND status IN ('queued', 'downloading')`,
		a.id, it.Path, it.Ref, s.now())
	if err != nil {
		s.log.Warn("record finished download", "err", err)
		return
	}
	s.log.Info("download finished", "id", a.id, "path", it.Path)
}

// downloadFailed blocklists the release and sends the album back to the
// search. It reports whether the download was still unfinished and is failed
// now.
func (s *Service) downloadFailed(ctx context.Context, a activeRef, reason string) bool {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	tag, err := tx.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $2, broken = $4, speed = 0, eta = -1, updated_at = $3
		 WHERE id = $1 AND status IN ('queued', 'downloading', 'import_blocked')`, a.id, reason, now, a.broken)
	if err != nil || tag.RowsAffected() == 0 {
		return false
	}
	next := s.afterFailure
	if a.broken {
		next = s.afterBroken
	}
	count, dropped, err := next(ctx, tx, a.mbid, now)
	if err != nil {
		return false
	}
	if err := tx.Commit(ctx); err != nil {
		return false
	}
	s.removeDropped(ctx, dropped)
	s.wakeSearch()
	s.log.Warn("download failed", "id", a.id, "reason", reason, "broken", a.broken, "failures", count)
	return true
}

// afterFailure decides how an album goes on after a failed download: it is
// searched again, unless it failed too often; then a release set aside goes to
// an admin. Releases that didn't fit, singles, incomplete, discarded and broken
// ones don't count. It returns the failures and the downloads to remove after
// the commit.
func (s *Service) afterFailure(ctx context.Context, tx pgx.Tx, mbid string, now time.Time) (int, []clientItem, error) {
	var failures int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE release_group_mbid = $1 AND status = 'failed' AND NOT broken AND error <> 'cancelled' AND error <> ALL($2)`,
		mbid, keptErrors).Scan(&failures); err != nil {
		return 0, nil, err
	}
	status, detail := "wanted", "download_failed"
	if failures >= maxFailures {
		status = "failed"
	}
	var upgrade bool
	if err := tx.QueryRow(ctx, `SELECT upgrade FROM wanted_albums WHERE release_group_mbid = $1`, mbid).Scan(&upgrade); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, err
	}
	var dropped []clientItem
	var err error
	promoted := false
	switch {
	case status == "failed" && upgrade:
		// The album is in the library; a failed upgrade is no reason to show it as failed.
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = 'imported', upgrade = false, status_detail = 'upgrade_none', search_attempts = 0, next_search_at = NULL,
			       upgrade_retry_at = $2, status_changed_at = $3
			 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, mbid, now.Add(upgradeRest), now); err != nil {
			return 0, nil, err
		}
		if dropped, err = s.dropSetAside(ctx, tx, mbid); err != nil {
			return 0, nil, err
		}
	case status == "failed":
		if promoted, dropped, err = s.promoteSetAside(ctx, tx, mbid); err != nil {
			return 0, nil, err
		}
	}
	if !promoted && (status != "failed" || !upgrade) {
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = $2, status_detail = $3, next_search_at = $4, status_changed_at = $4
			 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, mbid, status, detail, now); err != nil {
			return 0, nil, err
		}
	}
	return failures, dropped, nil
}

// afterBroken decides how an album goes on after a broken release: the next one
// is tried right away. After every maxDropped of them the search pauses, so an
// expired news server doesn't burn through every release. It returns the broken
// releases and the downloads to remove after the commit.
func (s *Service) afterBroken(ctx context.Context, tx pgx.Tx, mbid string, now time.Time) (int, []clientItem, error) {
	var broken, aside int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'failed' AND broken), count(*) FILTER (WHERE status = 'set_aside')
		  FROM downloads WHERE release_group_mbid = $1`, mbid).Scan(&broken, &aside); err != nil {
		return 0, nil, err
	}
	var upgrade bool
	err := tx.QueryRow(ctx, `
		UPDATE wanted_albums SET status = 'wanted', status_detail = 'download_failed', next_search_at = $2, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL+` RETURNING upgrade`, mbid, now).Scan(&upgrade)
	if errors.Is(err, pgx.ErrNoRows) {
		return broken, nil, nil
	}
	if err != nil || broken%maxDropped != 0 {
		return broken, nil, err
	}
	rounds := broken / maxDropped
	var dropped []clientItem
	switch {
	case aside > 0 && !upgrade:
		_, dropped, err = s.promoteSetAside(ctx, tx, mbid)
	case upgrade && (aside > 0 || rounds >= maxUpgradeAttempts):
		// The library keeps what it has.
		if dropped, err = s.dropSetAside(ctx, tx, mbid); err == nil {
			err = revertUpgrade(ctx, tx, mbid, now)
		}
	default:
		wait := backoff(rounds)
		if upgrade {
			wait = upgradeBackoff(rounds)
		}
		_, err = tx.Exec(ctx, `
			UPDATE wanted_albums SET search_attempts = $2, next_search_at = $3, last_searched_at = $4
			 WHERE release_group_mbid = $1`, mbid, rounds, now.Add(wait), now)
	}
	return broken, dropped, err
}

func (s *Service) noteClientDown(id int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clientDown == nil {
		s.clientDown = map[int64]bool{}
	}
	if !s.clientDown[id] {
		s.clientDown[id] = true
		s.log.Warn("download client is not answering, keeping its downloads", "client", id, "err", err)
	}
}

func (s *Service) noteClientUp(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clientDown[id] {
		delete(s.clientDown, id)
		s.log.Info("download client answers again", "client", id)
	}
}

// removeActiveAtClients takes an album's unfinished and set aside downloads out
// of their clients, with their files; used when an album leaves the wanted list.
func (s *Service) removeActiveAtClients(ctx context.Context, mbid string) {
	items, err := clientItems(s.pool.Query(ctx, `SELECT `+clientItemCols+` FROM downloads WHERE release_group_mbid = $1 AND status IN ('queued', 'downloading', 'set_aside')`, mbid))
	if err != nil {
		return
	}
	for _, it := range items {
		s.removeItem(ctx, it, downloadclient.RemoveOptions{DeleteFiles: true, PurgeHistory: true})
	}
}
