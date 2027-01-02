package acquisition

import (
	"context"
	"time"
)

// Counts are the numbers behind the badges and the tabs of the wishes page,
// so it needn't load the lists to know what is there.
type Counts struct {
	// Pending are requests waiting for a decision (everybody's for admins, else 0).
	Pending int `json:"pending"`
	// Blocked are downloads whose import waits for an admin (admins only, else 0).
	Blocked int `json:"blocked"`
	// Wanted are the albums that are not in the library yet.
	Wanted int `json:"wanted"`
	// Failed are the wanted albums that are no longer searched (admins only, else 0).
	Failed int `json:"failed"`
	// Downloads are the downloads in the list; Active those still on their way.
	Downloads int `json:"downloads"`
	Active    int `json:"active"`
	// Monitored are the monitored artists; Releases the upcoming and recent releases of them.
	Monitored int `json:"monitored"`
	Releases  int `json:"releases"`
	// Arrivals are the person's wishes that reached the library lately.
	Arrivals int `json:"arrivals"`
}

// Counts counts for one person; admins see the numbers of everybody.
func (s *Service) Counts(ctx context.Context, userID int64, admin bool) (Counts, error) {
	var c Counts
	who := userID
	if admin {
		who = 0
	}
	err := s.pool.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM requests WHERE status = 'pending' AND $3),
		  (SELECT count(*) FROM downloads WHERE status = 'import_blocked' AND $3),
		  (SELECT count(*) FROM wanted_albums WHERE status <> 'imported'),
		  (SELECT count(*) FROM wanted_albums WHERE status = 'failed' AND $3),
		  (SELECT count(*) FROM downloads d JOIN wanted_albums w ON w.release_group_mbid = d.release_group_mbid
		    WHERE ($1 = 0 OR w.requested_by = $1)
		      AND (d.status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside') OR d.updated_at > $2)),
		  (SELECT count(*) FROM downloads d JOIN wanted_albums w ON w.release_group_mbid = d.release_group_mbid
		    WHERE ($1 = 0 OR w.requested_by = $1) AND d.status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside')),
		  (SELECT count(*) FROM monitored_artists),
		  (SELECT count(*) FROM release_events e JOIN monitored_artists m ON m.artist_mbid = e.artist_mbid
		    WHERE e.handled_at IS NULL OR e.detected_at > $4)`,
		who, s.now().Add(-7*24*time.Hour), admin, s.now().Add(-recentWindow)).
		Scan(&c.Pending, &c.Blocked, &c.Wanted, &c.Failed, &c.Downloads, &c.Active, &c.Monitored, &c.Releases)
	if err != nil {
		return c, err
	}
	c.Arrivals, err = s.arrivalCount(ctx, userID)
	return c, err
}

func (s *Service) arrivalCount(ctx context.Context, userID int64) (int, error) {
	pg, err := s.ArrivalsPage(ctx, userID, 1, "")
	return pg.Total, err
}
