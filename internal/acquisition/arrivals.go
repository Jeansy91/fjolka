package acquisition

import (
	"context"
	"time"
)

// arrivalWindow is how long an imported wish is listed as new.
const arrivalWindow = 30 * 24 * time.Hour

// Arrival is a wish of a person that reached the library.
type Arrival struct {
	MBID        string        `json:"mbid"`
	Title       string        `json:"title"`
	Artist      string        `json:"artist"`
	ImportedAt  time.Time     `json:"importedAt"`
	Library     *LibraryAlbum `json:"library"`
	PrimaryType string        `json:"primaryType"`
	// Source is request, new_release, catalog (older album of a monitored artist), discovery (loaded for the person's mixes) or playlist (loaded for a playlist import).
	Source string `json:"source"`
}

// Arrivals lists the albums a person wished for that were imported in the
// last 30 days and are in the library, newest first. Albums loaded for the person's mixes (source discovery) are arrivals, upgrades are not.
func (s *Service) Arrivals(ctx context.Context, userID int64) ([]Arrival, error) {
	pg, err := s.ArrivalsPage(ctx, userID, 0, "")
	return pg.Items, err
}

// ArrivalsPage is Arrivals one page at a time; the limit defaults to 30.
func (s *Service) ArrivalsPage(ctx context.Context, userID int64, limit int, cursor string) (Paged[Arrival], error) {
	p, err := newPageSpec(limit, cursor, 30, 200)
	if err != nil {
		return Paged[Arrival]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT w.release_group_mbid::text, w.title, w.artist_name, w.primary_type, i.at, w.source,
		       al.id, (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL), al.art_rev, count(*) OVER()
		  FROM wanted_albums w
		  JOIN LATERAL (SELECT max(imported_at) AS at FROM downloads d WHERE d.release_group_mbid = w.release_group_mbid AND d.status = 'imported') i ON i.at IS NOT NULL
		  JOIN LATERAL (SELECT * FROM albums a WHERE a.release_group_mbid = w.release_group_mbid ORDER BY a.id LIMIT 1) al ON true
		 WHERE w.requested_by = $1 AND w.status = 'imported' AND w.source IN ('request', 'new_release', 'catalog', 'discovery', 'playlist') AND i.at > $2
		 ORDER BY i.at DESC, w.release_group_mbid LIMIT $3 OFFSET $4`, userID, s.now().Add(-arrivalWindow), p.sqlLimit(), p.offset)
	if err != nil {
		return Paged[Arrival]{}, err
	}
	defer rows.Close()
	out := []Arrival{}
	total := 0
	for rows.Next() {
		var a Arrival
		var l LibraryAlbum
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.PrimaryType, &a.ImportedAt, &a.Source, &l.ID, &l.HasCover, &l.CoverRev, &total); err != nil {
			return Paged[Arrival]{}, err
		}
		a.Library = &l
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return Paged[Arrival]{}, err
	}
	out, next := cut(p, out)
	return Paged[Arrival]{Items: out, Next: next, Total: total}, nil
}
