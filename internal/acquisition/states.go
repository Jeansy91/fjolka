package acquisition

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Other modules join the tables of this one in their own queries. They take
// the words of the statuses from here, so that both read them the same way.

// Statuses of a wanted album (wanted_albums.status).
const (
	WantedStatusWanted      = "wanted"
	WantedStatusSearching   = "searching"
	WantedStatusDownloading = "downloading"
	WantedStatusImported    = "imported"
	WantedStatusFailed      = "failed"
)

// Sources of a wanted album (wanted_albums.source), besides SourceCatalog,
// SourceDiscovery and SourcePlaylist.
const (
	SourceRequest    = "request"     // a person asked
	SourceNewRelease = "new_release" // a monitored artist has a new album
)

// takenOver is the SQL condition for the waiting wishes that become the one of
// a person who asks for the album: older albums, which would be searched last,
// and EPs loaded automatically, which could be skipped (see skipCoveredEP).
const takenOver = "(wanted_albums.source = '" + SourceCatalog + "' OR wanted_albums.primary_type = 'EP' AND wanted_albums.source IN " + autoSourcesSQL + ")"

// autoSourcesSQL lists the sources of what Fjolka loads by itself.
const autoSourcesSQL = "('" + SourceNewRelease + "', '" + SourceCatalog + "', '" + SourceDiscovery + "')"

// SQL lists of statuses, for "status IN". They are built from constants only:
// never add input to them.
const (
	// ActiveWantedSQL lists the statuses of a wanted album that is on its way.
	ActiveWantedSQL = "('" + WantedStatusWanted + "', '" + WantedStatusSearching + "', '" + WantedStatusDownloading + "')"
	// ActiveDownloadSQL lists the statuses of a download that is in progress,
	// up to and including its import.
	ActiveDownloadSQL = "('" + DownloadQueued + "', '" + DownloadDownloading + "', '" + DownloadCompleted + "', '" +
		DownloadImporting + "', '" + DownloadImportBlocked + "')"
)

// AlbumStates tells which of the release groups are wanted (there is a wanted
// album that is not "imported": one that is, but has left the library, is not
// wanted any more) or requested (anybody's album request is
// pending), as StatusWanted or StatusRequested; wanted wins. Other groups are
// not in the map. The library is not looked at: callers rank it first.
func AlbumStates(ctx context.Context, pool *pgxpool.Pool, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, q := range []struct{ sql, status string }{
		{`SELECT release_group_mbid::text FROM wanted_albums WHERE release_group_mbid = ANY($1::uuid[]) AND status <> '` + WantedStatusImported + `'`, StatusWanted},
		{`SELECT release_group_mbid::text FROM requests WHERE kind = 'album' AND status = '` + RequestPending + `' AND release_group_mbid = ANY($1::uuid[])`, StatusRequested},
	} {
		rows, err := pool.Query(ctx, q.sql, ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if _, ok := out[id]; !ok {
				out[id] = q.status
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
