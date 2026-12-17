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
}

// Arrivals lists the albums a person wished for that were imported in the
// last 30 days and are in the library, newest first. Upgrades are no arrivals.
func (s *Service) Arrivals(ctx context.Context, userID int64) ([]Arrival, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT w.release_group_mbid::text, w.title, w.artist_name, w.primary_type, i.at,
		       al.id, (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL), al.art_rev
		  FROM wanted_albums w
		  JOIN LATERAL (SELECT max(imported_at) AS at FROM downloads d WHERE d.release_group_mbid = w.release_group_mbid AND d.status = 'imported') i ON i.at IS NOT NULL
		  JOIN LATERAL (SELECT * FROM albums a WHERE a.release_group_mbid = w.release_group_mbid ORDER BY a.id LIMIT 1) al ON true
		 WHERE w.requested_by = $1 AND w.status = 'imported' AND w.source IN ('request', 'new_release') AND i.at > $2
		 ORDER BY i.at DESC LIMIT 30`, userID, s.now().Add(-arrivalWindow))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Arrival{}
	for rows.Next() {
		var a Arrival
		var l LibraryAlbum
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.PrimaryType, &a.ImportedAt, &l.ID, &l.HasCover, &l.CoverRev); err != nil {
			return nil, err
		}
		a.Library = &l
		out = append(out, a)
	}
	return out, rows.Err()
}
