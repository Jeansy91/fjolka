package acquisition

import (
	"context"
	"time"

	"github.com/jeansy91/fjolka/internal/release"
)

// Monitored is an artist whose new releases are watched.
type Monitored struct {
	MBID       string `json:"mbid"`
	Name       string `json:"name"`
	MonitorNew bool   `json:"monitorNew"`
	// MonitorPast is true when the older albums are wanted too; PastPending
	// while they are not queued yet.
	MonitorPast bool `json:"monitorPast"`
	PastPending bool `json:"pastPending"`
	// LibraryID is set when the artist has albums in the library.
	LibraryID     *int64     `json:"libraryId"`
	AddedBy       *Person    `json:"addedBy"`
	AddedAt       time.Time  `json:"addedAt"`
	LastCheckedAt *time.Time `json:"lastCheckedAt"`
}

// MonitoredArtists lists the monitored artists by name.
func (s *Service) MonitoredArtists(ctx context.Context) ([]Monitored, error) {
	pg, err := s.MonitoredPage(ctx, 0, "")
	return pg.Items, err
}

// MonitoredPage lists the monitored artists by name, one page at a time;
// a limit of zero lists them all.
func (s *Service) MonitoredPage(ctx context.Context, limit int, cursor string) (Paged[Monitored], error) {
	p, err := newPageSpec(limit, cursor, 0, maxPage)
	if err != nil {
		return Paged[Monitored]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT m.artist_mbid::text, m.name, m.monitor_new, u.id, u.display_name, m.added_at, m.last_checked_at,
		       m.monitor_past, m.monitor_past AND m.past_loaded_at IS NULL,
		       (SELECT ar.id FROM artists ar WHERE ar.mbid = m.artist_mbid AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		         ORDER BY `+mainFirst+` LIMIT 1),
		       count(*) OVER()
		  FROM monitored_artists m LEFT JOIN users u ON u.id = m.added_by
		 ORDER BY lower(m.name), m.artist_mbid LIMIT $1 OFFSET $2`, p.sqlLimit(), p.offset)
	if err != nil {
		return Paged[Monitored]{}, err
	}
	defer rows.Close()
	out := []Monitored{}
	total := 0
	for rows.Next() {
		var m Monitored
		var uid *int64
		var uname *string
		if err := rows.Scan(&m.MBID, &m.Name, &m.MonitorNew, &uid, &uname, &m.AddedAt, &m.LastCheckedAt, &m.MonitorPast, &m.PastPending, &m.LibraryID, &total); err != nil {
			return Paged[Monitored]{}, err
		}
		if uid != nil && uname != nil {
			m.AddedBy = &Person{ID: *uid, Name: *uname}
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return Paged[Monitored]{}, err
	}
	out, next := cut(p, out)
	return Paged[Monitored]{Items: out, Next: next, Total: total}, nil
}

// SetMonitorNew switches the watching for new releases of a monitored artist.
func (s *Service) SetMonitorNew(ctx context.Context, mbid string, on bool) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE monitored_artists SET monitor_new = $2 WHERE artist_mbid = $1`, mbid, on)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveMonitored stops monitoring an artist. Older albums of the artist that
// are still waiting (source catalog, see SetMonitorPast) leave the wanted list;
// other wanted albums stay.
func (s *Service) RemoveMonitored(ctx context.Context, mbid string) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	tag, err := tx.Exec(ctx, `DELETE FROM monitored_artists WHERE artist_mbid = $1`, mbid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	aside, err := dropWaitingCatalog(ctx, tx, mbid)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, aside)
	return nil
}

