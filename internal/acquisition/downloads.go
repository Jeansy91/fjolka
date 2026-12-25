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
	// Filter is "" (all), "active" (not yet in the library), "failed" or "done" (imported).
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
// if deleteFiles is set), the release is blocklisted for the album and the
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
	tag, err := tx.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $3, speed = 0, eta = -1, updated_at = $2 WHERE id = $1 AND status = ANY($4)`,
		id, s.now(), reason, from)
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
	s.removeFromClient(ctx, clientID, ref, downloadclient.RemoveOptions{DeleteFiles: deleteFiles})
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

// removeFromClient deletes a download at its client, as far as that works.
func (s *Service) removeFromClient(ctx context.Context, clientID *int64, ref string, opts downloadclient.RemoveOptions) {
	if clientID == nil || ref == "" {
		return
	}
	row, err := s.clientRow(ctx, *clientID)
	if err != nil {
		return
	}
	cl, err := s.connect(row)
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := cl.Remove(rctx, ref, opts); err != nil {
		s.log.Warn("could not remove the download from the client", "client", row.Name, "err", err)
	}
}

// Retry searches a wanted album again right away. With clearBlocklist the
// releases that failed before may be picked again; those that didn't fit, were
// singles or were discarded stay blocked (an admin can still take them by hand).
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
		if _, err := tx.Exec(ctx, `DELETE FROM downloads WHERE release_group_mbid = $1 AND status = 'failed' AND error NOT IN ($2, $3, $4)`, mbid, errMisfit, errDiscarded, errSingle); err != nil {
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
			s.downloadFailed(ctx, a, msg)
			s.removeFromClient(ctx, a.clientID, it.Ref, downloadclient.RemoveOptions{DeleteFiles: true})
		default:
			open++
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
// search, unless it failed too often already; then a release set aside goes to
// an admin. Releases that didn't fit, singles and discarded ones don't count as
// failures.
// It reports whether the download was still unfinished and is failed now.
func (s *Service) downloadFailed(ctx context.Context, a activeRef, reason string) bool {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	tag, err := tx.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $2, speed = 0, eta = -1, updated_at = $3
		 WHERE id = $1 AND status IN ('queued', 'downloading', 'import_blocked')`, a.id, reason, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false
	}
	var failures int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE release_group_mbid = $1 AND status = 'failed' AND error NOT IN ('cancelled', $2, $3, $4)`,
		a.mbid, errMisfit, errDiscarded, errSingle).Scan(&failures); err != nil {
		return false
	}
	status, detail := "wanted", "download_failed"
	if failures >= maxFailures {
		status = "failed"
	}
	var upgrade bool
	if err := tx.QueryRow(ctx, `SELECT upgrade FROM wanted_albums WHERE release_group_mbid = $1`, a.mbid).Scan(&upgrade); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	var dropped []clientItem
	promoted := false
	switch {
	case status == "failed" && upgrade:
		// The album is in the library; a failed upgrade is no reason to show it as failed.
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = 'imported', upgrade = false, status_detail = 'upgrade_none', search_attempts = 0, next_search_at = NULL,
			       upgrade_retry_at = $2, status_changed_at = $3
			 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, a.mbid, now.Add(upgradeRest), now); err != nil {
			return false
		}
		if dropped, err = s.dropSetAside(ctx, tx, a.mbid); err != nil {
			return false
		}
	case status == "failed":
		if promoted, dropped, err = s.promoteSetAside(ctx, tx, a.mbid); err != nil {
			return false
		}
	}
	if !promoted && (status != "failed" || !upgrade) {
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = $2, status_detail = $3, next_search_at = $4, status_changed_at = $4
			 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, a.mbid, status, detail, now); err != nil {
			return false
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false
	}
	s.removeDropped(ctx, dropped)
	s.wakeSearch()
	s.log.Warn("download failed", "id", a.id, "reason", reason, "failures", failures)
	return true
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
	rows, err := s.pool.Query(ctx, `SELECT client_id, client_ref FROM downloads WHERE release_group_mbid = $1 AND status IN ('queued', 'downloading', 'set_aside')`, mbid)
	if err != nil {
		return
	}
	type item struct {
		client *int64
		ref    string
	}
	var items []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.client, &it.ref) == nil {
			items = append(items, it)
		}
	}
	rows.Close()
	for _, it := range items {
		s.removeFromClient(ctx, it.client, it.ref, downloadclient.RemoveOptions{DeleteFiles: true})
	}
}
