package playlistimport

import (
	"context"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/library"
)

// Gap states: what the playlist page shows for a song of the source list that
// is not (yet) a song of the playlist.
const (
	GapMatching    = "matching"    // the lookup runs, or the song is found and waits for its place
	GapMissing     = "missing"     // not in the library; nobody asked for the album
	GapRequested   = "requested"   // the person wished for the album, an admin has to approve
	GapWanted      = "wanted"      // the album is wanted and waits for its search
	GapSearching   = "searching"   // the album is being searched
	GapDownloading = "downloading" // a release is loading (Progress)
	GapImporting   = "importing"   // loaded, being put in the library
	GapFailed      = "failed"      // nothing usable found, or the download/import failed
	GapNotFound    = "not_found"   // neither in the library nor on MusicBrainz
)

// maxGaps caps the answer of Gaps.
const maxGaps = 5000

// Gap is a song of the source list that is not in the playlist yet, with the
// place where it will be put.
type Gap struct {
	Position   int      `json:"position"`
	Title      string   `json:"title"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	DurationMs int      `json:"durationMs"`
	Explicit   bool     `json:"explicit"`
	// Status is the raw state of the row (see playlist_import_tracks).
	Status string `json:"status"`
	// State is the derived display state (Gap* constants).
	State string `json:"state"`
	// Progress of the download, 0 to 1; only while downloading.
	Progress     float64       `json:"progress,omitempty"`
	ReleaseGroup *ReleaseGroup `json:"releaseGroup"`
	// AfterSong / BeforeSong: the library songs of the nearest earlier / later
	// source rows that are in the playlist; the gap sits right after / before
	// them (as placeSongs puts the song when it arrives). Null at the ends.
	AfterSong  *int64 `json:"afterSong"`
	BeforeSong *int64 `json:"beforeSong"`
}

// GapPage is the answer of Gaps.
type GapPage struct {
	Items []Gap `json:"items"`
	Total int   `json:"total"`
}

// gapState derives the display state of a row.
//
//	row status     matched (not inserted yet), pending, unresolved  -> matching
//	               not_found                                        -> not_found
//	               missing, queued: look at the acquisition:
//	download       queued, downloading                              -> downloading
//	               completed, importing                             -> importing
//	               import_blocked (an admin has to decide)          -> failed
//	wanted_albums  downloading (no download row seen)               -> downloading
//	               imported (the row is not matched yet)            -> importing
//	               searching                                        -> searching
//	               wanted                                           -> wanted
//	pending request of the person                                   -> requested
//	wanted_albums failed, or the newest download failed             -> failed
//	otherwise                                                       -> missing
//
// The first match wins. A failed album that is wished for again shows as
// requested; one that is wanted again (searched anew) shows as wanted.
func gapState(status, wanted, download string, request bool) string {
	switch status {
	case StatusMatched, StatusPending, StatusUnresolved:
		return GapMatching
	case StatusNotFound:
		return GapNotFound
	}
	switch download {
	case acquisition.DownloadQueued, acquisition.DownloadDownloading:
		return GapDownloading
	case acquisition.DownloadCompleted, acquisition.DownloadImporting:
		return GapImporting
	case acquisition.DownloadImportBlocked:
		return GapFailed
	}
	switch wanted {
	case acquisition.WantedStatusDownloading:
		return GapDownloading
	case acquisition.WantedStatusImported:
		return GapImporting
	case acquisition.WantedStatusSearching:
		return GapSearching
	case acquisition.WantedStatusWanted:
		return GapWanted
	}
	if request {
		return GapRequested
	}
	if wanted == acquisition.WantedStatusFailed || download == acquisition.DownloadFailed {
		return GapFailed
	}
	return GapMissing
}

// Gaps lists the songs of the source list of one of the person's imports that
// are not in the playlist (all but removed rows and songs that are in place),
// in source order, each with the songs it sits between. At most 5000.
func (s *Service) Gaps(ctx context.Context, userID, id int64) (GapPage, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID).Scan(&n); err != nil {
		return GapPage{}, err
	}
	if n == 0 {
		return GapPage{}, library.ErrNotFound
	}
	page := GapPage{Items: []Gap{}}
	rows, err := s.pool.Query(ctx, `
		WITH marked AS (
			SELECT t.*, (t.status = 'matched' AND t.inserted AND t.song_id IS NOT NULL) AS anchor,
			       max(t.position) FILTER (WHERE t.status = 'matched' AND t.inserted AND t.song_id IS NOT NULL)
			           OVER (ORDER BY t.position ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev_pos,
			       min(t.position) FILTER (WHERE t.status = 'matched' AND t.inserted AND t.song_id IS NOT NULL)
			           OVER (ORDER BY t.position ROWS BETWEEN 1 FOLLOWING AND UNBOUNDED FOLLOWING) AS next_pos
			  FROM playlist_import_tracks t
			 WHERE t.import_id = $1 AND t.status <> 'removed'
		), gaps AS (
			SELECT * FROM marked WHERE NOT anchor
		)
		SELECT g.position, g.title, g.artists, g.album, g.duration_ms, g.explicit, g.status,
		       coalesce(g.release_group_mbid::text, ''), g.rg_title, g.rg_artist, g.rg_type,
		       coalesce(w.status, ''), coalesce(d.status, ''), coalesce(round(d.progress::numeric, 3)::float8, 0),
		       EXISTS (SELECT 1 FROM requests r WHERE r.user_id = $2 AND r.kind = 'album' AND r.status = '`+acquisition.RequestPending+`'
		                  AND g.release_group_mbid IS NOT NULL AND r.release_group_mbid = g.release_group_mbid),
		       a.song_id, b.song_id, count(*) OVER()::int
		  FROM gaps g
		  LEFT JOIN wanted_albums w ON w.release_group_mbid = g.release_group_mbid
		  LEFT JOIN LATERAL (
		        SELECT dl.status, dl.progress FROM downloads dl
		         WHERE dl.release_group_mbid = g.release_group_mbid
		         ORDER BY (dl.status IN `+acquisition.ActiveDownloadSQL+`) DESC, dl.created_at DESC, dl.id DESC
		         LIMIT 1) d ON true
		  LEFT JOIN playlist_import_tracks a ON a.import_id = $1 AND a.position = g.prev_pos
		  LEFT JOIN playlist_import_tracks b ON b.import_id = $1 AND b.position = g.next_pos
		 ORDER BY g.position LIMIT $3`, id, userID, maxGaps)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Gap
		var rg ReleaseGroup
		var wanted, download string
		var progress float64
		var request bool
		if err := rows.Scan(&g.Position, &g.Title, &g.Artists, &g.Album, &g.DurationMs, &g.Explicit, &g.Status,
			&rg.MBID, &rg.Title, &rg.Artist, &rg.Type, &wanted, &download, &progress, &request,
			&g.AfterSong, &g.BeforeSong, &page.Total); err != nil {
			return page, err
		}
		if g.Artists == nil {
			g.Artists = []string{}
		}
		if rg.MBID != "" && (g.Status == StatusMissing || g.Status == StatusQueued) {
			g.ReleaseGroup = &rg
		}
		g.State = gapState(g.Status, wanted, download, request)
		if g.State == GapDownloading && progress > 0 {
			g.Progress = min(progress, 1)
		}
		page.Items = append(page.Items, g)
	}
	return page, rows.Err()
}