// Wanted is an album Fjolka should get.
type Wanted struct {
	MBID        string  `json:"mbid"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	ArtistMBID  *string `json:"artistMbid"`
	PrimaryType string  `json:"primaryType"`
	Year        *int    `json:"year"`
	// Status is wanted, searching, downloading, imported or failed.
	Status string `json:"status"`
	// Detail says why an album waits or failed: no_results, only_rejected,
	// only_incomplete (releases with songs missing were deleted, nothing else
	// turned up), search_error, send_failed, not_configured, download_failed,
	// cancelled, trying_next (a release didn't fit, the next one is searched),
	// waits_for_album (an EP loaded automatically waits while an album of the
	// artist is on its way).
	Detail string `json:"detail"`
	// Attempts is the number of fruitless searches; NextSearchAt when the next is due.
	Attempts     int        `json:"attempts"`
	NextSearchAt *time.Time `json:"nextSearchAt"`
	// Source is request, new_release, catalog (older album of a monitored artist), discovery (loaded for a person's mixes), playlist, upgrade or upgrade_manual; Upgrade is true
	// while a better copy of an album in the library is searched.
	Source  string `json:"source"`
	Upgrade bool   `json:"upgrade"`
	// ProfileID is the quality profile chosen for the album, null for the default.
	ProfileID   *int64    `json:"profileId"`
	RequestedBy *Person   `json:"requestedBy"`
	AddedAt     time.Time `json:"addedAt"`
	// Download is the current download, if any.
	Download *WantedDownload `json:"download"`
}

// WantedDownload is the download of a wanted album. Title, Indexer, Client,
// Size and Error are for admins and stay empty for everybody else.
type WantedDownload struct {
	ID          int64   `json:"id"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"`
	Speed       int64   `json:"speed"`
	ETA         int     `json:"eta"`
	Format      string  `json:"format"`
	FormatLabel string  `json:"formatLabel"`
	// Title is the release title, Error the code of downloads.error.
	Title   string `json:"title,omitempty"`
	Indexer string `json:"indexer,omitempty"`
	Client  string `json:"client,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Error   string `json:"error,omitempty"`
}

// WantedAlbums lists the wanted albums, newest first.
func (s *Service) WantedAlbums(ctx context.Context) ([]Wanted, error) {
	pg, err := s.WantedPage(ctx, WantedOptions{})
	return pg.Items, err
}

// WantedOptions page and filter WantedPage.
type WantedOptions struct {
	// Limit of zero lists everything.
	Limit  int
	Cursor string
	// Filter is "" (all), "active" (waiting, searched or downloading),
	// "loading", "searching", "failed" or "done" (imported).
	//
	// "loading" and "searching" split "active" without overlap. Loading albums
	// are on their way: the current download is queued, downloading, completed
	// or importing (for members import_blocked too), or the album is
	// downloading without a blocked or set aside download. Searching are all
	// other active albums, except that for admins those with a blocked import
	// are in neither (the import review shows them).
	Filter string
	// MBIDs limits the list to these albums.
	MBIDs []string
	// Admin is true when an admin looks: it decides where blocked imports go
	// and fills the admin fields of the downloads.
	Admin bool
}

// wantedStatuses are the statuses behind the filters of the wanted list.
func wantedStatuses(filter string) ([]string, bool) {
	switch filter {
	case "":
		return nil, true
	case "active", "loading", "searching":
		return []string{"wanted", "searching", "downloading"}, true
	case "failed":
		return []string{"failed"}, true
	case "done":
		return []string{"imported"}, true
	}
	return nil, false
}

// WantedPage lists the wanted albums, newest first, one page at a time.
func (s *Service) WantedPage(ctx context.Context, o WantedOptions) (Paged[Wanted], error) {
	statuses, ok := wantedStatuses(o.Filter)
	if !ok {
		return Paged[Wanted]{}, ErrBadFilter
	}
	p, err := newPageSpec(o.Limit, o.Cursor, 0, maxPage)
	if err != nil {
		return Paged[Wanted]{}, err
	}
	var mbids []string
	for _, id := range o.MBIDs {
		id, err := NormalizeID(id)
		if err != nil {
			return Paged[Wanted]{}, err
		}
		mbids = append(mbids, id)
	}
	var group string // the part of the active albums asked for
	if o.Filter == "loading" || o.Filter == "searching" {
		group = o.Filter
	}
	rows, err := s.pool.Query(ctx, `
		SELECT w.release_group_mbid::text, w.title, w.artist_name, w.artist_mbid::text, w.primary_type,
		       nullif(left(w.first_release_date, 4), ''), w.status, w.status_detail, w.search_attempts, w.next_search_at,
		       w.quality_profile_id, u.id, u.display_name, w.added_at, w.source, w.upgrade,
		       d.id, d.status, d.progress, d.speed, d.eta, d.format, d.title, d.indexer, d.client_name, d.size, d.error, count(*) OVER()
		  FROM wanted_albums w LEFT JOIN users u ON u.id = w.requested_by
		  LEFT JOIN LATERAL (SELECT * FROM downloads x WHERE x.release_group_mbid = w.release_group_mbid
		                        AND x.status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside', 'imported')
		                      ORDER BY (x.status = 'set_aside'), x.id DESC LIMIT 1) d ON true
		 WHERE ($3::text[] IS NULL OR w.status = ANY($3)) AND ($4::text[] IS NULL OR w.release_group_mbid::text = ANY($4))
		   AND ($5::text = '' OR ($5::text = 'loading') = (
		         coalesce(d.status, '') IN ('queued', 'downloading', 'completed', 'importing')
		         OR (coalesce(d.status, '') = 'import_blocked' AND NOT $6::boolean)
		         OR (w.status = 'downloading' AND coalesce(d.status, '') NOT IN ('import_blocked', 'set_aside'))))
		   AND NOT ($5::text = 'searching' AND $6::boolean AND coalesce(d.status, '') = 'import_blocked')
		 ORDER BY w.added_at DESC, w.release_group_mbid LIMIT $1 OFFSET $2`, p.sqlLimit(), p.offset, statuses, mbids, group, o.Admin)
	if err != nil {
		return Paged[Wanted]{}, err
	}
	defer rows.Close()
	out := []Wanted{}
	total := 0
	for rows.Next() {
		var w Wanted
		var year *string
		var uid *int64
		var uname *string
		var did *int64
		var dstatus, dformat *string
		var dprogress *float32
		var dspeed *int64
		var deta *int
		var dtitle, dindexer, dclient, derror *string
		var dsize *int64
		if err := rows.Scan(&w.MBID, &w.Title, &w.Artist, &w.ArtistMBID, &w.PrimaryType, &year, &w.Status, &w.Detail, &w.Attempts, &w.NextSearchAt,
			&w.ProfileID, &uid, &uname, &w.AddedAt, &w.Source, &w.Upgrade, &did, &dstatus, &dprogress, &dspeed, &deta, &dformat,
			&dtitle, &dindexer, &dclient, &dsize, &derror, &total); err != nil {
			return Paged[Wanted]{}, err
		}
		if did != nil {
			w.Download = &WantedDownload{ID: *did, Status: *dstatus, Progress: float64(*dprogress), Speed: *dspeed, ETA: *deta, Format: *dformat}
			if *dformat != "" {
				w.Download.FormatLabel = release.Label(*dformat)
			}
			if o.Admin {
				w.Download.Title, w.Download.Indexer, w.Download.Client = *dtitle, *dindexer, *dclient
				w.Download.Size, w.Download.Error = *dsize, *derror
			}
		}
		if year != nil {
			if y, ok := atoi(*year); ok {
				w.Year = &y
			}
		}
		if uid != nil && uname != nil {
			w.RequestedBy = &Person{ID: *uid, Name: *uname}
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return Paged[Wanted]{}, err
	}
	out, next := cut(p, out)
	return Paged[Wanted]{Items: out, Next: next, Total: total}, nil
}

// AlbumDeleted takes the running downloads of an album that an admin deletes
// from the library out of their clients; the caller drops the wanted row.
func (s *Service) AlbumDeleted(ctx context.Context, mbid string) {
	s.removeActiveAtClients(ctx, mbid)
}

// RemoveWanted drops an album from the wanted list.
func (s *Service) RemoveWanted(ctx context.Context, mbid string) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	s.removeActiveAtClients(ctx, mbid)
	tag, err := s.pool.Exec(ctx, `DELETE FROM wanted_albums WHERE release_group_mbid = $1`, mbid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
